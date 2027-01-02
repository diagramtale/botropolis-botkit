// Exercise Codex context measurements and configuration on isolated sessions.

package codex

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

func reportWindow(session *CodexSession, thread, fields string) {
	session.notified("thread/tokenUsage/updated", []byte(`{"threadId":"`+thread+`","tokenUsage":{"last":{"inputTokens":220000},"total":{"reasoningOutputTokens":45}`+fields+`}}`))
}

func checkWindow(test *testing.T, session *CodexSession, expected int) {
	test.Helper()
	if session.Status().ContextWindow != expected {
		test.Fatalf("wanted window %d, got %+v", expected, session.Status())
	}
}

// TestReviewOtherThread protects both unknown and measured active usage.
func TestReviewOtherThread(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	var known bool
	for _, known = range []bool{false, true} {
		if known {
			session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","tokenUsage":{"last":{"inputTokens":10},"modelContextWindow":400000}}`))
			checkWindow(test, session, 400000)
		}
		var before agent.Status = session.Status()
		var fields string
		for _, fields = range []string{`,"modelContextWindow":258400`, "", `,"modelContextWindow":null`} {
			reportWindow(session, "foreign", fields)
			if session.Status() != before {
				test.Fatalf("foreign usage changed %+v to %+v", before, session.Status())
			}
		}
	}
	askWithNotices(test, session, fake, nil, []string{windowUsage("turn_1"), windowCompleted("turn_1")}, 45)
}

func checkMissingWindow(test *testing.T, fields string) {
	var session *CodexSession = startOn(test, newFakeAppServer(test), resumeRequest(test))
	var err error
	_, err = session.Ask("chat", "hello", nil)
	if err != nil {
		test.Fatal(err)
	}
	checkWindow(test, session, 258400)
	session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","turnId":"turn_1","tokenUsage":{"last":{"inputTokens":220000}` + fields + `}}`))
	checkWindow(test, session, 0)
	if session.Status().ContextTokens != 220000 {
		test.Fatal("lost active fill")
	}
	reportWindow(session, recordedThread, `,"modelContextWindow":258400`)
	checkWindow(test, session, 258400)
	reportWindow(session, recordedThread, fields)
	checkWindow(test, session, 0)
}

// TestReviewUsageMissing checks a report without capacity.
func TestReviewUsageMissing(test *testing.T) { checkMissingWindow(test, "") }

// TestReviewUsageNull checks an explicit null capacity.
func TestReviewUsageNull(test *testing.T) { checkMissingWindow(test, `,"modelContextWindow":null`) }

// TestWindowSwitchAndLoss rejects late measurements from the previous model.
func TestWindowSwitchAndLoss(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	var err error
	_, err = session.Ask("chat", "hello", nil)
	if err != nil {
		test.Fatal(err)
	}
	checkWindow(test, session, 258400)
	_, err = session.SwitchModel(test.Context(), "other")
	if err != nil {
		test.Fatal(err)
	}
	checkWindow(test, session, 0)
	reportWindow(session, recordedThread, `,"modelContextWindow":null`)
	checkWindow(test, session, 0)
	var late []byte = []byte(`{"threadId":"` + recordedThread + `","turnId":"turn_1","tokenUsage":{"modelContextWindow":258400}}`)
	session.usageUpdated(late)
	checkWindow(test, session, 0)
	fake.mutex.Lock()
	fake.current = "unasked"
	fake.mutex.Unlock()
	fake.playTurn()
	// A subsequent RPC fences the replay on the same output pipe.
	_, err = session.WindowConfig(test.Context())
	if err != nil || len(fake.requests("turn/start")) != 1 {
		test.Fatalf("unexpected start or read failure: %v", err)
	}
	checkWindow(test, session, 0)
	if session.Status().ContextTokens != 0 {
		test.Fatal("unsolicited old fill survived the switch")
	}
	reportWindow(session, recordedThread, `,"modelContextWindow":258400`)
	checkWindow(test, session, 0)
	fake.mutex.Lock()
	fake.turnLines = []string{
		`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + recordedThread + `","turnId":"turn_2","tokenUsage":{"modelContextWindow":400000}}}`,
		`{"method":"turn/completed","params":{"threadId":"` + recordedThread + `","turn":{"id":"turn_2","status":"completed"}}}`,
	}
	fake.mutex.Unlock()
	_, err = session.Ask("chat", "next", nil)
	if err != nil {
		test.Fatal(err)
	}
	session.usageUpdated(late)
	checkWindow(test, session, 400000)
	_ = fake.output.Close()
	<-session.link.done
	checkWindow(test, session, 0)
}

// TestWindowConfig simulates a launcher requesting different limits from
// those the app-server returns for the working folder.
func TestWindowConfig(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.configuration = map[string]any{"model_context_window": 600000, "model_auto_compact_token_limit": 120000}
	var launcher launchServer = func(command *exec.Cmd) (launchedServer, error) {
		command.Args = append(command.Args, "-c", "model_context_window=600000", "-c", "model_auto_compact_token_limit=540000")
		return fake.launch(command)
	}
	var request agent.SessionRequest = resumeRequest(test)
	var starter CodexStarter = CodexStarter{launch: launcher}
	var started agent.Session
	var err error
	started, err = starter.Start(request)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(started.Stop)
	var session *CodexSession = started.(*CodexSession)
	var limits WindowConfig
	limits, err = session.WindowConfig(test.Context())
	var reads []map[string]any = fake.requests("config/read")
	if err != nil || len(reads) != 1 || reads[0]["cwd"] != request.WorkingFolder || limits.ModelContextWindow == nil || *limits.ModelContextWindow != 600000 || limits.ModelAutoCompactTokenLimit == nil || *limits.ModelAutoCompactTokenLimit != 120000 {
		test.Fatalf("config/read %v returned %+v, %v", reads, limits, err)
	}
	checkWindow(test, session, 0)
	reportWindow(session, recordedThread, `,"modelContextWindow":400000`)
	_, err = session.WindowConfig(test.Context())
	if err != nil || len(fake.requests("config/read")) != 2 {
		test.Fatalf("second read: %v", err)
	}
	checkWindow(test, session, 400000)
	session.Stop()
	checkWindow(test, session, 0)
}

// TestWindowConfigUnknown distinguishes missing settings from a reported zero.
func TestWindowConfigUnknown(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.configuration = map[string]any{"model_context_window": nil, "model_auto_compact_token_limit": 0}
	var limits WindowConfig
	var err error
	limits, err = startOn(test, fake, resumeRequest(test)).WindowConfig(test.Context())
	if err != nil || limits.ModelContextWindow != nil || limits.ModelAutoCompactTokenLimit == nil || *limits.ModelAutoCompactTokenLimit != 0 {
		test.Fatalf("null window: %+v %v", limits, err)
	}
	fake = newFakeAppServer(test)
	fake.configuration = map[string]any{"model_context_window": 600000}
	limits, err = startOn(test, fake, resumeRequest(test)).WindowConfig(test.Context())
	if err != nil || limits.ModelContextWindow == nil || *limits.ModelContextWindow != 600000 || limits.ModelAutoCompactTokenLimit != nil {
		test.Fatalf("missing limit: %+v %v", limits, err)
	}
}

// TestWindowConfigFailure keeps failed reads separate from measured capacity.
func TestWindowConfigFailure(test *testing.T) {
	var method string
	for _, method = range []string{"", "config/read"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.failWriteMethod = method
		fake.denyRead = method == ""
		var session *CodexSession = startOn(test, fake, resumeRequest(test))
		reportWindow(session, recordedThread, `,"modelContextWindow":400000`)
		var limits WindowConfig
		var err error
		limits, err = session.WindowConfig(test.Context())
		if err == nil || limits != (WindowConfig{}) {
			test.Fatalf("failed read: %+v %v", limits, err)
		}
		checkWindow(test, session, 400000)
	}
}

// TestWindowNonpositive invalidates unusable measurements.
func TestWindowNonpositive(test *testing.T) {
	checkMissingWindow(test, `,"modelContextWindow":0`)
	checkMissingWindow(test, `,"modelContextWindow":-1`)
}

// TestWindowExitBeforeEOF observes process death while the pipe remains open.
func TestWindowExitBeforeEOF(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	reportWindow(session, recordedThread, `,"modelContextWindow":258400`)
	checkWindow(test, session, 258400)
	fake.stopOnce.Do(func() { close(fake.exited) })
	test.Cleanup(func() { _ = fake.output.Close() })
	checkWindow(test, session, 0)
}

// TestWindowUnansweredRead checks cancellation and EOF after the request arrives.
func TestWindowUnansweredRead(test *testing.T) {
	var expected error
	for _, expected = range []error{context.Canceled, errConnectionClosed} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.unansweredRead = make(chan struct{})
		var session *CodexSession = startOn(test, fake, resumeRequest(test))
		var callContext context.Context
		var cancel context.CancelFunc
		callContext, cancel = context.WithCancel(test.Context())
		var result chan error = make(chan error, 1)
		var read func() = func() {
			var limits WindowConfig
			var err error
			limits, err = session.WindowConfig(callContext)
			if limits != (WindowConfig{}) {
				err = errors.New("unexpected limits")
			}
			result <- err
		}
		go read()
		select {
		case <-fake.unansweredRead:
		case <-time.After(3 * time.Second):
			cancel()
			test.Fatal("no request")
		}
		if expected == errConnectionClosed {
			_ = fake.output.Close()
		} else {
			cancel()
		}
		var err error
		select {
		case err = <-result:
		case <-time.After(3 * time.Second):
			err = errors.New("read did not return")
		}
		cancel()
		if !errors.Is(err, expected) {
			test.Fatalf("wanted %v, got %v", expected, err)
		}
	}
}

// TestWindowSupersededTurn keeps the latest measurement across delayed reports.
func TestWindowSupersededTurn(test *testing.T) {
	var session *CodexSession = startOn(test, newFakeAppServer(test), resumeRequest(test))
	var err error
	for range 2 {
		_, err = session.Ask("chat", "hello", nil)
		if err != nil {
			test.Fatal(err)
		}
	}
	var before agent.Status = session.Status()
	session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","turnId":"turn_1","tokenUsage":{"modelContextWindow":null}}`))
	if session.Status() != before || before.ContextWindow != 258400 {
		test.Fatalf("superseded report changed %+v to %+v", before, session.Status())
	}
}

func windowStarted(identifier string) string {
	return `{"method":"turn/started","params":{"threadId":"` + recordedThread + `","turn":{"id":"` + identifier + `"}}}`
}

func windowUsage(identifier string) string {
	return `{"method":"thread/tokenUsage/updated","params":{"threadId":"` + recordedThread + `","turnId":"` + identifier + `","tokenUsage":{"last":{"inputTokens":220000},"total":{"reasoningOutputTokens":45},"modelContextWindow":400000}}}`
}

func windowCompleted(identifier string) string {
	return `{"method":"turn/completed","params":{"threadId":"` + recordedThread + `","turn":{"id":"` + identifier + `","status":"completed"}}}`
}

func switchedSession(test *testing.T, fake *fakeAppServer) *CodexSession {
	test.Helper()
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	var err error
	_, err = session.Ask("chat", "first", nil)
	if err != nil {
		test.Fatal(err)
	}
	_, err = session.SwitchModel(test.Context(), "other")
	if err != nil {
		test.Fatal(err)
	}
	return session
}

// TestWindowReplay rejects a full replay, including the stale turn's start.
func TestWindowReplay(test *testing.T) {
	var expected int
	for _, expected = range []int{0, 400000} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = switchedSession(test, fake)
		fake.mutex.Lock()
		fake.turnLines = []string{windowCompleted("turn_2")}
		if expected != 0 {
			fake.turnLines = []string{windowUsage("turn_2"), windowCompleted("turn_2")}
		}
		fake.mutex.Unlock()
		var err error
		_, err = session.Ask("chat", "next", nil)
		if err != nil {
			test.Fatal(err)
		}
		checkWindow(test, session, expected)
		var before agent.Status = session.Status()
		fake.mutex.Lock()
		fake.current = "turn_1"
		fake.turnLines = nil
		fake.mutex.Unlock()
		fake.playTurn()
		_, err = session.WindowConfig(test.Context())
		if err != nil || session.Status() != before {
			test.Errorf("replay changed %+v to %+v, %v", before, session.Status(), err)
		}
	}
}

// TestWindowEarlyUsage accepts only the report confirmed by turn/start.
func TestWindowEarlyUsage(test *testing.T) {
	var identifier string
	for _, identifier = range []string{"turn_2", "unrelated"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = switchedSession(test, fake)
		fake.mutex.Lock()
		fake.beforeTurnAnswer = []string{windowStarted(identifier), windowUsage(identifier)}
		fake.turnLines = []string{windowCompleted("turn_2")}
		fake.mutex.Unlock()
		var err error
		_, err = session.Ask("chat", "next", nil)
		if err != nil {
			test.Fatal(err)
		}
		if identifier == "turn_2" {
			checkWindow(test, session, 400000)
			if session.Status().ContextTokens != 220000 {
				test.Fatal("lost matching fill")
			}
		} else {
			checkWindow(test, session, 0)
		}
	}
}

// TestWindowSwitchBeforeReply preserves reasoning without exposing the old fill.
func TestWindowSwitchBeforeReply(test *testing.T) {
	checkUnboundSwitch(test, true)
	checkUnboundSwitch(test, false)
}

func checkUnboundSwitch(test *testing.T, early bool) {
	test.Helper()
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.beforeTurnAnswer = []string{windowStarted("turn_1")}
	fake.turnLines = []string{windowUsage("turn_1"), windowCompleted("turn_1")}
	if early {
		fake.beforeTurnAnswer = append(fake.beforeTurnAnswer, windowUsage("turn_1"))
		fake.turnLines = []string{windowCompleted("turn_1")}
	}
	var request agent.SessionRequest = resumeRequest(test)
	request.Effort = ""
	var session *CodexSession
	var ready chan struct{} = make(chan struct{})
	request.OnTurnByItself = func(running bool) {
		if running {
			<-ready
			var err error
			_, err = session.SwitchModel(test.Context(), "other")
			if err != nil {
				test.Error(err)
			}
		}
	}
	session = startOn(test, fake, request)
	close(ready)
	var turn agent.Turn
	var err error
	turn, err = session.Ask("chat", "hello", nil)
	var status agent.Status = session.Status()
	if err != nil || status.Model != "other" || status.ContextTokens != 0 || status.ContextWindow != 0 || turn.ThinkingTokens != 45 {
		test.Fatalf("got %+v, thinking %d, %v", status, turn.ThinkingTokens, err)
	}
}

// TestWindowPendingInvalidation keeps a later active report authoritative at binding.
func TestWindowPendingInvalidation(test *testing.T) {
	var field string
	for _, field = range []string{"", `,"modelContextWindow":null`, `,"modelContextWindow":0`} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = switchedSession(test, fake)
		fake.mutex.Lock()
		fake.beforeTurnAnswer = []string{windowStarted("turn_2"), windowUsage("turn_2"),
			`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + recordedThread + `","tokenUsage":{"last":{"inputTokens":220001},"total":{"reasoningOutputTokens":57}` + field + `}}}`}
		fake.turnLines = []string{windowCompleted("turn_2")}
		fake.mutex.Unlock()
		var turn agent.Turn
		var err error
		turn, err = session.Ask("chat", "next", nil)
		var status agent.Status = session.Status()
		if err != nil || status.ContextWindow != 0 || status.ContextTokens != 220001 || turn.ThinkingTokens != 57 {
			test.Errorf("field %q got %+v, thinking %d, %v", field, status, turn.ThinkingTokens, err)
		}
	}
}

// TestWindowUsageBeforeStart confirms usage that precedes even turn/started.
func TestWindowUsageBeforeStart(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = switchedSession(test, fake)
	fake.mutex.Lock()
	fake.beforeTurnAnswer = []string{windowUsage("turn_2"),
		`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + recordedThread + `","turnId":"unrelated","tokenUsage":{"modelContextWindow":258400}}}`,
		`{"method":"thread/tokenUsage/updated","params":{"threadId":"foreign","tokenUsage":{}}}`}
	fake.turnLines = []string{windowStarted("turn_2"), windowCompleted("turn_2")}
	fake.mutex.Unlock()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("chat", "next", nil)
	var status agent.Status = session.Status()
	if err != nil || status.ContextWindow != 400000 || status.ContextTokens != 220000 || turn.ThinkingTokens != 45 {
		test.Fatalf("got %+v, thinking %d, %v", status, turn.ThinkingTokens, err)
	}
}

// TestWindowReasoningTakeover switches on either side of the turn/start reply.
func TestWindowReasoningTakeover(test *testing.T) {
	var before bool
	for _, before = range []bool{true, false} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.beforeTurnAnswer = []string{windowStarted("turn_1"), windowUsage("turn_1")}
		fake.turnLines = []string{windowCompleted("turn_1")}
		if before {
			fake.beforeTurnAnswer = append(fake.beforeTurnAnswer, windowCompleted("background"))
		} else {
			fake.turnLines = append([]string{windowCompleted("background")}, fake.turnLines...)
		}
		var request agent.SessionRequest = resumeRequest(test)
		request.Effort = ""
		var session *CodexSession
		var ready chan struct{} = make(chan struct{})
		request.OnUnaskedTurn = func(origin string, turn agent.Turn) {
			<-ready
			var err error
			_, err = session.SwitchModel(test.Context(), "other")
			if err != nil {
				test.Error(err)
			}
		}
		session = startOn(test, fake, request)
		close(ready)
		var turn agent.Turn
		var err error
		turn, err = session.Ask("chat", "first", nil)
		var status agent.Status = session.Status()
		if err != nil || status.Model != "other" || status.ContextTokens != 0 || status.ContextWindow != 0 || turn.ThinkingTokens != 45 {
			test.Errorf("before %v got %+v, thinking %d, %v", before, status, turn.ThinkingTokens, err)
		}
	}
}

// TestWindowSwitchFill checks absolute token counts independently of capacity.
func TestWindowSwitchFill(test *testing.T) {
	var capacity string
	for _, capacity = range []string{"", `,"modelContextWindow":null`, `,"modelContextWindow":600000`} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = startOn(test, fake, resumeRequest(test))
		session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","tokenUsage":{"last":{"inputTokens":420000},"modelContextWindow":600000}}`))
		var err error
		_, err = session.SwitchModel(test.Context(), "gpt-fake")
		if err != nil || session.Status().ContextTokens != 420000 || session.Status().ContextWindow != 600000 {
			test.Fatalf("same model %+v %v", session.Status(), err)
		}
		_, err = session.SwitchModel(test.Context(), "other")
		if err != nil || session.Status().ContextTokens != 0 || session.Status().ContextWindow != 0 {
			test.Fatalf("real switch %+v %v", session.Status(), err)
		}
		fake.mutex.Lock()
		fake.turnLines = []string{windowCompleted("turn_1")}
		fake.mutex.Unlock()
		_, err = session.Ask("chat", "no usage", nil)
		if err != nil || session.Status().ContextTokens != 0 {
			test.Fatalf("no measurement %+v %v", session.Status(), err)
		}
		session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","turnId":"turn_1","tokenUsage":{"last":{"inputTokens":410000,"outputTokens":1000}` + capacity + `}}`))
		var expected int
		if capacity == `,"modelContextWindow":600000` {
			expected = 600000
		}
		if session.Status().ContextTokens != 411000 || session.Status().ContextWindow != expected {
			test.Fatalf("fresh usage %+v", session.Status())
		}
	}
}

func checkMeasuredFill(test *testing.T, session *CodexSession, count int, known bool) {
	test.Helper()
	var status agent.Status
	var measured bool
	status, measured = session.StatusWithContextTokens()
	if measured != known || status.ContextTokens != count || status.ContextWindow != 0 || status != session.Status() {
		test.Fatalf("wanted %d known=%v, got %+v known=%v", count, known, status, measured)
	}
}

// TestWindowMeasuredZero separates missing usage from absolute counts without capacity.
func TestWindowMeasuredZero(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	checkMeasuredFill(test, session, 0, false)
	var high []byte = []byte(`{"threadId":"` + recordedThread + `","tokenUsage":{"last":{"inputTokens":420000}}}`)
	session.usageUpdated(high)
	checkMeasuredFill(test, session, 420000, true)
	var err error
	_, err = session.SwitchModel(test.Context(), "other")
	if err != nil {
		test.Fatal(err)
	}
	checkMeasuredFill(test, session, 0, false)
	fake.mutex.Lock()
	fake.turnLines = []string{windowCompleted("turn_1")}
	fake.mutex.Unlock()
	_, err = session.Ask("chat", "no report", nil)
	if err != nil {
		test.Fatal(err)
	}
	checkMeasuredFill(test, session, 0, false)
	var last string
	for _, last = range []string{`null`, `{}`, `{"inputTokens":null}`, `{"outputTokens":-1}`} {
		session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","tokenUsage":{"last":` + last + `}}`))
		checkMeasuredFill(test, session, 0, false)
	}
	session.usageUpdated([]byte(`{"threadId":"` + recordedThread + `","turnId":"turn_1","tokenUsage":{"last":{"inputTokens":0,"outputTokens":0},"modelContextWindow":null}}`))
	checkMeasuredFill(test, session, 0, true)
	_, err = session.SwitchModel(test.Context(), "other")
	if err != nil {
		test.Fatal(err)
	}
	reportWindow(session, "foreign", "")
	checkMeasuredFill(test, session, 0, true)
	session.usageUpdated(high)
	checkMeasuredFill(test, session, 420000, true)
	_ = fake.output.Close()
	<-session.link.done
	checkMeasuredFill(test, session, 0, false)
}

// TestWindowDelayedReply keeps a newer background measurement across binding.
func TestWindowDelayedReply(test *testing.T) {
	checkWindowOrders(test, "started")
}

// TestWindowReasoningIdentity excludes a late prior or background turn from Ask.
func TestWindowReasoningIdentity(test *testing.T) {
	var scenario string
	for _, scenario = range []string{"prior", "background", "switch"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var request agent.SessionRequest = resumeRequest(test)
		request.Effort = ""
		var session *CodexSession
		var ready chan struct{} = make(chan struct{})
		if scenario != "prior" {
			request.OnUnaskedTurn = func(origin string, turn agent.Turn) {
				<-ready
				if turn.ThinkingTokens != 45 {
					test.Errorf("background thinking %d", turn.ThinkingTokens)
				}
				if scenario != "switch" {
					return
				}
				var err error
				_, err = session.SwitchModel(test.Context(), "other")
				if err != nil {
					test.Error(err)
				}
			}
		}
		session = startOn(test, fake, request)
		close(ready)
		var err error
		var identifier string = "turn_1"
		var lines []string = []string{windowStarted("background"), windowUsage("background"), windowCompleted("background")}
		if scenario == "prior" {
			_, err = session.Ask("chat", "prior", nil)
			if err != nil {
				test.Fatal(err)
			}
			identifier = "turn_2"
			lines = []string{windowUsage("turn_1")}
		}
		fake.mutex.Lock()
		fake.beforeTurnAnswer = append(lines, windowStarted(identifier))
		fake.turnLines = []string{windowCompleted(identifier)}
		fake.mutex.Unlock()
		var turn agent.Turn
		turn, err = session.Ask("chat", "next", nil)
		if err != nil || turn.ThinkingTokens != 0 {
			test.Errorf("%s thinking %d, %v", scenario, turn.ThinkingTokens, err)
		}
	}
}

// TestWindowLateUsage rejects a superseded turn even without a pending report.
func TestWindowLateUsage(test *testing.T) {
	var counts string
	for _, counts = range []string{`{}`, `{"inputTokens":0}`} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.beforeTurnAnswer = []string{windowStarted("turn_1"), windowStarted("background"),
			`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + recordedThread + `","turnId":"background","tokenUsage":{"last":` + counts + `,"modelContextWindow":null}}}`, windowCompleted("background")}
		fake.turnLines = []string{windowUsage("turn_1"), windowCompleted("turn_1")}
		var session *CodexSession = startOn(test, fake, resumeRequest(test))
		var err error
		var turn agent.Turn
		turn, err = session.Ask("chat", "late", nil)
		if err != nil || turn.ThinkingTokens != 45 {
			test.Fatalf("late thinking %d, %v", turn.ThinkingTokens, err)
		}
		checkMeasuredFill(test, session, 0, counts != "{}")
	}
}

// TestWindowUnnamedSwitchFill publishes an unnamed count only if still current.
func TestWindowUnnamedSwitchFill(test *testing.T) {
	var newer bool
	for _, newer = range []bool{false, true} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = switchedSession(test, fake)
		fake.mutex.Lock()
		fake.beforeTurnAnswer = []string{windowStarted("turn_2"),
			`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + recordedThread + `","tokenUsage":{"last":{"inputTokens":420000},"modelContextWindow":null}}}`}
		if newer {
			fake.beforeTurnAnswer = append(fake.beforeTurnAnswer, windowStarted("background"),
				`{"method":"thread/tokenUsage/updated","params":{"threadId":"`+recordedThread+`","turnId":"background","tokenUsage":{"last":{"inputTokens":220000},"modelContextWindow":null}}}`, windowCompleted("background"))
		}
		fake.turnLines = []string{windowCompleted("turn_2")}
		fake.mutex.Unlock()
		var err error
		_, err = session.Ask("chat", "delayed", nil)
		if err != nil {
			test.Fatal(err)
		}
		if newer {
			checkMeasuredFill(test, session, 0, false)
		} else {
			checkMeasuredFill(test, session, 420000, true)
		}
	}
}

func countedUsage(identifier, counts, capacity string, total int) string {
	return fmt.Sprintf(`{"method":"thread/tokenUsage/updated","params":{"threadId":"%s","turnId":"%s","tokenUsage":{"last":%s,"total":{"reasoningOutputTokens":%d}%s}}}`, recordedThread, identifier, counts, total, capacity)
}

func askWithNotices(test *testing.T, session *CodexSession, fake *fakeAppServer, before, after []string, thinking int) agent.Turn {
	test.Helper()
	return askWithProgress(test, session, fake, before, after, thinking, nil)
}

func askWithProgress(test *testing.T, session *CodexSession, fake *fakeAppServer, before, after []string, thinking int, progress agent.ProgressReport) agent.Turn {
	test.Helper()
	fake.mutex.Lock()
	fake.beforeTurnAnswer = before
	fake.turnLines = after
	fake.mutex.Unlock()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("chat", "ordered", progress)
	if err != nil || turn.ThinkingTokens != thinking {
		test.Errorf("thinking %d, want %d, %v", turn.ThinkingTokens, thinking, err)
	}
	return turn
}

// TestWindowObservationOrder keeps usage before its start behind newer turns.
func TestWindowObservationOrder(test *testing.T) {
	var order string
	for _, order = range []string{"binding", "replay", "both early", "reverse starts", "between", "split"} {
		checkWindowOrders(test, order)
	}
	for _, order = range []string{"anonymous", "anonymous replay"} {
		checkWindowOrder(test, order, false, `,"modelContextWindow":null`, `{"inputTokens":220000}`)
	}
}

func checkWindowOrders(test *testing.T, order string) {
	test.Helper()
	var switched bool
	for _, switched = range []bool{false, true} {
		var field string
		for _, field = range []string{"", `,"modelContextWindow":null`, `,"modelContextWindow":0`, `,"modelContextWindow":-1`, `,"modelContextWindow":400000`} {
			var counts string
			for _, counts = range []string{`{}`, `{"inputTokens":0}`, `{"inputTokens":220000}`} {
				checkWindowOrder(test, order, switched, field, counts)
			}
		}
	}
}

func startWindowOrder(test *testing.T, order string, switched bool, thinking int, expectedKnown bool) (*fakeAppServer, *CodexSession, <-chan agent.Status, string) {
	test.Helper()
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession
	var request agent.SessionRequest = resumeRequest(test)
	var ready chan struct{} = make(chan struct{})
	var snapshot chan agent.Status = make(chan agent.Status, 1)
	request.OnUnaskedTurn = func(origin string, turn agent.Turn) {
		<-ready
		checkWindowSteps(test, turn, thinking)
		var current agent.Status
		var measured bool
		current, measured = session.StatusWithContextTokens()
		if measured != expectedKnown {
			test.Errorf("%s before reply known %v, want %v", order, measured, expectedKnown)
		}
		snapshot <- current
	}
	session = startOn(test, fake, request)
	close(ready)
	var identifier string = "turn_1"
	if switched {
		askWithNotices(test, session, fake, nil, nil, 0)
		identifier = "turn_2"
		var err error
		_, err = session.SwitchModel(test.Context(), "other")
		if err != nil {
			test.Fatal(err)
		}
	}
	return fake, session, snapshot, identifier
}

func checkWindowOrder(test *testing.T, order string, switched bool, field, counts string) {
	test.Helper()
	var fake *fakeAppServer
	var session *CodexSession
	var snapshot <-chan agent.Status
	var identifier string
	var asked int = 45
	switch order {
	case "binding", "replay", "anonymous", "anonymous replay":
		// The earlier sample is unconfirmed when the callback runs.
		asked = 0
	}
	fake, session, snapshot, identifier = startWindowOrder(test, order, switched, 57-asked, !switched && counts != "{}")
	var first string = countedUsage(identifier, `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 45)
	var second string = countedUsage("background", counts, field, 57)
	var before []string = []string{first, windowStarted("background"), second}
	var after []string
	switch order {
	case "started":
		before = append([]string{windowStarted(identifier)}, before...)
	case "both early":
		before = []string{first, second, windowStarted(identifier), windowStarted("background")}
	case "reverse starts":
		before = []string{first, second, windowStarted("background"), windowStarted(identifier)}
	case "between":
		before = []string{first, windowStarted("background"), windowStarted(identifier), second}
	case "anonymous", "anonymous replay":
		before = append(before, countedUsage("", counts, field, 57))
		if order == "anonymous replay" {
			after = []string{windowStarted(identifier), first}
		}
	case "replay":
		after = []string{windowStarted(identifier)}
	}
	if order == "split" {
		before = []string{first, second, windowStarted(identifier)}
		after = []string{windowStarted("background"), windowMessage("background"), windowCompleted("background")}
	} else {
		before = append(before, windowMessage("background"), windowCompleted("background"))
	}
	after = append(after, windowCompleted(identifier))
	askWithNotices(test, session, fake, before, after, asked)
	var status agent.Status
	var known bool
	status, known = session.StatusWithContextTokens()
	var expected agent.Status = agent.Status{Model: status.Model, SessionIdentifier: status.SessionIdentifier}
	if !switched && field == `,"modelContextWindow":400000` {
		expected.ContextWindow = 400000
	}
	if !switched && counts == `{"inputTokens":220000}` {
		expected.ContextTokens = 220000
	}
	var prior agent.Status
	select {
	case prior = <-snapshot:
		if prior != status {
			test.Fatalf("binding changed %+v to %+v", prior, status)
		}
	default:
		test.Fatal("missing background callback")
	}
	if status != expected || known != (!switched && counts != "{}") {
		test.Fatalf("%s switched %v counts %s field %s got %+v known %v", order, switched, counts, field, status, known)
	}
	var next string = "turn_2"
	if switched {
		next = "turn_3"
	}
	askWithNotices(test, session, fake, nil, []string{countedUsage(next, "{}", "", 63), windowCompleted(next)}, 6)
}

// TestWindowLateReasoning credits a running turn without restoring stale usage.
func TestWindowLateReasoning(test *testing.T) {
	var split int
	for _, split = range []int{0, 1, 2, 5, 6} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = startOn(test, fake, resumeRequest(test))
		var lines []string = []string{windowStarted("turn_1"), countedUsage("turn_1", "{}", "", 20), windowStarted("background"), countedUsage("background", `{"inputTokens":220000}`, "", 57), windowCompleted("background"), windowUsage("turn_1"), windowCompleted("turn_1")}
		askWithNotices(test, session, fake, lines[:split], lines[split:], 45)
		checkMeasuredFill(test, session, 220000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 6)
	}
}

// TestWindowReasoningBaseline checks totals across background completion and binding.
func TestWindowReasoningBaseline(test *testing.T) {
	var switched bool
	for _, switched = range []bool{false, true} {
		var order string
		for _, order = range []string{"asked first", "background first", "reply only"} {
			var fake *fakeAppServer = newFakeAppServer(test)
			var request agent.SessionRequest = resumeRequest(test)
			var background chan int = make(chan int, 1)
			request.OnUnaskedTurn = func(origin string, turn agent.Turn) { background <- turn.ThinkingTokens }
			var session *CodexSession = startOn(test, fake, request)
			if switched {
				var err error
				_, err = session.SwitchModel(test.Context(), "other")
				if err != nil {
					test.Fatal(err)
				}
			}
			var before []string = []string{windowStarted("background"), windowUsage("background"), windowCompleted("background")}
			var after []string = []string{countedUsage("turn_1", "{}", "", 57), windowCompleted("turn_1")}
			var thinking int = 12
			if order == "asked first" {
				before = []string{windowStarted("turn_1"), windowUsage("turn_1"), windowStarted("background"), countedUsage("background", "{}", "", 57), windowCompleted("background")}
				after = []string{windowCompleted("turn_1")}
				thinking = 45
			} else if order == "background first" {
				before = append(before, windowStarted("turn_1"))
			}
			askWithNotices(test, session, fake, before, after, thinking)
			var count int
			select {
			case count = <-background:
				if count != 57-thinking {
					test.Errorf("%s switched %v background %d", order, switched, count)
				}
			default:
				test.Error("missing background callback")
			}
			askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 6)
		}
	}
}

// TestWindowPriorTotal sets the baseline at binding after a prior report.
func TestWindowPriorTotal(test *testing.T) {
	checkPriorTotal(test, true)
}

// TestWindowFreshSecond confirms the second early turn after a model change.
func TestWindowFreshSecond(test *testing.T) {
	var order string
	for _, order = range []string{"both", "reverse", "reply only", "after", "repeat", "split", "split null"} {
		var fake *fakeAppServer
		var session *CodexSession
		var snapshot <-chan agent.Status
		fake, session, snapshot, _ = startWindowOrder(test, order, true, 45, order == "split" || order == "split null")
		var fresh string = countedUsage("turn_2", `{"inputTokens":220000}`, `,"modelContextWindow":400000`, 57)
		var stale string = countedUsage("background", `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 45)
		var capacity int = 400000
		if order == "split null" {
			fresh = countedUsage("turn_2", `{"inputTokens":220000}`, `,"modelContextWindow":null`, 57)
			capacity = 0
		}
		var before []string = []string{stale, fresh, windowStarted("background")}
		var after []string
		switch order {
		case "both", "reverse":
			before = append(before, windowStarted("turn_2"))
			if order == "reverse" {
				before[2], before[3] = before[3], before[2]
			}
		case "after":
			after = []string{windowStarted("turn_2")}
		case "repeat":
			after = []string{windowStarted("turn_2"), fresh}
		}
		var fill int
		var window int
		if order == "split" || order == "split null" {
			before = []string{stale, fresh, windowStarted("turn_2")}
			after = []string{windowStarted("background"), stale, windowMessage("background"), windowCompleted("background")}
			fill = 220000
			window = capacity
		} else {
			before = append(before, windowMessage("background"), windowCompleted("background"))
		}
		after = append(after, windowCompleted("turn_2"))
		askWithNotices(test, session, fake, before, after, 12)
		var prior agent.Status
		select {
		case prior = <-snapshot:
			if prior.ContextTokens != fill || prior.ContextWindow != window {
				test.Errorf("%s before binding %+v", order, prior)
			}
		default:
			test.Fatal("missing background callback")
		}
		var status agent.Status
		var known bool
		status, known = session.StatusWithContextTokens()
		if !known || status.ContextTokens != 220000 || status.ContextWindow != capacity {
			test.Errorf("%s got %+v known %v", order, status, known)
		}
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_3", "{}", "", 63), windowCompleted("turn_3")}, 6)
	}
}

// TestWindowUnnamedPending keeps the named reasoning and later unnamed fill.
func TestWindowUnnamedPending(test *testing.T) {
	var total int
	for _, total = range []int{0, 57} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = switchedSession(test, fake)
		askWithNotices(test, session, fake, []string{windowUsage("turn_2"), countedUsage("", `{"inputTokens":420000}`, `,"modelContextWindow":null`, total)}, []string{windowCompleted("turn_2")}, max(45, total))
		checkMeasuredFill(test, session, 420000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_3", "{}", "", 57), windowCompleted("turn_3")}, 57-max(45, total))
	}
}

// TestWindowLateBaseline adjusts a started or bound turn for a late prior total.
func TestWindowLateBaseline(test *testing.T) {
	checkPriorTotal(test, false)
}

func checkPriorTotal(test *testing.T, priorFirst bool) {
	test.Helper()
	var switched bool
	for _, switched = range []bool{false, true} {
		var split int
		for _, split = range []int{1, 2, 3} {
			var fake *fakeAppServer = newFakeAppServer(test)
			var session *CodexSession = startOn(test, fake, resumeRequest(test))
			askWithNotices(test, session, fake, nil, []string{windowCompleted("turn_1")}, 0)
			if switched {
				var err error
				_, err = session.SwitchModel(test.Context(), "other")
				if err != nil {
					test.Fatal(err)
				}
			}
			var lines []string = []string{windowStarted("turn_2"), countedUsage("turn_2", "{}", "", 57), windowUsage("turn_1"), windowCompleted("turn_2")}
			if priorFirst {
				lines[0], lines[1], lines[2] = lines[2], lines[0], lines[1]
			}
			askWithNotices(test, session, fake, lines[:split], lines[split:], 12)
			checkMeasuredFill(test, session, 0, false)
			askWithNotices(test, session, fake, nil, []string{countedUsage("turn_3", "{}", "", 63), windowCompleted("turn_3")}, 6)
		}
	}
}

// TestWindowUnnamedOrder preserves positive capacity unless switching models.
func TestWindowUnnamedOrder(test *testing.T) {
	var switched bool
	for _, switched = range []bool{false, true} {
		var total int
		for _, total = range []int{45, 57} {
			var fake *fakeAppServer = newFakeAppServer(test)
			var session *CodexSession = startOn(test, fake, resumeRequest(test))
			var capacity int = 400000
			if switched {
				var err error
				_, err = session.SwitchModel(test.Context(), "other")
				if err != nil {
					test.Fatal(err)
				}
				capacity = 0
			}
			var before []string = []string{countedUsage("turn_1", `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 45), countedUsage("", `{"inputTokens":220000}`, `,"modelContextWindow":400000`, total), windowStarted("turn_1")}
			askWithNotices(test, session, fake, before, []string{windowCompleted("turn_1")}, total)
			checkWindow(test, session, capacity)
			askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 63-total)
		}
	}
}

// TestWindowCallbackBaseline excludes unconfirmed IDs from step and turn deltas.
func TestWindowCallbackBaseline(test *testing.T) {
	var scenario string
	for _, scenario = range []string{"equal", "unconfirmed", "confirmed", "anonymous before", "anonymous between", "anonymous after"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession
		var callback <-chan agent.Turn
		session, callback = windowCallbacks(test, fake)
		var first string = windowUsage("turn_1")
		var unrelated string = countedUsage("unknown", "{}", "", 50)
		var second string = countedUsage("background", `{"inputTokens":220000}`, "", 57)
		var unnamed string = countedUsage("", `{"inputTokens":220000}`, "", 57)
		var before []string = []string{first, second, windowStarted("turn_1"), windowStarted("background")}
		var asked int = 45
		var background int = 12
		var total int = 57
		switch scenario {
		case "equal":
			before = []string{first, windowStarted("turn_1"), windowStarted("background"), countedUsage("background", `{"inputTokens":220000}`, "", 45)}
			background = 0
			total = 45
		case "unconfirmed":
			before = []string{unrelated, windowStarted("background"), second}
			asked = 0
			background = 57
		case "confirmed":
			before = []string{first, windowStarted("turn_1"), unrelated, windowStarted("background"), second}
		case "anonymous before":
			before = []string{first, second, unnamed, windowStarted("turn_1"), windowStarted("background")}
		case "anonymous between":
			before = []string{first, second, windowStarted("turn_1"), unnamed, windowStarted("background")}
		case "anonymous after":
			before = append(before, unnamed)
		}
		before = append(before, windowMessage("background"), windowCompleted("background"))
		askWithNotices(test, session, fake, before, []string{windowCompleted("turn_1")}, asked)
		var turn agent.Turn
		select {
		case turn = <-callback:
			if turn.ThinkingTokens != background || len(turn.Steps) != 1 || turn.Steps[0].ThinkingTokens != background {
				test.Errorf("%s got %+v want %d", scenario, turn, background)
			}
		default:
			test.Fatalf("%s missing callback", scenario)
		}
		checkMeasuredFill(test, session, 220000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 63-total)
	}
}

// TestWindowCallbackFailure delivers the background turn if binding fails.
func TestWindowCallbackFailure(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.turnAnswer = map[string]any{}
	fake.beforeTurnAnswer = []string{windowUsage("unknown"), windowStarted("background"), countedUsage("background", "{}", "", 57), windowCompleted("background")}
	var request agent.SessionRequest = resumeRequest(test)
	var callback chan int = make(chan int, 1)
	request.OnUnaskedTurn = func(origin string, turn agent.Turn) { callback <- turn.ThinkingTokens }
	var session *CodexSession = startOn(test, fake, request)
	var err error
	_, err = session.Ask("chat", "missing ID", nil)
	if err == nil {
		test.Fatal("expected binding failure")
	}
	var thinking int
	select {
	case thinking = <-callback:
		if thinking != 57 {
			test.Errorf("background got %d", thinking)
		}
	default:
		test.Fatal("missing callback after binding failure")
	}
}

// TestWindowImmediateCallback uses identical input until the start reply.
func TestWindowImmediateCallback(test *testing.T) {
	var identifier string
	for _, identifier = range []string{"turn_1", "turn_2"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		if identifier == "turn_2" {
			fake.turns = 1
		}
		fake.beforeTurnAnswer = []string{windowUsage("turn_1"), windowStarted("background"), countedUsage("background", `{"inputTokens":220000}`, "", 57),
			windowMessage("background"), windowCompleted("background")}
		fake.turnLines = []string{windowCompleted(identifier)}
		var request agent.SessionRequest = resumeRequest(test)
		fake.beforeTurnAnswer = append(fake.beforeTurnAnswer, windowStarted("marker"), windowMessage("marker"), windowCompleted("marker"))
		var calls, starts int
		request.OnTurnByItself = func(running bool) {
			if running {
				starts++
				if starts == 2 && calls != 1 {
					test.Error("background callback missing before marker start")
				}
			}
		}
		request.OnUnaskedTurn = func(origin string, turn agent.Turn) {
			calls++
			if calls == 1 {
				checkWindowSteps(test, turn, 57)
				if turn.Text != "background" {
					test.Error("marker overtook background")
				}
			} else if turn.Text != "marker" {
				test.Errorf("unexpected callback %+v", turn)
			}
		}
		var session *CodexSession = startOn(test, fake, request)
		var turn agent.Turn
		var err error
		turn, err = session.Ask("chat", "first", nil)
		if err != nil || starts != 2 || calls != 2 || turn.ThinkingTokens != 0 {
			test.Fatalf("%s calls %d thinking %d, %v", identifier, calls, turn.ThinkingTokens, err)
		}
		checkMeasuredFill(test, session, 220000, true)
		var next string = fmt.Sprintf("turn_%d", fake.turns+1)
		askWithNotices(test, session, fake, nil, []string{countedUsage(next, "{}", "", 63), windowCompleted(next)}, 6)
	}
}

// TestWindowLifetime confirms a background report after Ask has returned.
func TestWindowLifetime(test *testing.T) {
	var order string
	for _, order = range []string{"before", "bound", "after", "older"} {
		var field string
		for _, field = range []string{"", `,"modelContextWindow":null`, `,"modelContextWindow":0`, `,"modelContextWindow":-1`, `,"modelContextWindow":400000`} {
			checkWindowLifetime(test, order, field, `{"inputTokens":220000}`)
		}
		checkWindowLifetime(test, order, "", "{}")
		checkWindowLifetime(test, order, "", `{"inputTokens":0}`)
	}
}
func checkWindowLifetime(test *testing.T, order, field, counts string) {
	test.Helper()
	var fake *fakeAppServer
	var session *CodexSession
	var snapshot <-chan agent.Status
	var identifier string
	var older bool = order == "older"
	var background int = 12
	if older {
		background = 0
	}
	fake, session, snapshot, identifier = startWindowOrder(test, order, older, background, counts != "{}")
	var first string = countedUsage(identifier, `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 45)
	var second string = countedUsage("background", counts, field, 57)
	var before []string = []string{first}
	var after []string
	var asked int = 45
	var capacity, fill int
	if field == `,"modelContextWindow":400000` {
		capacity = 400000
	}
	if counts == `{"inputTokens":220000}` {
		fill = 220000
	}
	var next string = "turn_2"
	switch order {
	case "before":
		before = append(before, second)
	case "bound":
		after = []string{second}
	case "older":
		first = countedUsage("background", `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 45)
		before = []string{first, countedUsage(identifier, counts, field, 57)}
		asked = 57

		next = "turn_3"
	}
	checkWindowSteps(test, askWithNotices(test, session, fake, append(before, windowStarted(identifier)), append(after, windowMessage(identifier), windowCompleted(identifier)), asked), asked)
	if order == "after" {
		fake.send(second)
	}
	fake.send(windowStarted("background"))
	if older {
		fake.send(first)
	}
	fake.send(windowMessage("background"))
	fake.send(windowCompleted("background"))
	var status agent.Status
	select {
	case status = <-snapshot:
		var current agent.Status
		var known bool
		current, known = session.StatusWithContextTokens()
		if known != (counts != "{}") || status.ContextTokens != fill || status.ContextWindow != capacity || status != current {
			test.Errorf("%s got %+v", order, status)
		}
	case <-time.After(time.Second):
		test.Fatal("missing callback")
	}
	askWithNotices(test, session, fake, nil, []string{countedUsage(next, "{}", "", 63), windowCompleted(next)}, 6)
}

// TestWindowInterleavedTotals counts only each owner's increments.
func TestWindowInterleavedTotals(test *testing.T) {
	var order string
	for _, order = range []string{"completed", "repeat", "running"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession
		var callback <-chan agent.Turn
		session, callback = windowCallbacks(test, fake)
		var message string = windowMessage("background")
		var lines []string = []string{windowUsage("turn_1"), windowMessage("turn_1"), windowStarted("background"), countedUsage("background", `{"inputTokens":220000}`, "", 57), message}
		var total int = 63
		var background int = 12
		if order == "repeat" {
			total = 57
		}
		if order != "running" {
			lines = append(lines, windowCompleted("background"))
		}
		lines = append(lines, countedUsage("turn_1", "{}", "", total))
		if order == "running" {
			lines = append(lines, countedUsage("background", `{"inputTokens":220000}`, "", 69), message, windowCompleted("background"))
			background = 18
		}
		var asked agent.Turn = askWithNotices(test, session, fake, nil, append(lines, windowMessage("turn_1"), windowCompleted("turn_1")), total-12)
		if len(asked.Steps) != 2 || asked.Steps[0].ThinkingTokens != 45 || asked.Steps[1].ThinkingTokens != total-12 {
			test.Errorf("%s asked steps %+v", order, asked.Steps)
		}
		var turn agent.Turn
		select {
		case turn = <-callback:
			if turn.ThinkingTokens != background || len(turn.Steps) == 0 || turn.Steps[0].ThinkingTokens != 12 || turn.Steps[len(turn.Steps)-1].ThinkingTokens != background {
				test.Errorf("%s got %+v", order, turn)
			}
		default:
			test.Fatal("missing callback")
		}
		checkMeasuredFill(test, session, 220000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 75), windowCompleted("turn_2")}, 75-(total-12+background))
	}
}

// TestWindowPendingReplacement keeps named reasoning through a missing total or unrelated ID.
func TestWindowPendingReplacement(test *testing.T) {
	var order string
	for _, order = range []string{"missing", "started", "bound", "pending", "equal", "unknown first", "pending equal"} {
		var switched bool
		for _, switched = range []bool{false, true} {
			var fake *fakeAppServer = newFakeAppServer(test)
			var session *CodexSession = startOn(test, fake, resumeRequest(test))
			if switched {
				var err error
				_, err = session.SwitchModel(test.Context(), "other")
				if err != nil {
					test.Fatal(err)
				}
			}
			var before []string = []string{windowUsage("turn_1")}
			var after []string
			var total int = 57
			var replacement []string = []string{countedUsage("unknown", "{}", "", 50), countedUsage("", `{"inputTokens":420000}`, `,"modelContextWindow":null`, 57)}
			switch order {
			case "missing":
				before = append(before, `{"method":"thread/tokenUsage/updated","params":{"threadId":"`+recordedThread+`","turnId":"turn_1","tokenUsage":{"last":{"inputTokens":420000}}}}`)
				total = 45
			case "started":
				before = append(append(before, windowStarted("turn_1")), replacement...)
			case "equal":
				replacement[0] = countedUsage("unknown", "{}", "", 57)
				after = replacement
			case "bound":
				after = replacement
			case "pending":
				before = append(before, replacement...)
			case "unknown first":
				before = []string{countedUsage("unknown", "{}", "", 30), before[0], replacement[1]}
			case "pending equal":
				before = append(before, countedUsage("unknown", "{}", "", 57), replacement[1])
			}
			checkWindowSteps(test, askWithNotices(test, session, fake, before, append(after, windowMessage("turn_1"), windowCompleted("turn_1")), total), total)
			checkMeasuredFill(test, session, 420000, true)
			askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 63-total)
		}
	}

}

// TestWindowDelayedUnnamed keeps an active replacement across a delayed reply.
func TestWindowDelayedUnnamed(test *testing.T) {
	var field string
	for _, field = range []string{`,"modelContextWindow":null`, `,"modelContextWindow":400000`} {
		var fake *fakeAppServer
		var session *CodexSession
		var snapshot <-chan agent.Status
		fake, session, snapshot, _ = startWindowOrder(test, "delayed unnamed", false, 57, true)
		var before []string = []string{windowStarted("background"), countedUsage("turn_1", `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 45), countedUsage("unrelated", "{}", "", 50), countedUsage("", `{"inputTokens":220000}`, field, 57), windowMessage("background"), windowCompleted("background")}
		askWithNotices(test, session, fake, before, []string{windowCompleted("turn_1")}, 0)
		var status agent.Status
		select {
		case status = <-snapshot:
			if status != session.Status() {
				test.Errorf("binding changed %+v to %+v", status, session.Status())
			}
		default:
			test.Fatal("missing callback")
		}
		var known bool
		status, known = session.StatusWithContextTokens()
		if !known || status.ContextTokens != 220000 {
			test.Fatalf("got %+v known %v", status, known)
		}
		var capacity int
		if field == `,"modelContextWindow":400000` {
			capacity = 400000
		}
		checkWindow(test, session, capacity)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 6)
	}
}

func windowMessage(identifier string) string {
	return fmt.Sprintf(`{"method":"item/completed","params":{"threadId":"%s","turnId":"%s","item":{"type":"agentMessage","id":"message","text":"%s"}}}`, recordedThread, identifier, identifier)
}

func checkWindowSteps(test *testing.T, turn agent.Turn, thinking int) {
	test.Helper()
	if turn.ThinkingTokens != thinking || len(turn.Steps) != 1 || turn.Steps[0].ThinkingTokens != thinking {
		test.Errorf("got %+v, want %d for turn and step", turn, thinking)
	}
}

// TestWindowOverlappingBaseline preserves the earlier share outside a delivered callback.
func TestWindowOverlappingBaseline(test *testing.T) {
	var pending, increment bool
	for _, pending = range []bool{false, true} {
		for _, increment = range []bool{false, true} {
			var fake *fakeAppServer = newFakeAppServer(test)
			var session *CodexSession
			var callbacks <-chan agent.Turn
			session, callbacks = windowCallbacks(test, fake)
			var before []string = []string{windowStarted("turn_1")}
			var after []string = []string{windowUsage("turn_1")}
			var asked int
			var delivered int = 57
			if pending {
				before = []string{countedUsage("turn_1", "{}", "", 30), windowStarted("middle"), windowUsage("middle")}
				after = nil
				asked = 30
				delivered = 12
			}

			before = append(before, windowStarted("last"), countedUsage("last", `{"inputTokens":220000}`, "", 57), windowMessage("last"), windowCompleted("last"))
			var total int = 57
			if increment {
				total = 63
				asked += 6
				after = append(after, countedUsage("turn_1", "{}", "", total))
			}
			if pending {
				after = append(after, windowMessage("middle"), windowCompleted("middle"))
			}
			var turn agent.Turn = askWithNotices(test, session, fake, before, append(after, windowMessage("turn_1"), windowCompleted("turn_1")), asked)
			checkWindowSteps(test, turn, asked)
			checkMeasuredFill(test, session, 220000, true)
			var expected []int = []int{delivered}
			if pending {
				expected = append(expected, 15)
			}
			var thinking int
			for _, thinking = range expected {
				select {
				case turn = <-callbacks:
					checkWindowSteps(test, turn, thinking)
				default:
					test.Fatal("missing callback")
				}
			}
			askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 69), windowCompleted("turn_2")}, 69-total)
		}
	}
}

func windowCallbacks(test *testing.T, fake *fakeAppServer) (*CodexSession, <-chan agent.Turn) {
	test.Helper()
	var request agent.SessionRequest = resumeRequest(test)
	var callbacks chan agent.Turn = make(chan agent.Turn, 2)
	request.OnUnaskedTurn = func(origin string, turn agent.Turn) { callbacks <- turn }
	return startOn(test, fake, request), callbacks
}

// TestWindowFreshReplacement keeps first order and uses the replacement's model.
func TestWindowFreshReplacement(test *testing.T) {
	var bound bool
	for _, bound = range []bool{true, false} {
		var field string
		for _, field = range []string{"", `,"modelContextWindow":null`, `,"modelContextWindow":0`, `,"modelContextWindow":-1`, `,"modelContextWindow":600000`} {
			checkFreshReplacement(test, bound, "background", field, 420000)
			checkFreshReplacement(test, bound, "background", field, 0)
			checkFreshReplacement(test, bound, "", field, 220000)
		}
	}
}

func checkFreshReplacement(test *testing.T, bound bool, owner, field string, fill int) {
	test.Helper()
	var fake *fakeAppServer
	var session *CodexSession
	var snapshot <-chan agent.Status
	var identifier string
	var total int = 63
	if owner == "" {
		total = 57
	}
	fake, session, snapshot, identifier = startWindowOrder(test, "fresh", true, total-45, true)
	var before []string = []string{windowUsage(identifier), windowStarted(identifier), countedUsage("background", `{"inputTokens":14147}`, `,"modelContextWindow":258400`, 57)}
	var updates []string = []string{countedUsage(owner, fmt.Sprintf(`{"inputTokens":%d}`, fill), field, total), windowStarted("background"), windowMessage("background"), windowCompleted("background")}
	var after []string
	if bound {
		after = updates
	}
	checkWindowSteps(test, askWithNotices(test, session, fake, before, append(after, windowMessage(identifier), windowCompleted(identifier)), 45), 45)
	if !bound {
		var line string
		for _, line = range updates {
			fake.send(line)
		}
	}
	var status agent.Status
	select {
	case status = <-snapshot:
		var capacity int
		if field == `,"modelContextWindow":600000` {
			capacity = 600000
		}
		var known bool
		var current agent.Status
		current, known = session.StatusWithContextTokens()
		if !known || status != current || status.ContextTokens != fill || status.ContextWindow != capacity {
			test.Errorf("bound %v owner %q got %+v known %v want %d/%d", bound, owner, status, known, fill, capacity)
		}
	case <-time.After(time.Second):
		test.Fatal("missing callback")
	}
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_3", "{}", "", 69), windowCompleted("turn_3")}, 69-total)
}

// TestWindowUnnamedPrior excludes a completed owner from a new unnamed update.
func TestWindowUnnamedPrior(test *testing.T) {
	var total int
	for _, total = range []int{45, 57} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession = startOn(test, fake, resumeRequest(test))
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_1", "{}", "", 20), windowCompleted("turn_1")}, 20)
		var before []string = []string{windowUsage("turn_2"), countedUsage("", `{"inputTokens":420000}`, "", total)}
		checkWindowSteps(test, askWithNotices(test, session, fake, before, []string{windowMessage("turn_2"), windowCompleted("turn_2")}, total-20), total-20)
		checkMeasuredFill(test, session, 420000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_3", "{}", "", 63), windowCompleted("turn_3")}, 63-total)
	}
}

// TestWindowProvisional protects steps taken before an unnamed increment.
func TestWindowProvisional(test *testing.T) {
	var total int
	for _, total = range []int{0, 45, 63} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession
		var callbacks <-chan agent.Turn
		session, callbacks = windowCallbacks(test, fake)
		var lines []string = []string{windowUsage("turn_1"), windowMessage("turn_1"), countedUsage("background", `{"inputTokens":220000}`, "", 57), countedUsage("", `{"inputTokens":220000}`, "", 57)}
		if total > 0 {
			lines = append(lines, countedUsage("turn_1", `{"inputTokens":220000}`, "", total))
		}
		lines = append(lines, windowStarted("background"), windowMessage("background"), windowCompleted("background"), windowMessage("turn_1"), windowCompleted("turn_1"))
		var thinking int = max(total, 57) - 12
		var asked agent.Turn = askWithNotices(test, session, fake, nil, lines, thinking)
		if len(asked.Steps) != 2 || asked.Steps[0].ThinkingTokens != 45 || asked.Steps[1].ThinkingTokens != thinking {
			test.Errorf("total %d asked %+v", total, asked)
		}
		var background agent.Turn
		select {
		case background = <-callbacks:
			checkWindowSteps(test, background, 12)
		default:
			test.Fatal("missing callback")
		}
		checkMeasuredFill(test, session, 220000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 69), windowCompleted("turn_2")}, 69-max(total, 57))
	}
}

// TestWindowOverlappingReplay ignores a completed owner's repeated total.
func TestWindowOverlappingReplay(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession
	var callbacks <-chan agent.Turn
	session, callbacks = windowCallbacks(test, fake)
	var repeat string = countedUsage("turn_1", "{}", "", 63)
	var lines []string = []string{windowUsage("turn_1"), windowMessage("turn_1"), windowStarted("background"), countedUsage("background", `{"inputTokens":220000}`, "", 57), windowMessage("background"), repeat, windowMessage("turn_1"), windowCompleted("turn_1")}
	var asked agent.Turn = askWithNotices(test, session, fake, nil, lines, 51)
	if len(asked.Steps) != 2 || asked.Steps[0].ThinkingTokens != 45 || asked.Steps[1].ThinkingTokens != 51 {
		test.Errorf("asked %+v", asked)
	}
	fake.send(repeat)
	fake.send(countedUsage("background", `{"inputTokens":220000}`, "", 69))
	fake.send(windowMessage("background"))
	fake.send(windowCompleted("background"))
	var background agent.Turn
	select {
	case background = <-callbacks:
		checkBackgroundSteps(test, background, 12, 18)
	case <-time.After(time.Second):
		test.Fatal("missing callback")
	}
	checkMeasuredFill(test, session, 220000, true)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 75), windowCompleted("turn_2")}, 6)
}

// TestWindowPendingIncrements confirms interleaved samples in either order.
func TestWindowPendingIncrements(test *testing.T) {
	var order string
	for _, order = range []string{"asked", "background", "reply", "running", "early start", "repeat"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession
		var callbacks <-chan agent.Turn
		session, callbacks = windowCallbacks(test, fake)
		var before []string = []string{windowUsage("turn_1"), countedUsage("background", `{"inputTokens":220000}`, "", 57), countedUsage("turn_1", "{}", "", 63)}
		if order == "running" {
			before = []string{windowStarted("turn_1"), before[0], before[1], before[2]}
		} else if order == "asked" {
			before = append(before, windowStarted("turn_1"))
		}
		if order == "repeat" {
			before = append(before, countedUsage("background", "{}", "", 63))
		}
		if order == "early start" {
			before = append([]string{windowStarted("background")}, before...)
		} else if order != "reply" {
			before = append(before, windowStarted("background"))
		}
		var after []string
		if order == "reply" {
			after = append(after, windowStarted("background"))
		}
		after = append(after, windowMessage("background"), countedUsage("background", `{"inputTokens":220000}`, "", 69), windowMessage("background"), windowCompleted("background"), windowMessage("turn_1"), windowCompleted("turn_1"))
		checkWindowSteps(test, askWithNotices(test, session, fake, before, after, 51), 51)
		var background agent.Turn
		select {
		case background = <-callbacks:
			checkBackgroundSteps(test, background, 12, 18)
		default:
			test.Fatal("missing callback")
		}
		if order == "early start" {
			checkMeasuredFill(test, session, 0, false)
		} else {
			checkMeasuredFill(test, session, 220000, true)
		}
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 75), windowCompleted("turn_2")}, 6)
	}
}

// TestWindowSameOwner preserves progress when a named repeat confirms an estimate.
func TestWindowSameOwner(test *testing.T) {
	checkSameOwner(test, false)
	checkSameOwner(test, true)
}

func checkSameOwner(test *testing.T, pending bool) {
	test.Helper()
	var fake *fakeAppServer = newFakeAppServer(test)
	var message string = windowMessage("turn_1")
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	var unnamed string = countedUsage("", `{"inputTokens":220000}`, "", 57)
	var expectedSteps []int = []int{45, 57, 57}
	fake.mutex.Lock()
	fake.turnLines = []string{message, countedUsage("turn_1", `{"inputTokens":220000}`, "", 57), message, windowCompleted("turn_1")}
	if pending {
		fake.beforeTurnAnswer = []string{windowUsage("turn_1"), countedUsage("", "{}", "", 50), unnamed}
		expectedSteps = expectedSteps[1:]
	} else {
		fake.turnLines = append([]string{windowUsage("turn_1"), message, countedUsage("unknown", "{}", "", 57), unnamed}, fake.turnLines...)
	}
	fake.mutex.Unlock()
	var progress []int
	var turn agent.Turn
	var err error
	turn, err = session.Ask("chat", "same owner", func(current agent.Turn) { progress = append(progress, current.ThinkingTokens) })
	if err != nil || turn.ThinkingTokens != 57 || len(turn.Steps) != len(expectedSteps) || len(progress) != len(expectedSteps) {
		test.Fatalf("got %+v progress %v error %v", turn, progress, err)
	}
	var index, expected int
	for index, expected = range expectedSteps {
		if progress[index] != expected || turn.Steps[index].ThinkingTokens != expected {
			test.Errorf("step %d got %+v progress %v", index, turn.Steps, progress)
		}
	}
	checkMeasuredFill(test, session, 220000, true)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 63), windowCompleted("turn_2")}, 6)
}

// TestWindowCompletionGap keeps an unnamed thread total across Ask cleanup.
func TestWindowCompletionGap(test *testing.T) {
	var candidate string
	for _, candidate = range []string{"unknown", "background"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession
		var callbacks <-chan agent.Turn
		session, callbacks = windowCallbacks(test, fake)
		var expected int = 37
		var total int = 57
		var lines []string = []string{countedUsage("turn_1", "{}", "", 20), windowUsage(candidate), windowMessage("turn_1")}
		var gap string = windowCompleted("turn_1") + "\n" + countedUsage("", `{"inputTokens":420000}`, "", 57) + "\n" + windowStarted("background")
		if candidate == "unknown" {
			expected = 6
			total = 63
			gap += "\n" + countedUsage("background", `{"inputTokens":420000}`, "", total)
		}
		checkWindowSteps(test, askWithNotices(test, session, fake, nil, append(lines, gap, windowMessage("background"), windowCompleted("background")), 20), 20)
		var turn agent.Turn
		select {
		case turn = <-callbacks:
			checkWindowSteps(test, turn, expected)
		case <-time.After(time.Second):
			test.Fatal("missing callback")
		}
		checkMeasuredFill(test, session, 420000, true)
		askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", total+6), windowCompleted("turn_2")}, 6)
	}
}

// TestWindowUnclaimedTotal checks a new Ask after a speculative report.
func TestWindowUnclaimedTotal(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_1", "{}", "", 20), windowCompleted("turn_1")}, 20)
	fake.send(windowUsage("unknown"))
	fake.send(countedUsage("", `{"inputTokens":420000}`, "", 57))
	checkWindowSteps(test, askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", `{"inputTokens":220000}`, "", 63), windowMessage("turn_2"), windowCompleted("turn_2")}, 6), 6)
	checkMeasuredFill(test, session, 220000, true)
}

func checkBackgroundSteps(test *testing.T, turn agent.Turn, first, last int) {
	test.Helper()
	if turn.ThinkingTokens != last || len(turn.Steps) != 2 || turn.Steps[0].ThinkingTokens != first || turn.Steps[1].ThinkingTokens != last {
		test.Errorf("background %+v, want %d then %d", turn, first, last)
	}
}

// TestWindowFirstRepeat keeps an already named increase with the first reporter.
func TestWindowFirstRepeat(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession
	var callbacks <-chan agent.Turn
	session, callbacks = windowCallbacks(test, fake)
	var message string = windowMessage("turn_1")
	var lines []string = []string{windowUsage("turn_1"), message, windowStarted("background"), countedUsage("turn_1", "{}", "", 63), message, countedUsage("background", "{}", "", 63), windowMessage("background"), countedUsage("background", `{"inputTokens":220000}`, "", 69), windowMessage("background"), windowCompleted("background"), message, windowCompleted("turn_1")}
	var turn agent.Turn = askWithNotices(test, session, fake, nil, lines, 63)
	if len(turn.Steps) != 3 || turn.Steps[0].ThinkingTokens != 45 || turn.Steps[1].ThinkingTokens != 63 || turn.Steps[2].ThinkingTokens != 63 {
		test.Errorf("asked %+v", turn)
	}
	select {
	case turn = <-callbacks:
		checkBackgroundSteps(test, turn, 0, 6)
	default:
		test.Fatal("missing callback")
	}
	checkMeasuredFill(test, session, 220000, true)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 75), windowCompleted("turn_2")}, 6)
}

// TestWindowNoReceiver leaves undelivered provisional usage available to its named owner.
func TestWindowNoReceiver(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, resumeRequest(test))
	var before []string = []string{windowStarted("background"), windowUsage("turn_1"), countedUsage("", `{"inputTokens":220000}`, "", 45), windowMessage("background"), windowCompleted("background")}
	checkWindowSteps(test, askWithNotices(test, session, fake, before, []string{windowMessage("turn_1"), windowCompleted("turn_1")}, 45), 45)
	checkMeasuredFill(test, session, 220000, true)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_2", "{}", "", 51), windowCompleted("turn_2")}, 6)
}

// TestWindowSettledSamples keeps delivered tokens out of delayed starts.
func TestWindowSettledSamples(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession
	var callbacks <-chan agent.Turn
	session, callbacks = windowCallbacks(test, fake)
	var index int
	for index = 1; index <= 8; index++ {
		var name string = fmt.Sprintf("turn_%d", index)
		var prior int = (index - 1) * 3
		var before []string = []string{countedUsage("background", `{"inputTokens":14147}`, "", prior+1)}
		var end string = windowCompleted(name) + "\n" + countedUsage(name, `{"inputTokens":220000}`, "", prior+3)
		askWithNotices(test, session, fake, before, []string{countedUsage(name, "{}", "", prior+2), end}, 2)
	}
	fake.send(windowStarted("background"))
	fake.send(windowMessage("background"))
	fake.send(windowCompleted("background"))
	var turn agent.Turn
	select {
	case turn = <-callbacks:
		checkWindowSteps(test, turn, 0)
	case <-time.After(time.Second):
		test.Fatal("missing callback")
	}
	checkMeasuredFill(test, session, 220000, true)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_9", "{}", "", 30), windowCompleted("turn_9")}, 6)
}

// TestWindowConfirmedGap preserves named increases on either side of unnamed usage.
func TestWindowConfirmedGap(test *testing.T) {
	var order string
	for _, order = range []string{"confirmed", "callback first", "interposed", "named first"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		var session *CodexSession
		var callbacks <-chan agent.Turn
		session, callbacks = windowCallbacks(test, fake)
		var usage func(string, int) string = func(owner string, total int) string { return countedUsage(owner, `{"inputTokens":220000}`, "", total) }
		var start string = windowStarted("background")
		var before []string = []string{windowUsage("turn_1"), usage("", 57), usage("turn_1", 57), start, usage("background", 63)}
		var finish []string = []string{windowMessage("background"), windowCompleted("background")}
		var asked int = 57
		switch order {
		case "callback first":
			before = append(before, finish...)
			finish = nil
		case "interposed":
			before = []string{windowUsage("turn_1"), usage("", 50), usage("turn_1", 50), usage("background", 57), usage("turn_1", 63), start}
			asked = 56
		case "named first":
			before = []string{windowUsage("turn_1"), usage("background", 57), usage("", 63), windowStarted("turn_1"), start}
			asked = 51
		}
		var turn agent.Turn
		var progress int
		turn = askWithProgress(test, session, fake, before, append(finish, windowMessage("turn_1"), windowCompleted("turn_1")), asked, func(update agent.Turn) { progress = update.ThinkingTokens })
		checkWindowSteps(test, turn, asked)
		if progress != asked {
			test.Errorf("%s progress %d, want %d", order, progress, asked)
		}
		select {
		case turn = <-callbacks:
			checkWindowSteps(test, turn, 63-asked)
		default:
			test.Fatal("missing background callback")
		}
		checkMeasuredFill(test, session, 220000, true)
		askWithNotices(test, session, fake, nil, []string{usage("turn_2", 69), windowCompleted("turn_2")}, 6)
	}
}

// TestWindowIdleHistory keeps the pending share across later settled turns.
func TestWindowIdleHistory(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession
	var callbacks <-chan agent.Turn
	session, callbacks = windowCallbacks(test, fake)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_1", "{}", "", 20), windowCompleted("turn_1")}, 20)
	fake.send(countedUsage("background", "{}", "", 30))
	var total int = 57
	var index int
	for index = 2; index <= 130; index++ {
		var name string = fmt.Sprintf("turn_%d", index)
		fake.send(countedUsage("", "{}", "", total))
		askWithNotices(test, session, fake, nil, []string{countedUsage(name, `{"inputTokens":220000}`, "", total+6), windowCompleted(name)}, 6)
		total += 7
	}
	fake.send(windowStarted("background"))
	fake.send(windowMessage("background"))
	fake.send(windowCompleted("background"))
	var turn agent.Turn
	select {
	case turn = <-callbacks:
		checkWindowSteps(test, turn, 10)
	case <-time.After(time.Second):
		test.Fatal("missing callback")
	}
	checkMeasuredFill(test, session, 220000, true)
	askWithNotices(test, session, fake, nil, []string{countedUsage("turn_131", "{}", "", total+5), windowCompleted("turn_131")}, 6)
}
