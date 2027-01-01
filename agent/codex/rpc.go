// The JSON-RPC connection to `codex app-server`, one JSON object a line on
// its standard input and output: requests answered by their id, the
// server's notifications, and the requests the server makes of the client.

package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"sync"
)

// maximumLine bounds one line the server writes: an item's whole output.
const maximumLine int = 64 << 20

// message is one line either way: a request (method and id), a
// notification (method alone), or an answer (id with result or error).
type message struct {
	Identifier *json.RawMessage `json:"id,omitempty"`
	Method     string           `json:"method,omitempty"`
	Parameters json.RawMessage  `json:"params,omitempty"`
	Result     json.RawMessage  `json:"result,omitempty"`
	Error      *rpcError        `json:"error,omitempty"`
}

// rpcError is a JSON-RPC error.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Error is the error's message, with its code.
func (failure *rpcError) Error() string {
	return fmt.Sprintf("codex: %s (%d)", failure.Message, failure.Code)
}

// errConnectionClosed is a request's error once the server's output ended.
var errConnectionClosed error = errors.New("codex: the app-server's output ended")

var errWriteFailed error = errors.New("codex: writing to the app-server")

// connection is one app-server's JSON-RPC: requests sent, their answers
// matched by id, notifications and server requests handed on in order.
type connection struct {
	// writeMutex keeps two lines from interleaving on the server's input.
	writeMutex sync.Mutex
	input      io.Writer
	// mutex guards everything below it.
	mutex   sync.Mutex
	next    int
	pending map[string]pendingCall
	closed  bool
	// onNotification receives each notification, on the reading goroutine.
	onNotification func(method string, parameters json.RawMessage)
	// onRequest answers each request the server makes: its result, or an
	// error to answer it with.
	onRequest func(method string, parameters json.RawMessage) (any, *rpcError)
	// done is closed once the server's output ended.
	done chan struct{}
}

// pendingCall is a request sent and not yet answered.
type pendingCall struct {
	// answered receives the answer.
	answered chan message
	// onAnswered, when not nil, is given the result on the reading
	// goroutine, before any line the server writes after it is read.
	onAnswered func(result json.RawMessage)
}

// newConnection is a connection writing to input; read must then be run
// on the server's output.
func newConnection(input io.Writer, onNotification func(method string, parameters json.RawMessage),
	onRequest func(method string, parameters json.RawMessage) (any, *rpcError)) *connection {
	return &connection{input: input, pending: map[string]pendingCall{}, onNotification: onNotification,
		onRequest: onRequest, done: make(chan struct{})}
}

// write sends one message as a line.
func (link *connection) write(sent any) error {
	var line []byte
	var err error
	line, err = json.Marshal(sent)
	if err != nil {
		return fmt.Errorf("codex: encoding a message: %w", err)
	}
	link.writeMutex.Lock()
	defer link.writeMutex.Unlock()
	_, err = link.input.Write(append(line, '\n'))
	if err != nil {
		return fmt.Errorf("%w: %w", errWriteFailed, err)
	}
	return nil
}

// call sends a request and waits for its answer, decoding its result
// into answer when answer is not nil.
func (link *connection) call(callContext context.Context, method string, parameters any, answer any) error {
	return link.callThen(callContext, method, parameters, answer, nil)
}

// callThen is call, onAnswered given the result, when it is one, on the
// reading goroutine: what it does comes before the notifications after it.
func (link *connection) callThen(callContext context.Context, method string, parameters any, answer any,
	onAnswered func(result json.RawMessage)) error {
	link.mutex.Lock()
	if link.closed {
		link.mutex.Unlock()
		return errConnectionClosed
	}
	link.next++
	var identifier string = strconv.Itoa(link.next)
	var answered chan message = make(chan message, 1)
	link.pending[identifier] = pendingCall{answered: answered, onAnswered: onAnswered}
	link.mutex.Unlock()
	var forget func() = func() {
		link.mutex.Lock()
		delete(link.pending, identifier)
		link.mutex.Unlock()
	}
	defer forget()
	var raw json.RawMessage = json.RawMessage(identifier)
	var err error = link.write(message{Identifier: &raw, Method: method, Parameters: encoded(parameters)})
	if err != nil {
		return err
	}
	var reply message
	select {
	case reply = <-answered:
	case <-link.done:
		return errConnectionClosed
	case <-callContext.Done():
		return fmt.Errorf("codex: %s: %w", method, callContext.Err())
	}
	if reply.Error != nil {
		return fmt.Errorf("codex: %s: %w", method, reply.Error)
	}
	if answer == nil {
		return nil
	}
	err = json.Unmarshal(reply.Result, answer)
	if err != nil {
		return fmt.Errorf("codex: reading %s's answer: %w", method, err)
	}
	return nil
}

// notify sends a notification.
func (link *connection) notify(method string, parameters any) error {
	return link.write(message{Method: method, Parameters: encoded(parameters)})
}

// encoded is parameters as JSON, or nothing for nil.
func encoded(parameters any) json.RawMessage {
	if parameters == nil {
		return nil
	}
	var data []byte
	var err error
	data, err = json.Marshal(parameters)
	if err != nil {
		return nil
	}
	return data
}

// read reads the server's output to its end, answering requests, handing
// on notifications and matching answers to their calls.
func (link *connection) read(output io.Reader) {
	var scanner *bufio.Scanner = bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 0, 64<<10), maximumLine)
	for scanner.Scan() {
		var received message
		if json.Unmarshal(scanner.Bytes(), &received) != nil {
			log.Printf("codex: an unreadable line of %d bytes from the app-server", len(scanner.Bytes()))
			continue
		}
		switch {
		case received.Method != "" && received.Identifier != nil:
			link.answerRequest(received)
		case received.Method != "":
			link.onNotification(received.Method, received.Parameters)
		case received.Identifier != nil:
			link.mutex.Lock()
			var waiting pendingCall = link.pending[string(*received.Identifier)]
			link.mutex.Unlock()
			if waiting.answered == nil {
				continue
			}
			if waiting.onAnswered != nil && received.Error == nil {
				waiting.onAnswered(received.Result)
			}
			waiting.answered <- received
		}
	}
	link.mutex.Lock()
	link.closed = true
	link.mutex.Unlock()
	close(link.done)
}

// answerRequest answers one request the server made.
func (link *connection) answerRequest(received message) {
	var result any
	var failure *rpcError
	result, failure = link.onRequest(received.Method, received.Parameters)
	var reply message = message{Identifier: received.Identifier}
	if failure != nil {
		reply.Error = failure
	} else {
		reply.Result = encoded(result)
		if reply.Result == nil {
			reply.Result = json.RawMessage("{}")
		}
	}
	var err error = link.write(reply)
	if err != nil {
		log.Printf("codex: answering the app-server's %s: %v", received.Method, err)
	}
}
