// Tests of telling when Claude Code runs a turn by itself, on lines
// recorded from Claude Code 2.1.322 (BotDevTeam's docs/unanswered-messages-design.md
// §Waiting and batching).

package claudecode

import (
	"slices"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// newSessionTelling returns a session whose turns by itself are recorded
// in told, in order.
func newSessionTelling(told *[]bool) *ClaudeSession {
	var record func(running bool) = func(running bool) { *told = append(*told, running) }
	var leave func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) {}
	return &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
		taskOrigins:     map[string]string{},
		onUnaskedTurn:   leave,
		onTurnByItself:  record,
	}
}

// TestATurnClaudeCodeRunsByItselfIsToldAsItBeginsAndEnds checks a turn
// Claude Code runs by itself is told as it begins and ends.
func TestATurnClaudeCodeRunsByItselfIsToldAsItBeginsAndEnds(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	session.askWaiting = true
	session.askOrigin = "person"
	var output string = strings.Join([]string{
		`{"type":"system","subtype":"task_started","task_id":"a1","is_backgrounded":true}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"tests running"}`,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed"}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"Tests pass."}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"Pushing."}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"pushed"}`,
	}, "\n") + "\n"
	session.readFrames(strings.NewReader(output))
	if !slices.Equal(told, []bool{true, false}) {
		test.Errorf("told %v, want [true false]: once as the woken turn began, once as it ended", told)
	}
}

// TestAnAskedTurnIsNotToldAsATurnByItself checks an asked turn is not told
// as a turn by itself.
func TestAnAskedTurnIsNotToldAsATurnByItself(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	session.askWaiting = true
	session.askOrigin = "person"
	session.readFrames(strings.NewReader(
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"Looking."}]}}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"done"}` + "\n"))
	if len(told) != 0 {
		test.Errorf("told %v for a turn a question asked for", told)
	}
}

// TestATurnByItselfCutOffByTheProcessEndingIsToldEnded checks a turn by
// itself cut off by the process ending is told ended.
func TestATurnByItselfCutOffByTheProcessEndingIsToldEnded(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	session.readFrames(strings.NewReader(
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"Working."}]}}` + "\n"))
	if !slices.Equal(told, []bool{true, false}) {
		test.Errorf("told %v, want [true false]: the output closing ends the turn", told)
	}
}
