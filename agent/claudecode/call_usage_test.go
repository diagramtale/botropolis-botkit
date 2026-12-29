// Tests of telling each call's tokens (BotDevTeam's
// docs/kai-widgets-design.md §A delivery bot's Status widget).

package claudecode

import (
	"slices"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestEachMainConversationCallsUsageIsToldOnce checks each call of the main
// conversation is told once, with its tokens, though its answer's content
// blocks come as several frames repeating its usage, and a sub-agent's
// call is not told.
func TestEachMainConversationCallsUsageIsToldOnce(test *testing.T) {
	var told []agent.CallUsage
	var session *ClaudeSession = &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
		taskOrigins:     map[string]string{},
		onUnaskedTurn:   func(origin string, turn agent.Turn) {},
		onCallUsage:     func(usage agent.CallUsage) { told = append(told, usage) },
	}
	session.askWaiting = true
	session.askOrigin = "person"
	var first string = `"usage":{"input_tokens":3,"cache_creation_input_tokens":30000,"cache_read_input_tokens":5000,"output_tokens":200}`
	var second string = `"usage":{"input_tokens":2,"cache_creation_input_tokens":400,"cache_read_input_tokens":35000,"output_tokens":90}`
	var output string = strings.Join([]string{
		`{"type":"assistant","session_id":"s1","parent_tool_use_id":null,"message":{"id":"m1",` + first +
			`,"content":[{"type":"text","text":"Looking."}]}}`,
		`{"type":"assistant","session_id":"s1","parent_tool_use_id":null,"message":{"id":"m1",` + first +
			`,"content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}]}}`,
		`{"type":"assistant","session_id":"s1","parent_tool_use_id":"t9","message":{"id":"m9",` +
			`"usage":{"input_tokens":1,"cache_creation_input_tokens":9000,"cache_read_input_tokens":0,"output_tokens":10},` +
			`"content":[{"type":"text","text":"A sub-agent."}]}}`,
		`{"type":"assistant","session_id":"s1","parent_tool_use_id":null,"message":{"id":"m2",` + second +
			`,"content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done"}`,
	}, "\n") + "\n"
	session.readFrames(strings.NewReader(output))
	var want []agent.CallUsage = []agent.CallUsage{
		{SessionIdentifier: "s1", InputTokens: 3, CacheCreationTokens: 30000, CacheReadTokens: 5000, OutputTokens: 200},
		{SessionIdentifier: "s1", InputTokens: 2, CacheCreationTokens: 400, CacheReadTokens: 35000, OutputTokens: 90},
	}
	if !slices.Equal(told, want) {
		test.Errorf("told %+v, want %+v: each main-conversation call once", told, want)
	}
	if told[0].ContextTokens() != 35003 {
		test.Errorf("the first call's context is %d, want 35003: its input, cached or not", told[0].ContextTokens())
	}
}
