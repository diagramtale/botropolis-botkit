// Tests of the OpenCode starter and session against a fake OpenCode HTTP
// server: recorded event streams mapped to turns, and the session's
// controls (AC10, AC11; BotDevTeam's docs/opencode-harness-design.md §Acceptance
// criteria).

package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestStartCreatesTheSessionInTheBotsFolderOnItsModel starts a session and
// reads back what the fake was asked: the session created in the bot's
// working folder on its provider/model, and the session reporting both;
// Stop ends the server and removes its configuration.
func TestStartCreatesTheSessionInTheBotsFolderOnItsModel(test *testing.T) {
	var devteamFolder string = test.TempDir()
	var workingFolder string = test.TempDir()
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_test")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: devteamFolder, launch: fake.launch}
	var request agent.SessionRequest = deliveryBotRequest(workingFolder)
	request.Model = "anthropic/claude-opus-5-5#high"
	var session agent.Session
	var err error
	session, err = starter.Start(request)
	if err != nil {
		test.Fatalf("starting the session: %v", err)
	}
	var created createSessionRequest
	var createdOK bool
	created, createdOK = fake.createdRequest()
	if !createdOK {
		test.Fatal("the starter created no session")
	}
	if created.Location.Directory != workingFolder {
		test.Errorf("the session was created in %q, want %q", created.Location.Directory, workingFolder)
	}
	var wantModel modelReference = modelReference{ProviderIdentifier: "anthropic", Identifier: "claude-opus-5-5", Variant: "high"}
	if created.Model == nil || *created.Model != wantModel {
		test.Errorf("the session was created on %+v, want %+v", created.Model, wantModel)
	}
	var status agent.Status = session.Status()
	if status.SessionIdentifier != "ses_test" || status.Model != "anthropic/claude-opus-5-5#high" {
		test.Errorf("the session reports %+v, want ses_test on anthropic/claude-opus-5-5#high", status)
	}
	var entries []os.DirEntry
	entries, _ = os.ReadDir(filepath.Join(devteamFolder, "opencode"))
	if len(entries) != 1 {
		test.Fatalf("devteam's opencode folder holds %d configurations, want 1", len(entries))
	}
	session.Stop()
	entries, _ = os.ReadDir(filepath.Join(devteamFolder, "opencode"))
	if len(entries) != 0 || !fake.process.wasStopped() {
		test.Errorf("after Stop, %d configurations remain and the server stopped is %t; want none and stopped",
			len(entries), fake.process.wasStopped())
	}
}

// TestAModelThatIsNotProviderSlashModelIsRefused starts a session on a
// model with no provider: it is refused before any server starts.
func TestAModelThatIsNotProviderSlashModelIsRefused(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_test")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var request agent.SessionRequest = deliveryBotRequest(test.TempDir())
	request.Model = "opus"
	var err error
	_, err = starter.Start(request)
	if err == nil || !strings.Contains(err.Error(), "provider/model") || fake.launchedCommand() != nil {
		test.Errorf("starting on opus answered %v; want refused before any server started", err)
	}
}

// TestATextTurnMapsToItsTextStep answers a question with the recorded
// text-only stream: one text step, the final answer, and its reasoning and
// context tokens (AC10).
func TestATextTurnMapsToItsTextStep(test *testing.T) {
	var script []byte = readTestdata(test, "text-turn.events")
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_db338e069ffe2vxwU2lwoXClxm", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Reply with the single word OK and nothing else.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	var asked []string = fake.askedQuestions()
	if len(asked) != 1 || asked[0] != "Reply with the single word OK and nothing else." {
		test.Errorf("the session was asked %q, want the question once", asked)
	}
	if turn.Failed {
		test.Errorf("the turn failed: %q", turn.Text)
	}
	if turn.Text != "OK" {
		test.Errorf("the turn's answer is %q, want OK", turn.Text)
	}
	var wantSteps []agent.Step = []agent.Step{{Kind: agent.StepText, Text: "OK"}}
	if !reflect.DeepEqual(turn.Steps, wantSteps) {
		test.Errorf("the turn's steps are %+v, want %+v", turn.Steps, wantSteps)
	}
	if turn.ThinkingTokens != 26 {
		test.Errorf("the turn's thinking tokens are %d, want 26", turn.ThinkingTokens)
	}
	var status agent.Status = session.Status()
	if status.ContextTokens != 11955 {
		test.Errorf("the context holds %d tokens, want 11955", status.ContextTokens)
	}
	if status.Model != "opencode/subq-savant-1.4-free" {
		test.Errorf("the session's model is %q, want opencode/subq-savant-1.4-free", status.Model)
	}
}

// TestAToolTurnMapsToItsCallAndAnswer answers a question with the recorded
// tool stream: the call, then the final text, in order (AC10).
func TestAToolTurnMapsToItsCallAndAnswer(test *testing.T) {
	var script []byte = readTestdata(test, "tool-turn.events")
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_db337f1e3ffeJUh01iNsJxfQql", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Run echo hi with the bash tool.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	if turn.Text != "hi" {
		test.Errorf("the turn's answer is %q, want hi", turn.Text)
	}
	var wantSteps []agent.Step = []agent.Step{
		{Kind: agent.StepToolCall, Tool: agent.ToolCall{
			Identifier: "call_0af71b8a6721fcc7c0d3e364", Name: "shell", Input: json.RawMessage(`{"command":"echo hi"}`),
		}},
		{Kind: agent.StepText, Text: "hi", ThinkingTokens: 128},
	}
	if !reflect.DeepEqual(turn.Steps, wantSteps) {
		test.Errorf("the turn's steps are %+v, want %+v", turn.Steps, wantSteps)
	}
	if turn.ThinkingTokens != 128 {
		test.Errorf("the turn's thinking tokens are %d, want 128", turn.ThinkingTokens)
	}
	if session.Status().ContextTokens != 12207 {
		test.Errorf("the context holds %d tokens, want 12207", session.Status().ContextTokens)
	}
}

// TestAFailedToolMapsToAFailureStep answers a question whose tool failed:
// the call, the failure naming that call, then the final text (AC10).
func TestAFailedToolMapsToAFailureStep(test *testing.T) {
	var script []byte = readTestdata(test, "tool-failure.events")
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_failure", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Run false.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	var call agent.ToolCall = agent.ToolCall{
		Identifier: "call_failure_1", Name: "shell", Input: json.RawMessage(`{"command":"false"}`),
	}
	var wantSteps []agent.Step = []agent.Step{
		{Kind: agent.StepToolCall, Tool: call},
		{Kind: agent.StepToolFailure, Text: "exit status 1", Tool: call},
		{Kind: agent.StepText, Text: "the command failed", ThinkingTokens: 5},
	}
	if !reflect.DeepEqual(turn.Steps, wantSteps) {
		test.Errorf("the turn's steps are %+v, want %+v", turn.Steps, wantSteps)
	}
	if turn.Text != "the command failed" {
		test.Errorf("the turn's answer is %q, want the command failed", turn.Text)
	}
	if turn.ThinkingTokens != 5 {
		test.Errorf("the turn's thinking tokens are %d, want 5", turn.ThinkingTokens)
	}
}

// TestATurnReportsItsStepsAsTheyArrive asks with a progress report and
// checks the turn is reported while it is built, not only at its end.
func TestATurnReportsItsStepsAsTheyArrive(test *testing.T) {
	var script []byte = readTestdata(test, "tool-turn.events")
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_db337f1e3ffeJUh01iNsJxfQql", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var reports chan agent.Turn = make(chan agent.Turn, 16)
	var report agent.ProgressReport = func(turn agent.Turn) {
		reports <- turn
	}
	var err error
	_, err = session.Ask("", "Run echo hi with the bash tool.", report)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	var last agent.Turn
	var received int
draining:
	for {
		select {
		case last = <-reports:
			received++
		default:
			break draining
		}
	}
	if received == 0 {
		test.Fatal("the turn was never reported")
	}
	if len(last.Steps) == 0 {
		test.Errorf("the reported turn holds no step: %+v", last)
	}
}

// TestAnEventOfAnotherSessionIsIgnored puts another session's text before
// the recorded turn, and checks it is left out of the turn.
func TestAnEventOfAnotherSessionIsIgnored(test *testing.T) {
	var foreign []byte = []byte(`data: {"id":"evt_foreign","created":1,"type":"session.text.ended","data":{"sessionID":"ses_other","assistantMessageID":"msg_other","ordinal":0,"text":"WRONG"}}` + "\n\n")
	var script []byte = append(foreign, readTestdata(test, "text-turn.events")...)
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_db338e069ffe2vxwU2lwoXClxm", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Reply with the single word OK and nothing else.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	var wantSteps []agent.Step = []agent.Step{{Kind: agent.StepText, Text: "OK"}}
	if !reflect.DeepEqual(turn.Steps, wantSteps) {
		test.Errorf("the turn's steps are %+v, want %+v", turn.Steps, wantSteps)
	}
}

// TestInterruptStopsTheRunningTurn posts an interrupt and checks the server
// received it.
func TestInterruptStopsTheRunningTurn(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_interrupt")
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var err error = session.Interrupt(context.Background())
	if err != nil {
		test.Fatalf("interrupting: %v", err)
	}
	if !fake.wasInterrupted() {
		test.Error("the server was not asked to interrupt the session")
	}
}

// TestSwitchModelPostsTheNewModel switches the session's model, variant
// included, and checks the server received it and the status reports it.
func TestSwitchModelPostsTheNewModel(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_switch")
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var model string
	var err error
	model, err = session.SwitchModel(context.Background(), "anthropic/claude-sonnet-4-5#high")
	if err != nil {
		test.Fatalf("switching the model: %v", err)
	}
	if model != "anthropic/claude-sonnet-4-5#high" {
		test.Errorf("the switched model is %q, want anthropic/claude-sonnet-4-5#high", model)
	}
	var switched []fakeModelSwitch = fake.switchedModels()
	var want fakeModelSwitch = fakeModelSwitch{SessionIdentifier: session.Status().SessionIdentifier, Model: modelReference{
		ProviderIdentifier: "anthropic", Identifier: "claude-sonnet-4-5", Variant: "high",
	}}
	if len(switched) != 1 || switched[0] != want {
		test.Errorf("the server was asked for %+v, want %+v", switched, want)
	}
	if session.Status().Model != "anthropic/claude-sonnet-4-5#high" {
		test.Errorf("the status reports %q, want anthropic/claude-sonnet-4-5#high", session.Status().Model)
	}
}

// TestHasConversationReportsWhetherTheContextHoldsAnything checks an empty
// context is reported empty, and one with a message is reported holding one.
func TestHasConversationReportsWhetherTheContextHoldsAnything(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_context")
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var holds bool
	var err error
	holds, err = session.(agent.ConversationChecker).HasConversation(context.Background())
	if err != nil {
		test.Fatalf("asking whether the session holds a conversation: %v", err)
	}
	if holds {
		test.Error("the empty context is reported holding a conversation")
	}
	fake.setContext([]json.RawMessage{json.RawMessage(`{"role":"user"}`)})
	holds, err = session.(agent.ConversationChecker).HasConversation(context.Background())
	if err != nil {
		test.Fatalf("asking whether the session holds a conversation: %v", err)
	}
	if !holds {
		test.Error("a context with a message is reported holding no conversation")
	}
}

// TestUsageReportsNoPlanUsage checks the session reports that OpenCode's plan
// usage is not reported, so status leaves its usage lines out.
func TestUsageReportsNoPlanUsage(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_usage")
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var err error
	_, err = session.(agent.UsageReader).Usage(context.Background())
	if !errors.Is(err, ErrUsageNotSupported) {
		test.Errorf("asking for usage returned %v, want ErrUsageNotSupported", err)
	}
}

// TestInterruptEndsTheRunningTurnFailed asks a question the fake never
// answers, interrupts it, and checks the waiting Ask returns the turn failed
// when the server says it was interrupted.
func TestInterruptEndsTheRunningTurnFailed(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_interrupt_turn", []byte{})
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var answers chan answer = make(chan answer, 1)
	var ask func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("", "Wait until I stop you.", nil)
		answers <- answer{turn: turn, err: err}
	}
	go ask()
	waitForQuestion(test, fake)
	var err error = session.Interrupt(context.Background())
	if err != nil {
		test.Fatalf("interrupting: %v", err)
	}
	var got answer
	select {
	case got = <-answers:
		if got.err != nil {
			test.Fatalf("asking: %v", got.err)
		}
		if !got.turn.Failed {
			test.Errorf("the interrupted turn is not failed: %+v", got.turn)
		}
		if got.turn.Text != "the turn was interrupted" {
			test.Errorf("the interrupted turn says %q, want the interruption", got.turn.Text)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the turn did not end after the interrupt")
	}
}

// TestAFailedExecutionEndsTheTurnFailed answers a question with a stream
// whose step and execution failed, and checks the turn is failed with the
// execution's error.
func TestAFailedExecutionEndsTheTurnFailed(test *testing.T) {
	var script []byte = readTestdata(test, "failed-turn.events")
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_failed_turn", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Do something that fails.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	if !turn.Failed {
		test.Errorf("the turn is not failed: %+v", turn)
	}
	if turn.Text != "the provider failed" {
		test.Errorf("the turn says %q, want the provider's failure", turn.Text)
	}
	if len(turn.Steps) != 0 {
		test.Errorf("the failed turn has steps: %+v", turn.Steps)
	}
}

// TestAFailureOfACallTheTurnNeverSawIsKept checks a tool.failed naming
// no call of the turn still reaches whoever asked, as a failure step with the
// call's ID and no name.
func TestAFailureOfACallTheTurnNeverSawIsKept(test *testing.T) {
	var script []byte = readTestdata(test, "unmatched-failure.events")
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_unmatched", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Read the file.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	var wantSteps []agent.Step = []agent.Step{
		{Kind: agent.StepToolFailure, Text: "no such file", Tool: agent.ToolCall{Identifier: "call_never_called"}},
		{Kind: agent.StepText, Text: "the file was missing"},
	}
	if !reflect.DeepEqual(turn.Steps, wantSteps) {
		test.Errorf("the turn's steps are %+v, want %+v", turn.Steps, wantSteps)
	}
	if turn.Failed {
		test.Errorf("the turn is failed: %+v", turn)
	}
}

// TestAnEventThatCannotBeReadEndsTheTurnFailed checks a waiting Ask returns
// a failed turn, rather than hanging, when an event's envelope or its payload
// cannot be read.
func TestAnEventThatCannotBeReadEndsTheTurnFailed(test *testing.T) {
	var cases []struct {
		name              string
		sessionIdentifier string
		script            string
		wantText          string
	} = []struct {
		name              string
		sessionIdentifier string
		script            string
		wantText          string
	}{
		{"envelope", "ses_envelope", "unreadable-envelope.events", "opencode: could not read an event of the session"},
		{"payload", "ses_payload", "unreadable-payload.events", "opencode: could not read a session.tool.called event"},
	}
	var each struct {
		name              string
		sessionIdentifier string
		script            string
		wantText          string
	}
	for _, each = range cases {
		var script []byte = readTestdata(test, each.script)
		var fake *fakeOpenCode = newFakeOpenCode(test, each.sessionIdentifier, script)
		var session agent.Session = startFakeSession(test, fake)
		var turn agent.Turn
		var err error
		turn, err = session.Ask("", "Do something.", nil)
		session.Stop()
		if err != nil {
			test.Fatalf("%s: asking: %v", each.name, err)
		}
		if !turn.Failed {
			test.Errorf("%s: the turn is not failed: %+v", each.name, turn)
		}
		if turn.Text != each.wantText {
			test.Errorf("%s: the turn says %q, want %q", each.name, turn.Text, each.wantText)
		}
	}
}

// answer is what Ask returned, carried from the goroutine that asked.
type answer struct {
	turn agent.Turn
	err  error
}

// waitForQuestion waits until the fake server has received a prompt.
func waitForQuestion(test *testing.T, fake *fakeOpenCode) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for len(fake.askedQuestions()) == 0 {
		if time.Now().After(deadline) {
			test.Fatal("the session was never asked a question")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startFakeSession starts a session against fake in temporary folders.
func startFakeSession(test *testing.T, fake *fakeOpenCode) agent.Session {
	test.Helper()
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: test.TempDir(),
	})
	if err != nil {
		test.Fatalf("starting the session: %v", err)
	}
	return session
}

// readTestdata reads a recorded event stream.
func readTestdata(test *testing.T, name string) []byte {
	test.Helper()
	var content []byte
	var err error
	content, err = os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		test.Fatalf("reading testdata/%s: %v", name, err)
	}
	return content
}
