// Tests of steering a message into a running turn, on lines recorded from
// Claude Code 2.1.331 launched with --replay-user-messages
// (BotDevTeam's docs/unanswered-messages-design.md §Steering instead of queuing).

package claudecode

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/internal/subprocess"
)

// A steered message is written under its uuid; the running turn whose
// result names it answers it, and the echo of it is no step of the turn.
func TestATurnWhoseResultNamesASteeredMessageAnswersIt(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	session.steered = map[string]string{"bbbb2222": "person"}
	session.askWaiting = true
	session.askOrigin = "person"
	session.readFrames(strings.NewReader(
		`{"type":"user","uuid":"bbbb2222","isReplay":true,"parent_tool_use_id":null,` +
			`"message":{"role":"user","content":[{"type":"text","text":"Also add BANANA."}]}}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"DONE BANANA",` +
			`"user_message_uuids":["aaaa1111","bbbb2222"]}` + "\n"))
	var turn agent.Turn = <-session.turnEnded
	if !slices.Equal(turn.Steered, []string{"bbbb2222"}) || len(turn.Steps) != 0 {
		test.Errorf("the turn is %+v; want it to answer the steered message, its echo no step", turn)
	}
	if len(session.steered) != 0 {
		test.Errorf("steered = %v once answered; want it forgotten", session.steered)
	}
}

// A steered message the running turn's result does not name is answered by
// the turn Claude Code runs for it next, told as unasked, from its origin.
func TestASteeredMessageTheRunningTurnMissedGetsATurnOfItsOwnFromItsOrigin(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	var unasked chan string = make(chan string, 1)
	var hand func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) {
		unasked <- origin + " " + strings.Join(turn.Steered, ",") + " " + turn.Text
	}
	session.onUnaskedTurn = hand
	session.steered = map[string]string{"bbbb2222": "person"}
	session.askWaiting = true
	session.readFrames(strings.NewReader(
		`{"type":"result","subtype":"success","is_error":false,"result":"DONE","user_message_uuids":["aaaa1111"]}` + "\n" +
			`{"type":"system","subtype":"init","model":"claude-haiku-5-5"}` + "\n" +
			`{"type":"user","uuid":"bbbb2222","isReplay":true,"parent_tool_use_id":null,` +
			`"message":{"role":"user","content":[{"type":"text","text":"Also add BANANA."}]}}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"BANANA","user_message_uuids":["bbbb2222"]}` + "\n"))
	var first agent.Turn = <-session.turnEnded
	if len(first.Steered) != 0 {
		test.Errorf("the asked turn answered %v; want none, its result names no steered message", first.Steered)
	}
	var got string
	select {
	case got = <-unasked:
		if got != "person bbbb2222 BANANA" {
			test.Errorf("the turn of its own was %q; want it from person, answering bbbb2222", got)
		}
	case <-time.After(5 * time.Second):
		test.Fatal("the steered message's own turn was never handed over")
	}
}

// Steer writes one user message line under the uuid given.
func TestASteeredMessageIsAUserMessageUnderItsUUID(test *testing.T) {
	var line []byte
	var err error
	line, err = encodeSteeredMessage("bbbb2222", "Also add BANANA.")
	if err != nil {
		test.Fatalf("encodeSteeredMessage: %v", err)
	}
	var decoded struct {
		Type    string `json:"type"`
		UUID    string `json:"uuid"`
		Message struct {
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	err = json.Unmarshal(line, &decoded)
	if err != nil || decoded.Type != "user" || decoded.UUID != "bbbb2222" || decoded.Message.Role != "user" ||
		len(decoded.Message.Content) != 1 || decoded.Message.Content[0].Text != "Also add BANANA." ||
		!strings.HasSuffix(string(line), "\n") {
		test.Errorf("the line is %s (%v); want one user message under bbbb2222", line, err)
	}
}

// standInProcess gives session a process standing for Claude Code, so
// waiting on it does not end at once.
func standInProcess(test *testing.T, session *ClaudeSession) {
	test.Helper()
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(exec.Command("sleep", "10"))
	if err != nil {
		test.Fatalf("starting a process to stand for Claude Code: %v", err)
	}
	var stopProcess func() = func() { process.Stop(time.Second) }
	test.Cleanup(stopProcess)
	session.process = process
}

// The next question waits for the turn of its own Claude Code runs for a
// steered message the last turn missed, so that turn's result is never
// taken for the question's answer, nor the question's for it.
func TestTheNextQuestionWaitsForAMissedSteeredMessagesOwnTurn(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	var unasked chan string = make(chan string, 1)
	var hand func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) {
		unasked <- origin + " " + strings.Join(turn.Steered, ",")
	}
	session.onUnaskedTurn = hand
	standInProcess(test, session)
	session.steered = map[string]string{"bbbb2222": "person"}
	session.askWaiting = true
	session.readFrames(strings.NewReader(
		`{"type":"result","subtype":"success","is_error":false,"result":"DONE","user_message_uuids":["aaaa1111"]}` + "\n"))
	<-session.turnEnded
	var asked chan struct{} = make(chan struct{})
	var ask func() = func() {
		session.waitForWokenTurns()
		close(asked)
	}
	go ask()
	select {
	case <-asked:
		test.Fatal("the next question went before the steered message's own turn")
	case <-time.After(300 * time.Millisecond):
	}
	session.readFrames(strings.NewReader(
		`{"type":"system","subtype":"init","model":"claude-haiku-5-5"}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"BANANA","user_message_uuids":["bbbb2222"]}` + "\n"))
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		test.Fatal("the next question still waits once the steered message's turn ended")
	}
	var got string
	if got = <-unasked; got != "person bbbb2222" {
		test.Errorf("the turn of its own was %q; want it from person, answering bbbb2222", got)
	}
}

// A steered message whose own turn never comes is given up on past the
// wait, and the next asked turn tells it Unanswered.
func TestASteeredMessageWithNoTurnOfItsOwnIsToldUnanswered(test *testing.T) {
	var previous time.Duration = wokenTurnWait
	wokenTurnWait = 100 * time.Millisecond
	var restore func() = func() { wokenTurnWait = previous }
	test.Cleanup(restore)
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	standInProcess(test, session)
	session.steered = map[string]string{"bbbb2222": "person"}
	session.waitForWokenTurns()
	if len(session.steered) != 0 {
		test.Errorf("steered = %v past the wait; want it given up", session.steered)
	}
	session.askWaiting = true
	session.readFrames(strings.NewReader(
		`{"type":"result","subtype":"success","is_error":false,"result":"DONE","user_message_uuids":["cccc3333"]}` + "\n"))
	var turn agent.Turn = <-session.turnEnded
	if !slices.Equal(turn.Unanswered, []string{"bbbb2222"}) {
		test.Errorf("the next turn told %v unanswered; want bbbb2222", turn.Unanswered)
	}
}

// A message steered into an asked turn that fails or is stopped gets no
// turn of its own: the turn tells it Unanswered, and the next question
// does not wait for it.
func TestAMessageSteeredIntoAFailedTurnIsToldUnanswered(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	standInProcess(test, session)
	session.steered = map[string]string{"bbbb2222": "person"}
	session.askWaiting = true
	session.readFrames(strings.NewReader(
		`{"type":"result","subtype":"error_during_execution","is_error":true,"user_message_uuids":["aaaa1111"]}` + "\n"))
	var turn agent.Turn = <-session.turnEnded
	if !turn.Failed || !slices.Equal(turn.Unanswered, []string{"bbbb2222"}) {
		test.Errorf("the failed turn is %+v; want bbbb2222 told unanswered", turn)
	}
	var began time.Time = time.Now()
	session.waitForWokenTurns()
	var waited time.Duration
	if waited = time.Since(began); waited > time.Second {
		test.Errorf("the next question waited %s for a message no turn will answer", waited)
	}
}
