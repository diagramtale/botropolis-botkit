// Tests of reading Claude Code's frames, on lines recorded from Claude Code
// 2.1.322.

package claudecode

import (
	"encoding/json"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/internal/subprocess"
)

// TestAResultClosesATurnWithItsAnswer checks a result closes a turn with
// its answer.
func TestAResultClosesATurnWithItsAnswer(test *testing.T) {
	var decoded frame
	var err error
	decoded, err = decodeFrame([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"pong","modelUsage":{"claude-haiku-5-5":{"contextWindow":1000000}}}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	if !decoded.endsTurn() || decoded.turnFailed() || decoded.Result != "pong" {
		test.Errorf("read %+v", decoded)
	}
	var window int
	if window = decoded.contextWindow("claude-haiku-5-5"); window != 1000000 {
		test.Errorf("contextWindow = %d, want 1000000", window)
	}
	if window = decoded.contextWindow("another-model"); window != 1000000 {
		test.Errorf("contextWindow for an unreported model = %d, want the largest reported", window)
	}
}

// TestAResultThatDoesNotSaySuccessIsAFailure checks a result that does not
// say success is a failure.
func TestAResultThatDoesNotSaySuccessIsAFailure(test *testing.T) {
	var line string
	for _, line = range []string{
		`{"type":"result","subtype":"error_during_execution","is_error":true,"result":""}`,
		`{"type":"result","subtype":"success","is_error":true,"result":"x"}`,
		`{"type":"result","subtype":"success","result":"x"}`,
		`{"type":"result","subtype":"error_max_turns","is_error":false,"result":"x"}`,
	} {
		var decoded frame
		var err error
		decoded, err = decodeFrame([]byte(line))
		if err != nil {
			test.Fatalf("decodeFrame(%s): %v", line, err)
		}
		if !decoded.turnFailed() {
			test.Errorf("%s was read as a success", line)
		}
	}
}

// TestTheMainConversationsUsageIsTheContext checks the main conversations
// usage is the context.
func TestTheMainConversationsUsageIsTheContext(test *testing.T) {
	var decoded frame
	var err error
	decoded, err = decodeFrame([]byte(`{"type":"assistant","parent_tool_use_id":null,"message":{"usage":{"input_tokens":2,"cache_creation_input_tokens":300,"cache_read_input_tokens":4000}}}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	var tokens int
	var counted bool
	tokens, counted = decoded.contextTokens()
	if !counted || tokens != 4302 {
		test.Errorf("contextTokens = %d, %v; want 4302, true", tokens, counted)
	}
}

// TestASubAgentsUsageIsNotTheContext checks a sub agents usage is not the
// context.
func TestASubAgentsUsageIsNotTheContext(test *testing.T) {
	var decoded frame
	var err error
	decoded, err = decodeFrame([]byte(`{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"usage":{"input_tokens":2,"cache_creation_input_tokens":300,"cache_read_input_tokens":4000}}}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	var counted bool
	_, counted = decoded.contextTokens()
	if counted {
		test.Error("a sub-agent's usage was counted as the main conversation's context")
	}
}

// TestInitNamesTheModel checks init names the model.
func TestInitNamesTheModel(test *testing.T) {
	var decoded frame
	var err error
	decoded, err = decodeFrame([]byte(`{"type":"system","subtype":"init","session_id":"cc28","model":"claude-haiku-5-5"}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	if !decoded.startsTurn() || decoded.Model != "claude-haiku-5-5" {
		test.Errorf("read %+v", decoded)
	}
}

// TestTheArgumentsContinueAndCarryTheInstructions checks the arguments
// continue and carry the instructions.
func TestTheArgumentsContinueAndCarryTheInstructions(test *testing.T) {
	var collected []string
	var err error
	collected, err = arguments(agentRequest(true, "You are Kai."), agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("arguments: %v", err)
	}
	if !containsInOrder(collected, "--continue") || !containsInOrder(collected, "--append-system-prompt", "You are Kai.") ||
		!containsInOrder(collected, "--input-format", "stream-json") || !containsInOrder(collected, "--dangerously-skip-permissions") {
		test.Errorf("arguments = %q", collected)
	}
	collected, err = arguments(agentRequest(false, ""), agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("arguments: %v", err)
	}
	if containsInOrder(collected, "--continue") || containsInOrder(collected, "--append-system-prompt") {
		test.Errorf("a fresh session with no instructions got %q", collected)
	}
}

// TestAQuestionIsOneLine checks a question is one line.
func TestAQuestionIsOneLine(test *testing.T) {
	var line []byte
	var err error
	line, err = encodeUserMessage("two\nlines")
	if err != nil {
		test.Fatalf("encodeUserMessage: %v", err)
	}
	var newlines int
	var character byte
	for _, character = range line {
		if character == '\n' {
			newlines++
		}
	}
	if newlines != 1 || line[len(line)-1] != '\n' {
		test.Errorf("the encoded question %q is not exactly one line", line)
	}
}

// TestAResultNoQuestionWaitsForIsNotHandedToTheNext checks a result no
// question waits for is not handed to the next.
func TestAResultNoQuestionWaitsForIsNotHandedToTheNext(test *testing.T) {
	var session *ClaudeSession = &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
	}
	var stray frame
	var err error
	stray, err = decodeFrame([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"compacted by itself"}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	session.handleFrame(stray, false)
	var turn agent.Turn
	select {
	case turn = <-session.turnEnded:
		test.Fatalf("a result no question waited for was kept for the next: %+v", turn)
	default:
	}

	session.askWaiting = true
	var answer frame
	answer, err = decodeFrame([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"the answer"}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	session.handleFrame(answer, false)
	select {
	case turn = <-session.turnEnded:
		if turn.Text != "the answer" {
			test.Errorf("the waiting question got %+v", turn)
		}
	default:
		test.Fatal("the waiting question got no result")
	}
}

// TestASecondAnswerToOneControlDoesNotBlockTheReader checks a second answer
// to one control does not block the reader.
func TestASecondAnswerToOneControlDoesNotBlockTheReader(test *testing.T) {
	var answered chan controlResponse = make(chan controlResponse, 1)
	var session *ClaudeSession = &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{"devteam-1": answered},
	}
	var duplicate frame
	var err error
	duplicate, err = decodeFrame([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"devteam-1","response":{}}}`))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	var handledBoth chan struct{} = make(chan struct{})
	var handleTwice func() = func() {
		session.handleFrame(duplicate, false)
		session.handleFrame(duplicate, false)
		close(handledBoth)
	}
	go handleTwice()
	select {
	case <-handledBoth:
	case <-time.After(2 * time.Second):
		test.Fatal("a second answer to one control blocked the reader")
	}
}

// TestTheToolServerIsGivenAsMCPConfiguration checks the tool server is
// given as MCP configuration.
func TestTheToolServerIsGivenAsMCPConfiguration(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "")
	request.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/usr/bin/devteam", Arguments: []string{"mcp", "-socket", "/s"}}
	var collected []string
	var err error
	collected, err = arguments(request, agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("arguments: %v", err)
	}
	var want string = `{"mcpServers":{"devteam":{"args":["mcp","-socket","/s"],"command":"/usr/bin/devteam"}}}`
	if !containsInOrder(collected, "--mcp-config", want) {
		test.Errorf("arguments = %q, want --mcp-config %s", collected, want)
	}
}

// TestATurnWokenByBackgroundWorkGoesToTheOriginThatStartedIt checks a turn
// woken by background work goes to the origin that started it.
func TestATurnWokenByBackgroundWorkGoesToTheOriginThatStartedIt(test *testing.T) {
	var delivered chan [2]string = make(chan [2]string, 1)
	var receive func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) {
		delivered <- [2]string{origin, turn.Text}
	}
	var session *ClaudeSession = &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
		taskOrigins:     map[string]string{},
		onUnaskedTurn:   receive,
	}
	session.askWaiting = true
	session.askOrigin = "bot-conversation"
	var line string
	for _, line = range []string{
		`{"type":"system","subtype":"task_started","task_id":"a1","is_backgrounded":true}`,
		`{"type":"system","subtype":"task_started","task_id":"b2","owned_by_subagent":true}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"verifying"}`,
		`{"type":"system","subtype":"task_notification","task_id":"b2","status":"completed"}`,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"VERIFIED"}`,
	} {
		var decoded frame
		var err error
		decoded, err = decodeFrame([]byte(line))
		if err != nil {
			test.Fatalf("decodeFrame(%s): %v", line, err)
		}
		session.handleFrame(decoded, false)
	}
	var turn agent.Turn
	if turn = <-session.turnEnded; turn.Text != "verifying" {
		test.Errorf("the asked turn got %q", turn.Text)
	}
	var got [2]string
	select {
	case got = <-delivered:
		if got != [2]string{"bot-conversation", "VERIFIED"} {
			test.Errorf("the woken turn went to %q with %q", got[0], got[1])
		}
	case <-time.After(2 * time.Second):
		test.Fatal("the woken turn was not handed over")
	}
}

// TestWorkReportedDuringATurnWakesNoTurnOfItsOwn checks work reported
// during a turn wakes no turn of its own.
func TestWorkReportedDuringATurnWakesNoTurnOfItsOwn(test *testing.T) {
	var woken int
	var count func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) { woken++ }
	var session *ClaudeSession = &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
		taskOrigins:     map[string]string{},
		onUnaskedTurn:   count,
	}
	session.askWaiting = true
	session.askOrigin = "person"
	var line string
	for _, line = range []string{
		`{"type":"system","subtype":"task_started","task_id":"a1","is_backgrounded":true}`,
		`{"type":"system","subtype":"task_started","task_id":"f1","is_backgrounded":false}`,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed"}`,
		`{"type":"system","subtype":"task_notification","task_id":"f1","status":"completed"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done, with the report folded in"}`,
	} {
		var decoded frame
		var err error
		decoded, err = decodeFrame([]byte(line))
		if err != nil {
			test.Fatalf("decodeFrame(%s): %v", line, err)
		}
		session.handleFrame(decoded, false)
	}
	if len(session.unclaimedReports) != 0 {
		test.Errorf("work reported during a turn waits for woken turns: %v", session.unclaimedReports)
	}
	var turn agent.Turn
	if turn = <-session.turnEnded; turn.Text != "done, with the report folded in" {
		test.Errorf("the asked turn got %q", turn.Text)
	}
}

// mustDecode decodes line, failing the test when it is no frame.
func mustDecode(test *testing.T, line string) frame {
	test.Helper()
	var decoded frame
	var err error
	decoded, err = decodeFrame([]byte(line))
	if err != nil {
		test.Fatalf("decodeFrame: %v", err)
	}
	return decoded
}

// TestATurnReportsWhatTheBotSaysItsToolsAndItsReasoningAsTheyCome checks a
// turn reports what the bot says its tools and its reasoning as they come.
func TestATurnReportsWhatTheBotSaysItsToolsAndItsReasoningAsTheyCome(test *testing.T) {
	var reports []agent.Turn
	var record agent.ProgressReport = func(turn agent.Turn) { reports = append(reports, turn) }
	var session *ClaudeSession = &ClaudeSession{
		turnEnded: make(chan agent.Turn, 1), pendingControls: map[string]chan controlResponse{},
		askWaiting: true, askProgress: record,
	}
	var feed func(line string) = func(line string) {
		var report agent.ProgressReport
		var snapshot agent.Turn
		report, snapshot = session.handleFrame(mustDecode(test, line), false)
		if report != nil {
			report(snapshot)
		}
	}
	// Shaped as Claude Code 2.1.311 writes thinking_tokens: estimated_tokens
	// is the running total of one thinking block, estimated_tokens_delta
	// what the frame adds.
	feed(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":700,"estimated_tokens_delta":700}`)
	feed(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":1200,"estimated_tokens_delta":500}`)
	feed(`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"thinking","thinking":""},{"type":"text","text":"Creating it."},{"type":"tool_use","id":"toolu_a","name":"mcp__devteam__create_project","input":{"name":"site"}}]}}`)
	feed(`{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"text","text":"a sub-agent speaking"},{"type":"tool_use","id":"toolu_s","name":"Read","input":{"file_path":"/x"}}]}}`)
	feed(`{"type":"user","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_s","is_error":true,"content":"a sub-agent's failure"}]}}`)
	feed(`{"type":"user","parent_tool_use_id":null,"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_a","content":"ok"}]}}`)
	feed(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":300,"estimated_tokens_delta":300}`)
	feed(`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"tool_use","id":"toolu_b","name":"Bash","input":{"command":"make"}}]}}`)
	feed(`{"type":"user","parent_tool_use_id":null,"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_b","is_error":true,"content":[{"type":"text","text":"Exit code 2"},{"type":"text","text":"make: *** No targets."}]}]}}`)
	feed(`{"type":"result","subtype":"success","is_error":false,"result":"Created."}`)

	if len(reports) != 6 {
		test.Fatalf("%d reports, want one for each reasoning and main conversation frame but the successful result: %+v", len(reports), reports)
	}
	var first agent.Turn = reports[2]
	if first.ThinkingTokens != 1200 || len(first.Steps) != 2 ||
		first.Steps[0].Kind != agent.StepText || first.Steps[0].Text != "Creating it." || first.Steps[0].ThinkingTokens != 1200 ||
		first.Steps[1].Kind != agent.StepToolCall || first.Steps[1].Tool.Name != "mcp__devteam__create_project" {
		test.Errorf("the turn so far is %+v", first)
	}
	var ended agent.Turn = <-session.turnEnded
	if ended.Text != "Created." || ended.ThinkingTokens != 1500 || len(ended.Steps) != 4 {
		test.Fatalf("the ended turn is %+v: its answer, its reasoning summed over thinking blocks, and its four steps", ended)
	}
	var call agent.Step = ended.Steps[2]
	if call.Kind != agent.StepToolCall || call.Tool.Name != "Bash" || call.ThinkingTokens != 1500 {
		test.Errorf("the second call is %+v, want Bash after 1,500 tokens of reasoning", call)
	}
	var failure agent.Step = ended.Steps[3]
	if failure.Kind != agent.StepToolFailure || failure.Tool.Name != "Bash" || failure.Tool.Identifier != "toolu_b" ||
		failure.Text != "Exit code 2\nmake: *** No targets." {
		test.Errorf("the failure is %+v, want Bash's, matched by its tool_use_id, with its error text", failure)
	}
}

// TestTheContextIsCountedFromFramesThatAlsoCarryWork checks the context is
// counted from frames that also carry work.
func TestTheContextIsCountedFromFramesThatAlsoCarryWork(test *testing.T) {
	var session *ClaudeSession = &ClaudeSession{turnEnded: make(chan agent.Turn, 1), pendingControls: map[string]chan controlResponse{}}
	session.handleFrame(mustDecode(test, `{"type":"assistant","parent_tool_use_id":null,"message":{"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":30000},"content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`), false)
	var tokens int
	if tokens = session.Status().ContextTokens; tokens != 30030 {
		test.Errorf("ContextTokens = %d after a frame with a tool call, want 30030", tokens)
	}
}

// TestUsageIsReadFromWhatClaudeCodeAnswers checks usage is read from what
// Claude Code answers.
func TestUsageIsReadFromWhatClaudeCodeAnswers(test *testing.T) {
	// Trimmed from Claude Code 2.1.322's get_usage answer, 2026-11-12.
	var answer string = `{"subscription_type":"max","rate_limits":{"five_hour":null,` +
		`"seven_day":{"utilization":7,"resets_at":"2026-11-19T10:00:00.351201+00:00","limit_dollars":null},` +
		`"seven_day_opus":null,"limits":[{"a":1}],"member_dashboard_available":true,"weekly_scoped_shares":[],` +
		`"spend":{"x":1}},"behaviors":{},"session":{}}`
	var usage agent.Usage
	var err error
	usage, err = parseUsage(json.RawMessage(answer))
	if err != nil {
		test.Fatalf("parseUsage: %v", err)
	}
	if usage.Plan != "max" || len(usage.Limits) != 1 || usage.Limits[0].Percent != 7 || usage.Limits[0].Window != 7*24*time.Hour {
		test.Errorf("read %+v, want the max plan and the weekly limit at 7%%", usage)
	}
}

// TestAnEmptyConversationIsToldApartFromOneHoldingAnything checks an empty
// conversation is told apart from one holding anything.
func TestAnEmptyConversationIsToldApartFromOneHoldingAnything(test *testing.T) {
	// Claude Code 2.1.325's export_conversation answers, 2026-11-15: a
	// --continue in a folder with no conversation, one whose only entry is
	// a /compact refused for having nothing to compact, and one exchange.
	var answer string
	var wanted bool
	for answer, wanted = range map[string]bool{
		`{"text":"","default_filename":"conversation-2026-11-15-173248.txt"}`:                                                    false,
		`{"text":"\n\u276f /compact\n  \u23bf  Error: No messages to compact","default_filename":"2026-11-15-173249-local.txt"}`: true,
		`{"text":"\n\u276f Reply with just the word ok.\n\n\u25cf ok","default_filename":"2026-11-15-173249-reply.txt"}`:         true,
	} {
		var has bool
		var err error
		has, err = parseConversationExport(json.RawMessage(answer))
		if err != nil || has != wanted {
			test.Errorf("parseConversationExport(%s) = %v, %v; want %v", answer, has, err, wanted)
		}
	}
}

// TestAnExportWithoutItsTextIsAnErrorNotAnEmptyConversation checks an
// export without its text is an error not an empty conversation.
func TestAnExportWithoutItsTextIsAnErrorNotAnEmptyConversation(test *testing.T) {
	var answer string
	for _, answer = range []string{`{}`, `{"text":null}`, `not json`} {
		var err error
		_, err = parseConversationExport(json.RawMessage(answer))
		if err == nil {
			test.Errorf("parseConversationExport(%s) took it as an answer", answer)
		}
	}
}

// feedAll hands session each line in order, telling the progress report as
// the reader does.
func feedAll(test *testing.T, session *ClaudeSession, lines ...string) {
	test.Helper()
	var line string
	for _, line = range lines {
		var report agent.ProgressReport
		var snapshot agent.Turn
		report, snapshot = session.handleFrame(mustDecode(test, line), false)
		if report != nil {
			report(snapshot)
		}
	}
}

// TestABackgroundTaskATurnStartsIsReportedWithItsDescriptionAndASubAgentsIsNot
// checks a background task a turn starts is reported with its description
// and a sub agents is not.
func TestABackgroundTaskATurnStartsIsReportedWithItsDescriptionAndASubAgentsIsNot(test *testing.T) {
	var reports []agent.Turn
	var record agent.ProgressReport = func(turn agent.Turn) { reports = append(reports, turn) }
	var session *ClaudeSession = &ClaudeSession{
		turnEnded: make(chan agent.Turn, 1), pendingControls: map[string]chan controlResponse{},
		taskOrigins: map[string]string{}, askWaiting: true, askOrigin: "bot-conversation", askProgress: record,
	}
	// Shaped as Claude Code 2.1.322 writes task_started: description is the
	// Agent tool's description.
	feedAll(test, session,
		`{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"toolu_1","description":"Verify task 4 criteria","subagent_type":"general-purpose","is_backgrounded":true,"task_type":"local_agent"}`,
		`{"type":"system","subtype":"task_started","task_id":"s1","description":"a sub-agent's own search","owned_by_subagent":true,"is_backgrounded":true}`,
		`{"type":"system","subtype":"task_started","task_id":"f1","description":"waited for","is_backgrounded":false}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Verifying now."}`,
	)
	var want []agent.BackgroundTask = []agent.BackgroundTask{{Identifier: "a1", Description: "Verify task 4 criteria"}}
	if len(reports) != 1 || !slices.Equal(reports[0].StartedTasks, want) {
		test.Errorf("progress reports %+v, want one with the backgrounded task of the main conversation", reports)
	}
	var ended agent.Turn = <-session.turnEnded
	if !slices.Equal(ended.StartedTasks, want) || len(ended.ReportedTasks) != 0 {
		test.Errorf("the ended turn started %+v and took up %+v", ended.StartedTasks, ended.ReportedTasks)
	}
}

// TestATaskReportedDuringATurnIsTakenUpByThatTurn checks a task reported
// during a turn is taken up by that turn.
func TestATaskReportedDuringATurnIsTakenUpByThatTurn(test *testing.T) {
	var session *ClaudeSession = &ClaudeSession{
		turnEnded: make(chan agent.Turn, 1), pendingControls: map[string]chan controlResponse{},
		taskOrigins: map[string]string{}, askWaiting: true, askOrigin: "bot-conversation",
	}
	feedAll(test, session,
		`{"type":"system","subtype":"task_started","task_id":"a1","description":"Verify task 4","is_backgrounded":true}`,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed","summary":"done"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"VERIFIED"}`,
	)
	var ended agent.Turn = <-session.turnEnded
	if !slices.Equal(ended.ReportedTasks, []agent.BackgroundTask{{Identifier: "a1"}}) {
		test.Errorf("the asked turn took up %+v, want task a1, completed", ended.ReportedTasks)
	}
}

// TestATaskReportedBetweenTurnsGoesWithTheTurnItWakesFailedUnlessCompleted
// checks a task reported between turns goes with the turn it wakes failed
// unless completed.
func TestATaskReportedBetweenTurnsGoesWithTheTurnItWakesFailedUnlessCompleted(test *testing.T) {
	var woken chan agent.Turn = make(chan agent.Turn, 2)
	var receive func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) { woken <- turn }
	var session *ClaudeSession = &ClaudeSession{
		turnEnded: make(chan agent.Turn, 1), pendingControls: map[string]chan controlResponse{},
		taskOrigins: map[string]string{}, onUnaskedTurn: receive, askWaiting: true, askOrigin: "bot-conversation",
	}
	feedAll(test, session,
		`{"type":"system","subtype":"task_started","task_id":"a1","description":"Verify task 4","is_backgrounded":true}`,
		`{"type":"system","subtype":"task_started","task_id":"b2","description":"Run the tests","is_backgrounded":true}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Started both."}`,
	)
	<-session.turnEnded
	feedAll(test, session,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"VERIFIED"}`,
		`{"type":"system","subtype":"task_notification","task_id":"b2","status":"failed"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"The tests could not run."}`,
	)
	// Each woken turn is handed over on a goroutine of its own, so the two
	// may arrive in either order; each is matched by its answer.
	var wanted map[string][]agent.BackgroundTask = map[string][]agent.BackgroundTask{
		"VERIFIED": {{Identifier: "a1"}}, "The tests could not run.": {{Identifier: "b2", Failed: true}},
	}
	for range wanted {
		var turn agent.Turn
		select {
		case turn = <-woken:
			if !slices.Equal(turn.ReportedTasks, wanted[turn.Text]) || len(turn.StartedTasks) != 0 {
				test.Errorf("the woken turn %q took up %+v and started %+v, want %+v", turn.Text, turn.ReportedTasks,
					turn.StartedTasks, wanted[turn.Text])
			}
		case <-time.After(2 * time.Second):
			test.Fatal("a woken turn was not handed over")
		}
	}
}

// wokenTurn is a turn Claude Code ran by itself, as handed over.
type wokenTurn struct {
	origin string
	turn   agent.Turn
}

// twoBotsVerifying returns a session in which bots X and Y have each asked
// for a verification, each started in the background, and X's verifier has
// reported between turns and woken a turn, during which Y's reports; the
// turns Claude Code runs by itself go to woken.
func twoBotsVerifying(test *testing.T, woken chan wokenTurn) *ClaudeSession {
	test.Helper()
	var receive func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) {
		woken <- wokenTurn{origin, turn}
	}
	var session *ClaudeSession = &ClaudeSession{
		turnEnded: make(chan agent.Turn, 1), pendingControls: map[string]chan controlResponse{},
		taskOrigins: map[string]string{}, onUnaskedTurn: receive,
	}
	var bot string
	for _, bot = range []string{"X", "Y"} {
		session.askWaiting = true
		session.askOrigin = bot
		feedAll(test, session,
			`{"type":"system","subtype":"task_started","task_id":"verify-`+bot+`","description":"Verify","is_backgrounded":true}`,
			`{"type":"result","subtype":"success","is_error":false,"result":"Verifying."}`,
		)
		<-session.turnEnded
	}
	feedAll(test, session,
		`{"type":"system","subtype":"task_notification","task_id":"verify-X","status":"completed"}`,
		`{"type":"system","subtype":"init","model":"claude-opus-5-5"}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"X: VERIFIED"}]}}`,
		`{"type":"system","subtype":"task_notification","task_id":"verify-Y","status":"completed"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"X: VERIFIED"}`,
	)
	return session
}

// nextWoken waits for the next turn handed over.
func nextWoken(test *testing.T, woken chan wokenTurn) wokenTurn {
	test.Helper()
	var handed wokenTurn
	select {
	case handed = <-woken:
		return handed
	case <-time.After(2 * time.Second):
		test.Fatal("no woken turn was handed over")
		return wokenTurn{}
	}
}

// TestAReportDuringAWokenTurnThatGetsATurnOfItsOwnGoesWithThatTurnToItsOrigin
// checks a report during a woken turn that gets a turn of its own goes with
// that turn to its origin.
func TestAReportDuringAWokenTurnThatGetsATurnOfItsOwnGoesWithThatTurnToItsOrigin(test *testing.T) {
	var woken chan wokenTurn = make(chan wokenTurn, 2)
	var session *ClaudeSession = twoBotsVerifying(test, woken)
	var first wokenTurn = nextWoken(test, woken)
	if first.origin != "X" || !slices.Equal(first.turn.ReportedTasks, []agent.BackgroundTask{{Identifier: "verify-X"}}) {
		test.Errorf("the first woken turn went to %q taking up %+v, want X with X's report alone", first.origin, first.turn.ReportedTasks)
	}
	feedAll(test, session,
		`{"type":"system","subtype":"init","model":"claude-opus-5-5"}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"Y: VERIFIED"}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Y: VERIFIED"}`,
	)
	var second wokenTurn = nextWoken(test, woken)
	if second.origin != "Y" || second.turn.Text != "Y: VERIFIED" ||
		!slices.Equal(second.turn.ReportedTasks, []agent.BackgroundTask{{Identifier: "verify-Y"}}) {
		test.Errorf("the second woken turn went to %q with %q taking up %+v, want Y's verdict to Y", second.origin,
			second.turn.Text, second.turn.ReportedTasks)
	}
	if len(session.unclaimedReports) != 0 || session.wokenTurnRunning {
		test.Errorf("left %+v, running %v", session.unclaimedReports, session.wokenTurnRunning)
	}
}

// TestAReportFoldedIntoAWokenTurnHoldsUpTheNextQuestionOnlyBriefly checks a
// report folded into a woken turn holds up the next question only briefly.
func TestAReportFoldedIntoAWokenTurnHoldsUpTheNextQuestionOnlyBriefly(test *testing.T) {
	var shortened time.Duration = 50 * time.Millisecond
	var previous time.Duration = foldedReportWait
	foldedReportWait = shortened
	var restore func() = func() { foldedReportWait = previous }
	test.Cleanup(restore)
	var woken chan wokenTurn = make(chan wokenTurn, 2)
	var session *ClaudeSession = twoBotsVerifying(test, woken)
	nextWoken(test, woken)
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(exec.Command("sleep", "10"))
	if err != nil {
		test.Fatalf("starting a process to stand for Claude Code: %v", err)
	}
	var stopProcess func() = func() { process.Stop(time.Second) }
	test.Cleanup(stopProcess)
	session.process = process
	var began time.Time = time.Now()
	session.waitForWokenTurns()
	var waited time.Duration
	if waited = time.Since(began); waited > 2*time.Second {
		test.Errorf("the question waited %s for a turn that never came", waited)
	}
	if len(session.unclaimedReports) != 0 {
		test.Errorf("the folded report was kept: %+v", session.unclaimedReports)
	}
}

// readTurns feeds lines to a session through readFrames, one reader for
// them all, asking a question before each result, and returns the turns it
// handed over.
func readTurns(test *testing.T, lines ...string) []agent.Turn {
	test.Helper()
	var session *ClaudeSession = &ClaudeSession{
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
		taskOrigins:     map[string]string{},
	}
	var reader *io.PipeReader
	var writer *io.PipeWriter
	reader, writer = io.Pipe()
	var done chan struct{} = make(chan struct{})
	var readAll func() = func() {
		defer close(done)
		session.readFrames(reader)
	}
	go readAll()
	var turns []agent.Turn
	var line string
	for _, line = range lines {
		var ends bool = strings.Contains(line, `"type":"result"`)
		if ends {
			session.stateMutex.Lock()
			session.askWaiting = true
			session.stateMutex.Unlock()
		}
		var err error
		if _, err = writer.Write([]byte(line + "\n")); err != nil {
			test.Fatalf("writing the output: %v", err)
		}
		if ends {
			var turn agent.Turn
			select {
			case turn = <-session.turnEnded:
				turns = append(turns, turn)
			case <-time.After(2 * time.Second):
				test.Fatal("the result handed over no turn")
			}
		}
	}
	writer.Close()
	<-done
	return turns
}

// TestAnUnreadableLineLeavesTheFinalTextWholeAndMarksTheTurn checks an
// unreadable line leaves the final text whole and marks the turn.
func TestAnUnreadableLineLeavesTheFinalTextWholeAndMarksTheTurn(test *testing.T) {
	var turns []agent.Turn = readTurns(test,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"All done."}]}}`,
		`{"type":"system","subtype":"task_notifi`,
		`{"type":"result","subtype":"success","is_error":false,"result":"All done."}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Next."}`,
	)
	if len(turns) != 2 {
		test.Fatalf("handed over %d turns, want 2: %+v", len(turns), turns)
	}
	if turns[0].Text != "All done." || !turns[0].OutputLost {
		test.Errorf("the turn with an unreadable line: text %q, output lost %v; want the result whole, marked", turns[0].Text, turns[0].OutputLost)
	}
	if turns[1].Text != "Next." || turns[1].OutputLost {
		test.Errorf("the next turn: text %q, output lost %v; want it unmarked", turns[1].Text, turns[1].OutputLost)
	}
}

// TestAFrameWithAFieldOfAnUnexpectedTypeIsStillRead checks a frame with a
// field of an unexpected type is still read.
func TestAFrameWithAFieldOfAnUnexpectedTypeIsStillRead(test *testing.T) {
	var decoded frame = mustDecode(test,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"failed","message":"exit code 144"}`)
	var task agent.BackgroundTask
	var isReport bool
	task, isReport = decoded.reportedTask()
	if !isReport || task.Identifier != "a1" || !task.Failed {
		test.Errorf("read %+v, report %v; want task a1 reported failed", task, isReport)
	}
	var turns []agent.Turn = readTurns(test,
		`{"type":"system","subtype":"task_updated","task_id":"a1","status":{"code":144}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"All done."}`,
	)
	if len(turns) != 1 || turns[0].Text != "All done." || turns[0].OutputLost {
		test.Errorf("handed over %+v; want one turn, its text whole, not marked lost", turns)
	}
}

// TestABackgroundTaskEndingAsTheTurnEndsLeavesOneFinalText checks a
// background task ending as the turn ends leaves one final text.
func TestABackgroundTaskEndingAsTheTurnEndsLeavesOneFinalText(test *testing.T) {
	var turns []agent.Turn = readTurns(test,
		`{"type":"system","subtype":"task_started","task_id":"a1","is_backgrounded":true,"description":"run the server"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Stopped the extra server."}]}}`,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"killed"}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Stopped the extra server."}`,
	)
	if len(turns) != 1 {
		test.Fatalf("handed over %d turns, want 1: %+v", len(turns), turns)
	}
	if turns[0].Text != "Stopped the extra server." || turns[0].OutputLost {
		test.Errorf("text %q, output lost %v; want the final text once, as said", turns[0].Text, turns[0].OutputLost)
	}
}
