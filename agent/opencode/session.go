// One running OpenCode session: the conversation in a server the starter
// started, the event stream it is driven by, and the controls the agent
// contract offers (BotDevTeam's docs/opencode-harness-design.md §Contract mapping).

package opencode

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strings"
	"sync"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// steeredIDPrefix makes a message steered into a session a valid
// Session.Message.ID for OpenCode, whose message ids start with it.
const steeredIdentifierPrefix string = "msg_"

// OpenCodeSession is one running OpenCode server and the conversation in
// it. Its methods are safe to call from several goroutines, and Ask is
// called one turn at a time.
type OpenCodeSession struct {
	client        *openCodeClient
	server        *runningServer
	identifier    string
	stream        io.ReadCloser
	cancelStream  context.CancelFunc
	stopOnce      sync.Once
	streamEnded   chan struct{}
	streamEndOnce sync.Once

	// stateMutex guards everything below it.
	stateMutex               sync.Mutex
	status                   agent.Status
	asking                   bool
	latestTurn               uint64
	stopping                 bool
	turnDone                 chan agent.Turn
	askProgress              agent.ProgressReport
	current                  agent.Turn
	currentMessageIdentifier string
	currentTexts             []string
	failureText              string
	toolNames                map[string]string
	// steered are the messages steered into the running turn, by the id
	// the provider gave each, with the inbox id the server holds it under.
	steered map[string]string
	// steeredThisTurn are the ids steered into the running turn, delivered
	// or not, so a late answer to a steer of an earlier turn leaves alone
	// this turn's steer of the same id.
	steeredThisTurn map[string]bool
	// cancels are the inbox ids of steered messages the turn ended without
	// taking up, removed from the inbox once the state lock is released.
	cancels []string
	// compactionDone receives the outcome of the compaction being waited
	// for; nil when none is. compactionInputID is the id the server names
	// that compaction's request by, and compactionStarted is set once the
	// server reports that request's start.
	compactionDone            chan error
	compactionInputIdentifier string
	compactionStarted         bool
}

// Ask sends question as the next turn and waits until the turn ends.
func (session *OpenCodeSession) Ask(origin string, question string, progress agent.ProgressReport) (agent.Turn, error) {
	session.stateMutex.Lock()
	if session.asking {
		session.stateMutex.Unlock()
		return agent.Turn{}, errors.New("opencode: a turn is already running")
	}
	var done chan agent.Turn = make(chan agent.Turn, 1)
	session.asking = true
	session.latestTurn++
	session.turnDone = done
	session.askProgress = progress
	session.current = agent.Turn{}
	session.currentMessageIdentifier = ""
	session.currentTexts = nil
	session.failureText = ""
	session.toolNames = map[string]string{}
	session.steered = map[string]string{}
	session.steeredThisTurn = map[string]bool{}
	session.cancels = nil
	session.stateMutex.Unlock()
	var clearAsk func() = func() {
		session.stateMutex.Lock()
		if session.turnDone == done {
			session.asking = false
			session.turnDone = nil
			session.askProgress = nil
		}
		session.stateMutex.Unlock()
	}
	defer clearAsk()
	select {
	case <-session.streamEnded:
		return agent.Turn{}, session.endedError()
	default:
	}
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), promptTimeout)
	var err error = session.client.sendPrompt(callContext, session.identifier, question, "", "")
	cancel()
	if err != nil {
		return agent.Turn{}, err
	}
	var turn agent.Turn
	select {
	case turn = <-done:
		return turn, nil
	case <-session.streamEnded:
		// A turn that finished just before the stream ended is still
		// its answer.
		var turn agent.Turn
		select {
		case turn = <-done:
			return turn, nil
		default:
		}
		return agent.Turn{}, session.endedError()
	}
}

// readEvents reads the server's event stream until it ends, folding each
// event of this session into the turn being built. A line has no bound of its
// own, because a tool call's arguments can be large.
func (session *OpenCodeSession) readEvents() {
	var endStream func() = func() {
		var closeEnded func() = func() {
			close(session.streamEnded)
		}
		session.streamEndOnce.Do(closeEnded)
	}
	defer endStream()
	var reader *bufio.Reader = bufio.NewReaderSize(session.stream, eventStreamReadBuffer)
	for {
		var line string
		var readError error
		line, readError = reader.ReadString('\n')
		session.handleEventLine(line)
		if readError != nil {
			session.stateMutex.Lock()
			var stopping bool = session.stopping
			session.stateMutex.Unlock()
			if !stopping && !errors.Is(readError, io.EOF) &&
				!errors.Is(readError, context.Canceled) && !errors.Is(readError, net.ErrClosed) {
				log.Printf("opencode: reading the event stream of %s: %v", session.identifier, readError)
			}
			return
		}
	}
}

// handleEventLine folds one server-sent event line into the turn being
// built, and reports the turn so far when it changed.
func (session *OpenCodeSession) handleEventLine(line string) {
	var trimmed string = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(trimmed, "data:") {
		return
	}
	var payload string = strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "" {
		return
	}
	var decoded event
	var err error = json.Unmarshal([]byte(payload), &decoded)
	if err != nil {
		log.Printf("opencode: reading an event of %s: %v", session.identifier, err)
		session.stateMutex.Lock()
		session.finishTurn(true, "opencode: could not read an event of the session")
		var cancels []string = session.takeCancels()
		session.stateMutex.Unlock()
		session.cancelInbox(cancels)
		return
	}
	var shared sessionEventData
	if json.Unmarshal(decoded.Data, &shared) == nil && shared.SessionIdentifier != "" && shared.SessionIdentifier != session.identifier {
		return
	}
	session.stateMutex.Lock()
	var changed bool = session.applyEvent(decoded.Type, decoded.Data)
	var cancels []string = session.takeCancels()
	var report agent.ProgressReport = session.askProgress
	var snapshot agent.Turn
	if changed && report != nil {
		snapshot = snapshotOf(session.current)
	}
	session.stateMutex.Unlock()
	session.cancelInbox(cancels)
	if changed && report != nil {
		report(snapshot)
	}
}

// Interrupt stops the running turn; the waiting Ask returns it failed.
func (session *OpenCodeSession) Interrupt(callContext context.Context) error {
	return session.client.interrupt(callContext, session.identifier)
}

// Compact summarises the session's conversation through OpenCode's own
// compaction, and returns when it finishes, when its context ends, or when the
// session is interrupted or stops. OpenCode's compaction takes no
// instructions, so instructions go unused and the session compacts plainly
// (BotDevTeam's docs/opencode-harness-design.md §Checked on v2.5.1).
func (session *OpenCodeSession) Compact(callContext context.Context, instructions string) error {
	session.stateMutex.Lock()
	if session.compactionDone != nil {
		session.stateMutex.Unlock()
		return errors.New("opencode: a compaction is already running")
	}
	select {
	case <-session.streamEnded:
		session.stateMutex.Unlock()
		return session.endedError()
	default:
	}
	var done chan error = make(chan error, 1)
	var inputIdentifier string = newCompactionIdentifier()
	session.compactionDone = done
	session.compactionInputIdentifier = inputIdentifier
	session.compactionStarted = false
	session.stateMutex.Unlock()
	var forget func() = func() {
		session.stateMutex.Lock()
		if session.compactionDone == done {
			session.compactionDone = nil
			session.compactionInputIdentifier = ""
			session.compactionStarted = false
		}
		session.stateMutex.Unlock()
	}
	defer forget()
	var requestContext context.Context
	var cancelRequest context.CancelFunc
	requestContext, cancelRequest = context.WithTimeout(callContext, promptTimeout)
	var err error = session.client.compact(requestContext, session.identifier, inputIdentifier)
	cancelRequest()
	if err != nil {
		return err
	}
	var outcome error
	select {
	case outcome = <-done:
		return outcome
	case <-callContext.Done():
		return callContext.Err()
	case <-session.streamEnded:
		// A compaction that finished just before the stream ended is
		// still its outcome.
		var outcome error
		select {
		case outcome = <-done:
			return outcome
		default:
		}
		return session.endedError()
	}
}

// Steer writes question into the running turn under id, as a steered message
// in the session's inbox: OpenCode delivers it before the agent's next model
// call, and the turn that takes it up names id in its Steered. One the turn
// ends without taking up is removed from the inbox and told in Unanswered, so
// a later turn does not answer it too. With no turn running it refuses:
// OpenCode would start an execution of its own for the message, and this
// session raises no unasked turn.
func (session *OpenCodeSession) Steer(origin string, identifier string, question string) error {
	session.stateMutex.Lock()
	if session.stopping {
		session.stateMutex.Unlock()
		return ErrSessionEnded
	}
	if !session.asking {
		session.stateMutex.Unlock()
		return errors.New("opencode: no turn is running to steer into")
	}
	var steered bool
	if _, steered = session.steered[identifier]; steered {
		session.stateMutex.Unlock()
		return fmt.Errorf("opencode: the message %s is already steered", identifier)
	}
	var inboxIdentifier string = steeredIdentifierPrefix + identifier
	var turnNumber uint64 = session.latestTurn
	session.steered[identifier] = inboxIdentifier
	session.steeredThisTurn[identifier] = true
	session.stateMutex.Unlock()
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), promptTimeout)
	var err error = session.client.sendPrompt(callContext, session.identifier, question, "steer", inboxIdentifier)
	cancel()
	if err != nil {
		session.forgetSteered(identifier, turnNumber)
		return err
	}
	session.stateMutex.Lock()
	// The message belongs to the turn that was running when it was written
	// into. A later turn is not told of it, and the server may deliver it
	// into that later turn, so it is taken back out of the inbox then.
	var sameTurnRunning bool = session.asking && session.latestTurn == turnNumber
	// A later turn that steered the same id holds it under the same inbox
	// id: that steer is its own, so it is neither forgotten nor cancelled.
	var laterTurnSteersIt bool = session.latestTurn != turnNumber && session.steeredThisTurn[identifier]
	if !sameTurnRunning && session.latestTurn == turnNumber {
		delete(session.steered, identifier)
	}
	session.stateMutex.Unlock()
	if sameTurnRunning || laterTurnSteersIt {
		return nil
	}
	// That turn ended meanwhile. Its result tells the runner whether it took
	// the message up (Steered) or gave up on it (Unanswered), so this is no
	// failure; the cancel removes any copy the post left in the inbox after
	// the turn's own cancel.
	session.cancelInbox([]string{inboxIdentifier})
	return nil
}

// SwitchModel changes the model for the turns that follow, returning the
// model the agent reports it now runs on.
func (session *OpenCodeSession) SwitchModel(callContext context.Context, model string) (string, error) {
	var reference *modelReference
	var err error
	reference, err = parseModel(model)
	if err != nil {
		return "", err
	}
	if reference == nil {
		return "", errors.New("opencode: no model to switch to")
	}
	err = session.client.switchModel(callContext, session.identifier, reference)
	if err != nil {
		return "", err
	}
	session.stateMutex.Lock()
	session.status.Model = reference.Name()
	session.stateMutex.Unlock()
	return reference.Name(), nil
}

// Status reports the session's model and how full its context is.
func (session *OpenCodeSession) Status() agent.Status {
	session.stateMutex.Lock()
	defer session.stateMutex.Unlock()
	return session.status
}

// Usage asks how much of its plan the session's account has spent: OpenCode
// reports no plan usage in v1, so status leaves its usage lines out.
func (session *OpenCodeSession) Usage(callContext context.Context) (agent.Usage, error) {
	return agent.Usage{}, ErrUsageNotSupported
}

// HasConversation asks whether the session's conversation holds anything.
func (session *OpenCodeSession) HasConversation(callContext context.Context) (bool, error) {
	var messages []json.RawMessage
	var err error
	messages, err = session.client.contextMessages(callContext, session.identifier)
	if err != nil {
		return false, err
	}
	return len(messages) > 0, nil
}

// Stop ends the session: the event stream closed, then the server ended,
// then its configuration removed.
func (session *OpenCodeSession) Stop() {
	var stop func() = func() {
		session.stateMutex.Lock()
		session.stopping = true
		session.stateMutex.Unlock()
		session.cancelStream()
		session.stream.Close()
		session.server.stop()
	}
	session.stopOnce.Do(stop)
}

// endedError describes the session's server having ended, quoting what it
// said on standard error.
func (session *OpenCodeSession) endedError() error {
	select {
	case <-session.server.process.Exited():
	default:
		return ErrSessionEnded
	}
	var err error = session.server.process.Wait()
	if err == nil {
		return ErrSessionEnded
	}
	return fmt.Errorf("%w: %v", ErrSessionEnded, err)
}

// takeCancels returns the inbox ids of steered messages to remove, and
// forgets them. It is called with the state lock held.
func (session *OpenCodeSession) takeCancels() []string {
	var cancels []string = session.cancels
	session.cancels = nil
	return cancels
}

// cancelInbox removes from the server's inbox the steered messages the turn
// ended without taking up, so a later turn does not answer them too.
func (session *OpenCodeSession) cancelInbox(inboxIDs []string) {
	var inboxIdentifier string
	for _, inboxIdentifier = range inboxIDs {
		var callContext context.Context
		var cancel context.CancelFunc
		callContext, cancel = context.WithTimeout(context.Background(), serverTimeout)
		var err error = session.client.cancelInbox(callContext, session.identifier, inboxIdentifier)
		cancel()
		if err != nil {
			log.Printf("opencode: removing the steered message %s of %s: %v", inboxIdentifier, session.identifier, err)
		}
	}
}

// forgetSteered forgets a message steered in that was not written, while
// the turn it was steered into still runs: a later turn's steered messages
// are its own.
func (session *OpenCodeSession) forgetSteered(identifier string, turnNumber uint64) {
	session.stateMutex.Lock()
	if session.latestTurn == turnNumber {
		delete(session.steered, identifier)
		delete(session.steeredThisTurn, identifier)
	}
	session.stateMutex.Unlock()
}

// completeCompaction hands outcome to the compaction being waited for, if one
// is. It is called with the state lock held.
func (session *OpenCodeSession) completeCompaction(outcome error) {
	if session.compactionDone == nil {
		return
	}
	var done chan error = session.compactionDone
	session.compactionDone = nil
	session.compactionInputIdentifier = ""
	session.compactionStarted = false
	select {
	case done <- outcome:
	default:
	}
}

// takeUpSteered notes that the turn being built took up the steered message
// the server delivered under inboxIdentifier, and reports whether it was one of the
// session's. It is called with the state lock held.
func (session *OpenCodeSession) takeUpSteered(inboxIdentifier string) bool {
	var identifier string
	var found bool
	identifier, found = strings.CutPrefix(inboxIdentifier, steeredIdentifierPrefix)
	if !found {
		return false
	}
	var steered bool
	if _, steered = session.steered[identifier]; !steered {
		return false
	}
	delete(session.steered, identifier)
	if !session.asking {
		log.Printf("opencode: the steered message %s was delivered with no turn waiting", identifier)
		return false
	}
	session.current.Steered = append(session.current.Steered, identifier)
	return true
}

// giveUpSteered ends the turn being built with the messages steered into it
// that the server did not deliver before it ended: each is told in the turn's
// Unanswered, and removed from the inbox so a later turn does not answer it
// too. It is called with the state lock held.
func (session *OpenCodeSession) giveUpSteered() {
	if len(session.steered) == 0 {
		return
	}
	var ids []string = make([]string, 0, len(session.steered))
	var identifier string
	var inboxIdentifier string
	for identifier, inboxIdentifier = range session.steered {
		ids = append(ids, identifier)
		session.cancels = append(session.cancels, inboxIdentifier)
	}
	slices.Sort(ids)
	session.current.Unanswered = append(session.current.Unanswered, ids...)
	clear(session.steered)
}

// newCompactionID names one compaction request, so the server's events can be
// matched to it. The form is a message id because the server reports the
// request's id in its compaction events as one.
func newCompactionIdentifier() string {
	var bytes [8]byte
	_, _ = rand.Read(bytes[:])
	return steeredIdentifierPrefix + "devteam_compact_" + fmt.Sprintf("%x", bytes)
}

// snapshotOf copies a turn, so the turn still being built is never shared.
func snapshotOf(turn agent.Turn) agent.Turn {
	turn.Steps = append([]agent.Step(nil), turn.Steps...)
	turn.StartedTasks = append([]agent.BackgroundTask(nil), turn.StartedTasks...)
	turn.ReportedTasks = append([]agent.BackgroundTask(nil), turn.ReportedTasks...)
	turn.Steered = append([]string(nil), turn.Steered...)
	turn.Unanswered = append([]string(nil), turn.Unanswered...)
	return turn
}
