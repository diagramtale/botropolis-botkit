// Stand-ins for the agents' programs, run by a test binary as the
// program a harness starts: each answers every question it is asked with
// the folder it runs in and the question, so a test sees which session,
// in which folder, answered.

// Package agentfake stands in for Claude Code, OpenCode and Codex in tests that
// run a bot's code on each harness (docs/botkit-design.md §Agent
// harnesses). A test's TestMain calls Run first: when the process was
// started as a stand-in, by Launchers, Run plays that agent and the
// process exits with what it answers. Launchers makes a harness start
// the test binary itself as its agent's program.
package agentfake

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Variable is the environment variable naming the agent a stand-in plays.
const Variable string = "BOTKIT_AGENT_FAKE"

// The agents a stand-in plays, as Launchers names them.
const (
	// ClaudeCode plays `claude -p` on stream-json.
	ClaudeCode string = "claude"
	// OpenCode plays `opencode serve`.
	OpenCode string = "opencode"
	// Codex plays `codex app-server`.
	Codex string = "codex"
)

// sessionIdentifier is the one conversation each stand-in holds.
const sessionIdentifier string = "ses_fake"

// Launchers makes a harness start this process's own program as its
// agent's, playing Agent.
type Launchers struct {
	// Agent is the agent the stand-in plays: ClaudeCode, OpenCode or Codex.
	Agent string
}

// Command is this process's own program, whatever the launcher.
func (launchers Launchers) Command(launcher string) string {
	var program string
	var err error
	program, err = os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return program
}

// Environment is base with Variable naming the agent to play.
func (launchers Launchers) Environment(launcher string, base []string) []string {
	return append(append([]string(nil), base...), Variable+"="+launchers.Agent)
}

// Provider is the agent the stand-in plays.
func (launchers Launchers) Provider(launcher string) string {
	return launchers.Agent
}

// Run plays the agent Variable names, with arguments, the process's own
// after its program, and reports true with the exit code when it did;
// it reports false when the process is no stand-in.
func Run(arguments []string) (int, bool) {
	switch os.Getenv(Variable) {
	case ClaudeCode:
		return playClaudeCode(os.Stdin, os.Stdout), true
	case OpenCode:
		return playOpenCode(arguments), true
	case Codex:
		return playCodex(os.Stdin, os.Stdout), true
	}
	return 0, false
}

// Answer is what a stand-in answers question with, running in folder.
func Answer(folder string, question string) string {
	return filepath.Base(folder) + " heard: " + question
}

// workingFolder is the folder the stand-in runs in.
func workingFolder() string {
	var folder string
	var err error
	folder, err = os.Getwd()
	if err != nil {
		return ""
	}
	return folder
}

// playClaudeCode reads stream-json lines from input and answers each user
// message with an assistant message and a successful result, and each
// control request with an empty success, until input ends.
func playClaudeCode(input io.Reader, output io.Writer) int {
	var encoder *json.Encoder = json.NewEncoder(output)
	var err error = encoder.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": sessionIdentifier, "model": "fake"})
	if err != nil {
		return 1
	}
	var scanner *bufio.Scanner = bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 0, 1<<16), 1<<24)
	for scanner.Scan() {
		var line struct {
			Type              string `json:"type"`
			RequestIdentifier string `json:"request_id"`
			Message           struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		switch line.Type {
		case "control_request":
			err = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": line.RequestIdentifier, "response": map[string]any{},
			}})
		case "user":
			var question string
			if len(line.Message.Content) > 0 {
				question = line.Message.Content[0].Text
			}
			var answer string = Answer(workingFolder(), question)
			err = encoder.Encode(map[string]any{"type": "assistant", "session_id": sessionIdentifier, "parent_tool_use_id": nil,
				"message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": answer}}}})
			if err == nil {
				err = encoder.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false,
					"result": answer, "session_id": sessionIdentifier})
			}
		}
		if err != nil {
			return 1
		}
	}
	return 0
}

// fakeServer is a stand-in `opencode serve`: one session, answering each
// prompt on every open event stream.
type fakeServer struct {
	password string
	// mutex guards subscribers.
	mutex       sync.Mutex
	subscribers map[chan []byte]struct{}
}

// playOpenCode serves the stand-in on the --hostname and --port the
// arguments give, behind the password in the environment, until killed.
func playOpenCode(arguments []string) int {
	var hostname string = "127.0.0.1"
	var port string
	var index int
	for index = 0; index+1 < len(arguments); index++ {
		switch arguments[index] {
		case "--hostname":
			hostname = arguments[index+1]
		case "--port":
			port = arguments[index+1]
		}
	}
	var server *fakeServer = &fakeServer{password: os.Getenv("OPENCODE_PASSWORD"), subscribers: map[chan []byte]struct{}{}}
	var listener net.Listener
	var err error
	listener, err = net.Listen("tcp", net.JoinHostPort(hostname, port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	err = http.Serve(listener, http.HandlerFunc(server.serve))
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// serve answers the requests the OpenCode harness makes.
func (server *fakeServer) serve(writer http.ResponseWriter, request *http.Request) {
	var password string
	var ok bool
	_, password, ok = request.BasicAuth()
	if !ok || password != server.password {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	var path string = request.URL.Path
	switch {
	case path == "/api/info":
		writeJSON(writer, map[string]any{"data": map[string]any{"ready": true}})
	case path == "/api/session" && request.Method == http.MethodPost:
		writeJSON(writer, map[string]any{"data": map[string]any{"id": sessionIdentifier}})
	case path == "/api/session" && request.Method == http.MethodGet:
		writeJSON(writer, map[string]any{"data": []any{}, "cursor": map[string]any{}})
	case path == "/api/event":
		server.stream(writer, request)
	case path == "/api/session/"+sessionIdentifier+"/prompt":
		server.prompt(writer, request)
	case path == "/api/session/"+sessionIdentifier+"/context":
		writeJSON(writer, map[string]any{"data": []any{}})
	case strings.HasPrefix(path, "/api/session/"):
		writeJSON(writer, map[string]any{"data": map[string]any{}})
	default:
		http.NotFound(writer, request)
	}
}

// prompt answers a prompt's text with one assistant message.
func (server *fakeServer) prompt(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	var err error = json.NewDecoder(request.Body).Decode(&body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	writer.WriteHeader(http.StatusOK)
	var answer []byte
	answer, err = json.Marshal(Answer(workingFolder(), body.Text))
	if err != nil {
		return
	}
	var events string = fmt.Sprintf(
		`data: {"type":"session.step.started","data":{"sessionID":%[1]q,"assistantMessageID":"msg_fake","model":{"id":"fake","providerID":"fake"}}}`+"\n\n"+
			`data: {"type":"session.text.ended","data":{"sessionID":%[1]q,"assistantMessageID":"msg_fake","ordinal":0,"text":%[2]s}}`+"\n\n"+
			`data: {"type":"session.step.ended","data":{"sessionID":%[1]q,"assistantMessageID":"msg_fake","finish":"stop"}}`+"\n\n"+
			`data: {"type":"session.execution.succeeded","data":{"sessionID":%[1]q}}`+"\n\n",
		sessionIdentifier, answer)
	server.broadcast([]byte(events))
}

// stream holds an event stream open, writing each broadcast to it.
func (server *fakeServer) stream(writer http.ResponseWriter, request *http.Request) {
	var channel chan []byte = make(chan []byte, 16)
	server.mutex.Lock()
	server.subscribers[channel] = struct{}{}
	server.mutex.Unlock()
	var remove func() = func() {
		server.mutex.Lock()
		delete(server.subscribers, channel)
		server.mutex.Unlock()
	}
	defer remove()
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	var flusher http.Flusher
	var canFlush bool
	flusher, canFlush = writer.(http.Flusher)
	if !canFlush {
		return
	}
	_, _ = io.WriteString(writer, ": connected\n\n")
	flusher.Flush()
	var done <-chan struct{} = request.Context().Done()
	for {
		var data []byte
		select {
		case data = <-channel:
			_, _ = writer.Write(data)
			flusher.Flush()
		case <-done:
			return
		}
	}
}

// broadcast writes data to every open event stream.
func (server *fakeServer) broadcast(data []byte) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	var channel chan []byte
	for channel = range server.subscribers {
		channel <- data
	}
}

// writeJSON writes body as the answer.
func writeJSON(writer http.ResponseWriter, body any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(body)
}

// playCodex answers `codex app-server`'s JSON-RPC from input until it
// ends: one thread, each turn answered with one agent message.
func playCodex(input io.Reader, output io.Writer) int {
	var encoder *json.Encoder = json.NewEncoder(output)
	var scanner *bufio.Scanner = bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 0, 1<<16), 1<<24)
	var turns int
	for scanner.Scan() {
		var request struct {
			Identifier json.RawMessage `json:"id"`
			Method     string          `json:"method"`
			Parameters struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			} `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &request) != nil || request.Identifier == nil {
			continue
		}
		var result any = map[string]any{}
		switch request.Method {
		case "thread/start", "thread/resume":
			result = map[string]any{"thread": map[string]any{"id": sessionIdentifier}, "model": "fake"}
		case "thread/list":
			result = map[string]any{"data": []any{}}
		case "turn/start":
			turns++
			result = map[string]any{"turn": map[string]any{"id": fmt.Sprintf("turn_%d", turns), "status": "inProgress"}}
		}
		var err error = encoder.Encode(map[string]any{"id": request.Identifier, "result": result})
		if err == nil && request.Method == "turn/start" {
			var question string
			if len(request.Parameters.Input) > 0 {
				question = request.Parameters.Input[0].Text
			}
			var turn string = fmt.Sprintf("turn_%d", turns)
			err = encoder.Encode(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": sessionIdentifier,
				"turnId": turn, "item": map[string]any{"type": "agentMessage", "id": "msg_" + turn, "text": Answer(workingFolder(), question)}}})
			if err == nil {
				err = encoder.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": sessionIdentifier,
					"turn": map[string]any{"id": turn, "status": "completed", "items": []any{}}}})
			}
		}
		if err != nil {
			return 1
		}
	}
	return 0
}
