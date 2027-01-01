// Exercise exact relaunch and effort through the app-server pipes.

package codex

import (
	"errors"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

func resumeRequest(test *testing.T) agent.SessionRequest {
	var request agent.SessionRequest = botRequest(test.TempDir())
	var identifier string = recordedThread
	request.CodexResumeThreadIdentifier = &identifier
	request.Continue = true
	request.Model = "gpt-fake"
	request.Effort = "xhigh"
	return request
}

func checkOnlyResume(test *testing.T, fake *fakeAppServer, model string) {
	test.Helper()
	var resumes []map[string]any = fake.requests("thread/resume")
	if len(resumes) != 1 || resumes[0]["threadId"] != recordedThread || resumes[0]["model"] != model || len(fake.requests("thread/list")) != 0 || len(fake.requests("thread/start")) != 0 {
		test.Fatalf("expected exact resume alone for %s, got %v", model, resumes)
	}
}

func rejectedStart(test *testing.T, fake *fakeAppServer, request agent.SessionRequest) error {
	test.Helper()
	var starter CodexStarter = CodexStarter{launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(request)
	if session != nil || err == nil || len(fake.requests("turn/start")) != 0 || fake.command != nil && !fake.wasStopped() {
		test.Fatalf("failed candidate escaped or ran a turn: %v, %v", session, err)
	}
	return err
}

// TestExactResumeInputs rejects malformed identities before launch.
func TestExactResumeInputs(test *testing.T) {
	var scenario struct{ identifier, model, reason string }
	for _, scenario = range []struct{ identifier, model, reason string }{
		{"", "gpt-fake", "invalid thread identifier"}, {"bad", "gpt-fake", "invalid thread identifier"},
		{recordedThread, "", "invalid model"}, {recordedThread, "bad model", "invalid model"},
	} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var request agent.SessionRequest = resumeRequest(test)
		request.CodexResumeThreadIdentifier = &scenario.identifier
		request.Model = scenario.model
		var failure *CodexResumeError
		var err error = rejectedStart(test, fake, request)
		if !errors.As(err, &failure) || failure.Reason != scenario.reason || fake.command != nil {
			test.Fatalf("%v: %v", scenario, err)
		}
	}
}

// TestExactResumeFailures repeats each failure with the original request.
func TestExactResumeFailures(test *testing.T) {
	type scenario struct {
		reason, message string
		answer          map[string]any
	}
	var each scenario
	for _, each = range []scenario{
		{"thread not found", "no rollout found for thread " + recordedThread, nil},
		{"resume unavailable", "server busy", nil},
		{"missing thread identifier", "", map[string]any{"model": "gpt-fake"}},
		{"thread identifier mismatch", "", map[string]any{"thread": map[string]string{"id": recordedTurn}, "model": "gpt-fake"}},
		{"missing model", "", map[string]any{"thread": map[string]string{"id": recordedThread}}},
		{"model mismatch", "", map[string]any{"thread": map[string]string{"id": recordedThread}, "model": "wrong"}},
	} {
		var request agent.SessionRequest = resumeRequest(test)
		for range 2 {
			var fake *fakeAppServer = newFakeAppServer(test)
			fake.threads = []string{recordedTurn}
			fake.resumeFailure = each.message
			fake.resumeAnswer = each.answer
			var err error = rejectedStart(test, fake, request)
			var failure *CodexResumeError
			if !errors.As(err, &failure) || failure.Reason != each.reason || len(fake.requests("model/list")) != 0 {
				test.Fatalf("%s: %v", each.reason, err)
			}
			checkOnlyResume(test, fake, request.Model)
		}
	}
	var dropped *fakeAppServer = newFakeAppServer(test)
	dropped.dropResume = true
	var lost error = rejectedStart(test, dropped, resumeRequest(test))
	var unavailable *CodexResumeError
	if !errors.As(lost, &unavailable) || !errors.Is(lost, errConnectionClosed) {
		test.Fatalf("lost reply: %v", lost)
	}
	checkOnlyResume(test, dropped, "gpt-fake")
	var invalid *fakeAppServer = newFakeAppServer(test)
	invalid.failInitialize = true
	var failure *CodexResumeError
	if errors.As(rejectedStart(test, invalid, resumeRequest(test)), &failure) {
		test.Fatal("startup configuration failure classified as resume")
	}
}

// TestExactResumeTurns compares the returned choice with the resumed wire request.
func TestExactResumeTurns(test *testing.T) {
	var request agent.SessionRequest = resumeRequest(test)
	var models []map[string]any = []map[string]any{codexModel("gpt-fake", true, "medium", "medium", "xhigh"), codexModel("limited", false, "medium", "medium")}
	var first *fakeAppServer = newFakeAppServer(test)
	first.models = models
	var session *CodexSession = startOn(test, first, request)
	var err error
	_, err = session.SwitchModel(test.Context(), "limited")
	if err != nil {
		test.Fatal(err)
	}
	var expected agent.CodexEffortSelection
	var index int
	for index, expected = range []agent.CodexEffortSelection{
		{Model: "limited", Requested: "xhigh", Selected: "medium", Support: "unsupported"},
		{Model: "limited", Requested: "xhigh", Selected: "medium", Support: "unsupported"},
		{Model: "gpt-fake", Requested: "xhigh", Selected: "xhigh", Support: "supported"},
		{Model: "gpt-fake", Requested: "xhigh", Selected: "xhigh", Support: "unknown"},
	} {
		var status agent.Status = session.Status()
		request.Model = status.Model
		request.CodexResumeThreadIdentifier = &status.SessionIdentifier
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.threads = []string{recordedTurn, recordedThread}
		fake.resumeAnswer = map[string]any{"thread": map[string]string{"id": recordedThread}, "model": expected.Model}
		fake.models = models
		fake.failModels = expected.Support == "unknown"
		var warnings int
		request.OnWarning = func(string) { warnings++ }
		session = startOn(test, fake, request)
		checkOnlyResume(test, fake, expected.Model)
		if session.EffortSelection() != expected || fake.failModels && warnings != 1 {
			test.Fatalf("selection %+v warnings %d", session.EffortSelection(), warnings)
		}
		var turn agent.Turn
		turn, err = session.Ask("chat", "hello", nil)
		var turns []map[string]any = fake.requests("turn/start")
		if err != nil || turn.CodexEffort != expected || len(turns) != 1 || turns[0]["effort"] != expected.Selected || turns[0]["model"] != expected.Model || turns[0]["threadId"] != recordedThread {
			test.Fatalf("turn %+v payload %v error %v", turn.CodexEffort, turns, err)
		}
		if index == 1 { // Switch back after two relaunches on the limited model.
			_, err = session.SwitchModel(test.Context(), "gpt-fake")
			if err != nil {
				test.Fatal(err)
			}
		}
		request.Continue = false
	}
}

// TestExactResumeStrictEffort protects explicit choices at start and switch.
func TestExactResumeStrictEffort(test *testing.T) {
	var request agent.SessionRequest = resumeRequest(test)
	request.CodexRequireSupportedEffort = true
	var support string
	for _, support = range []string{"unsupported", "unknown"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.failModels = support == "unknown"
		fake.models = []map[string]any{codexModel(request.Model, true, "medium", "medium")}
		var failure *CodexEffortError
		var err error = rejectedStart(test, fake, request)
		if !errors.As(err, &failure) || failure.Support != support {
			test.Fatalf("%s: %v", support, err)
		}
		checkOnlyResume(test, fake, request.Model)
	}
	request.CodexRequireSupportedEffort = false
	var missing *fakeAppServer = newFakeAppServer(test)
	missing.models = []map[string]any{codexModel(request.Model, true, "", "medium")}
	var noDefault *CodexEffortError
	if !errors.As(rejectedStart(test, missing, request), &noDefault) || noDefault.Support != "unsupported" {
		test.Fatal("missing default allowed unsupported effort")
	}
	request.CodexRequireSupportedEffort = true
	var supported *fakeAppServer = newFakeAppServer(test)
	supported.models = []map[string]any{codexModel(request.Model, true, "medium", "medium", "xhigh"), codexModel("limited", false, "medium", "medium")}
	var session *CodexSession = startOn(test, supported, request)
	var before agent.CodexEffortSelection = session.EffortSelection()
	var model string
	for _, model = range []string{"limited", "unknown"} {
		var err error
		_, err = session.SwitchModel(test.Context(), model)
		if err == nil || session.EffortSelection() != before || session.Status().Model != request.Model {
			test.Fatalf("failed switch changed selection: %v", err)
		}
	}
}
