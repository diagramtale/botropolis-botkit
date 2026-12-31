// Tests of the Codex starter and session against a fake app-server, its
// turns played from a turn recorded from Codex 0.156.1
// (docs/botkit-design.md, acceptance criterion 23).

package codex

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// botRequest is a session request for a bot with a tool server.
func botRequest(folder string) agent.SessionRequest {
	return agent.SessionRequest{
		WorkingFolder: folder,
		Instructions:  "You are a bot.",
		Model:         "gpt-5.5",
		Effort:        "high",
		ToolServer:    &agent.ToolServer{Name: "botropolis", Command: "/opt/bot/tools", Arguments: []string{"mcp"}},
		Environment:   []string{"BOT_TOKEN=secret"},
	}
}

// startOn starts a session for request on fake.
func startOn(test *testing.T, fake *fakeAppServer, request agent.SessionRequest) *CodexSession {
	return startWith(test, fake, request, CodexStarter{})
}

func startWith(test *testing.T, fake *fakeAppServer, request agent.SessionRequest, starter CodexStarter) *CodexSession {
	test.Helper()
	starter.launch = fake.launch
	var session agent.Session
	var err error
	session, err = starter.Start(request)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	test.Cleanup(session.Stop)
	return session.(*CodexSession)
}

// TestASessionStartsAThreadWithItsInstructionsModelAndServers checks the
// command's overrides and thread/start's parameters.
func TestASessionStartsAThreadWithItsInstructionsModelAndServers(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var folder string = test.TempDir()
	var session *CodexSession = startOn(test, fake, botRequest(folder))
	var arguments []string = fake.launchedArguments()
	var joined string = strings.Join(arguments, " ")
	var wanted string
	for _, wanted = range []string{
		`app-server`,
		`-c mcp_servers.botropolis.command="/opt/bot/tools"`,
		`-c mcp_servers.botropolis.args=["mcp"]`,
		`-c mcp_servers.botropolis.env_vars=["BOT_TOKEN"]`,
	} {
		if !strings.Contains(joined, wanted) {
			test.Errorf("the app-server ran with %q, missing %s", arguments, wanted)
		}
	}
	if strings.Contains(joined, "secret") {
		test.Errorf("the token's value is on the command line: %q", arguments)
	}
	if fake.command.Dir != folder || !slices.Contains(fake.command.Env, "BOT_TOKEN=secret") {
		test.Errorf("the app-server ran in %s with the request's environment missing", fake.command.Dir)
	}
	var started []map[string]any = fake.requests("thread/start")
	if len(started) != 1 {
		test.Fatalf("thread/start sent %d times", len(started))
	}
	var parameters map[string]any = started[0]
	if parameters["developerInstructions"] != "You are a bot." || parameters["model"] != "gpt-5.5" ||
		parameters["cwd"] != folder || parameters["approvalPolicy"] != "never" ||
		parameters["approvalsReviewer"] != nil || parameters["sandbox"] != "workspace-write" {
		test.Errorf("thread/start was sent %v", parameters)
	}
	if len(fake.requests("initialize")) != 1 || len(fake.requests("initialized")) != 1 {
		test.Error("the session did not make the handshake")
	}
	var status agent.Status = session.Status()
	if status.SessionIdentifier != "thr_new" || status.Model != "gpt-fake" {
		test.Errorf("the status is %+v", status)
	}
}

// TestAutomaticReviewAppliesToNewAndResumedThreads checks the policy sent
// to Codex and the boundary a locked-down request keeps.
func TestAutomaticReviewAppliesToNewAndResumedThreads(test *testing.T) {
	type reviewScenario struct {
		method     string
		lockedDown bool
		policy     string
		reviewer   any
		sandbox    string
	}
	var scenario reviewScenario
	for _, scenario = range []reviewScenario{
		{"thread/start", false, "on-request", "auto_review", "workspace-write"},
		{"thread/resume", false, "on-request", "auto_review", "workspace-write"},
		{"thread/start", true, "never", nil, "read-only"},
		{"thread/resume", true, "never", nil, "read-only"},
	} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.threads = []string{"thr_newest"}
		var request agent.SessionRequest = botRequest(test.TempDir())
		request.Continue = scenario.method == "thread/resume"
		request.LockedDown = scenario.lockedDown
		startWith(test, fake, request, CodexStarter{AutoReview: true})
		var sent []map[string]any = fake.requests(scenario.method)
		if len(sent) != 1 || sent[0]["approvalPolicy"] != scenario.policy ||
			sent[0]["approvalsReviewer"] != scenario.reviewer || sent[0]["sandbox"] != scenario.sandbox {
			test.Errorf("%s (locked down %t) was sent %v", scenario.method, scenario.lockedDown, sent)
		}
	}
}

// TestContinueResumesTheFoldersNewestThread starts a continued session in
// a folder with threads, and one in a folder with none.
func TestContinueResumesTheFoldersNewestThread(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.threads = []string{"thr_newest", "thr_older"}
	var request agent.SessionRequest = botRequest(test.TempDir())
	request.Continue = true
	var session *CodexSession = startOn(test, fake, request)
	var listed []map[string]any = fake.requests("thread/list")
	if len(listed) != 1 || listed[0]["cwd"] != request.WorkingFolder || listed[0]["sortDirection"] != "desc" {
		test.Errorf("thread/list was sent %v", listed)
	}
	var resumed []map[string]any = fake.requests("thread/resume")
	if len(resumed) != 1 || resumed[0]["threadId"] != "thr_newest" || resumed[0]["developerInstructions"] != "You are a bot." ||
		resumed[0]["approvalPolicy"] != "never" || resumed[0]["approvalsReviewer"] != nil {
		test.Errorf("thread/resume was sent %v", resumed)
	}
	if session.Status().SessionIdentifier != "thr_newest" {
		test.Errorf("the session holds %s", session.Status().SessionIdentifier)
	}

	var empty *fakeAppServer = newFakeAppServer(test)
	startOn(test, empty, request)
	if len(empty.requests("thread/resume")) != 0 || len(empty.requests("thread/start")) != 1 {
		test.Error("a continued session in a folder with no thread did not start one")
	}
}

// TestAnAskGivesTheTurnsStepsInOrderAndItsFinalText asks on the recorded
// turn: a commentary, a shell command, and the final answer.
func TestAnAskGivesTheTurnsStepsInOrderAndItsFinalText(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var reported int
	var progress agent.ProgressReport = func(turn agent.Turn) { reported++ }
	var turn agent.Turn
	var err error
	turn, err = session.Ask("chat-1", "Run echo hi, then say OK.", progress)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	if turn.Failed || turn.Text != "OK" {
		test.Errorf("the turn is %+v, want OK", turn)
	}
	if len(turn.Steps) != 3 || turn.Steps[0].Kind != agent.StepText || turn.Steps[0].Text != "I’ll run the command.\n" ||
		turn.Steps[1].Kind != agent.StepToolCall || turn.Steps[1].Tool.Name != "shell" ||
		!strings.Contains(string(turn.Steps[1].Tool.Input), "echo hi") ||
		turn.Steps[2].Kind != agent.StepText || turn.Steps[2].Text != "OK" {
		test.Errorf("the steps are %+v", turn.Steps)
	}
	if reported != 3 || turn.EndedAt.IsZero() {
		test.Errorf("progress was told %d times, the turn ended at %v", reported, turn.EndedAt)
	}
	var started []map[string]any = fake.requests("turn/start")
	if len(started) != 1 || started[0]["threadId"] != "thr_new" || started[0]["model"] != "gpt-fake" || started[0]["effort"] != "high" {
		test.Errorf("turn/start was sent %v", started)
	}
	var input []any
	input, _ = started[0]["input"].([]any)
	if len(input) != 1 || !strings.Contains(string(encoded(input[0])), "Run echo hi, then say OK.") {
		test.Errorf("the question was sent as %v", started[0]["input"])
	}
	var status agent.Status = session.Status()
	if status.ContextTokens == 0 || status.ContextWindow == 0 {
		test.Errorf("the status after a turn is %+v", status)
	}
}

// TestAFailedTurnIsFailedWithItsError plays a turn that fails, and one
// whose MCP call fails.
func TestAFailedTurnIsFailedWithItsError(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.turnLines = []string{
		`{"method":"item/started","params":{"threadId":"thr_new","turnId":"` + recordedTurn + `","item":{"type":"mcpToolCall","id":"call_1","server":"botropolis","tool":"send","arguments":{"text":"hi"},"status":"inProgress"}}}`,
		`{"method":"item/completed","params":{"threadId":"thr_new","turnId":"` + recordedTurn + `","item":{"type":"mcpToolCall","id":"call_1","server":"botropolis","tool":"send","arguments":{"text":"hi"},"status":"failed","error":{"message":"refused"}}}}`,
		`{"method":"turn/completed","params":{"threadId":"thr_new","turn":{"id":"` + recordedTurn + `","status":"failed","items":[],"error":{"message":"usage limit reached"}}}}`,
	}
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var turn agent.Turn
	var err error
	turn, err = session.Ask("chat-1", "Send hi.", nil)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	if !turn.Failed || turn.Text != "usage limit reached" {
		test.Errorf("the turn is %+v, want failed with its error", turn)
	}
	if len(turn.Steps) != 2 || turn.Steps[0].Tool.Name != "mcp__botropolis__send" || turn.Steps[1].Kind != agent.StepToolFailure ||
		turn.Steps[1].Text != "refused" || turn.Steps[1].Tool.Identifier != "call_1" {
		test.Errorf("the steps are %+v", turn.Steps)
	}
}

// TestInterruptSteerAndCompactEachSendTheirRequest runs a held turn, steers
// into it, interrupts it, then compacts the thread.
func TestInterruptSteerAndCompactEachSendTheirRequest(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.holdTurns = true
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var err error = session.Steer("chat-1", "msg-0", "too early")
	if err == nil {
		test.Error("a steer with no turn running was taken")
	}
	var ended chan agent.Turn = make(chan agent.Turn, 1)
	var ask func() = func() {
		var turn agent.Turn
		turn, _ = session.Ask("chat-1", "Think long.", nil)
		ended <- turn
	}
	go ask()
	var deadline time.Time = time.Now().Add(5 * time.Second)
	for session.runningTurn() == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	err = session.Steer("chat-2", "msg-1", "also this")
	if err != nil {
		test.Fatalf("Steer: %v", err)
	}
	var steered []map[string]any = fake.requests("turn/steer")
	if len(steered) != 1 || steered[0]["expectedTurnId"] != "turn_1" || steered[0]["clientUserMessageId"] != "msg-1" {
		test.Errorf("turn/steer was sent %v", steered)
	}
	err = session.Interrupt(context.Background())
	if err != nil {
		test.Fatalf("Interrupt: %v", err)
	}
	var turn agent.Turn
	select {
	case turn = <-ended:
	case <-time.After(5 * time.Second):
		test.Fatal("the interrupted turn never ended")
	}
	if !turn.Failed || !slices.Equal(turn.Steered, []string{"msg-1"}) {
		test.Errorf("the interrupted turn is %+v", turn)
	}
	var interrupted []map[string]any = fake.requests("turn/interrupt")
	if len(interrupted) != 1 || interrupted[0]["turnId"] != "turn_1" || interrupted[0]["threadId"] != "thr_new" {
		test.Errorf("turn/interrupt was sent %v", interrupted)
	}
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = session.Compact(callContext, "keep the plan")
	if err != nil {
		test.Fatalf("Compact: %v", err)
	}
	if len(fake.requests("thread/compact/start")) != 1 {
		test.Error("thread/compact/start was not sent")
	}
}

// runningTurn is the id of the turn an Ask waits for, empty when none.
func (session *CodexSession) runningTurn() string {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	if session.asked == nil {
		return ""
	}
	return session.asked.identifier
}

// TestSwitchModelRunsTheNextTurnOnIt switches the model, then asks.
func TestSwitchModelRunsTheNextTurnOnIt(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var model string
	var err error
	model, err = session.SwitchModel(context.Background(), "gpt-5.5-mini")
	if err != nil || model != "gpt-5.5-mini" || session.Status().Model != "gpt-5.5-mini" {
		test.Fatalf("SwitchModel: %q, %v", model, err)
	}
	_, err = session.Ask("chat-1", "Hello.", nil)
	if err != nil {
		test.Fatal(err)
	}
	var started []map[string]any = fake.requests("turn/start")
	if len(started) != 1 || started[0]["model"] != "gpt-5.5-mini" {
		test.Errorf("turn/start was sent %v", started)
	}
}

// TestUsageReadsTheAccountsLimits reads the recorded rate limits.
func TestUsageReadsTheAccountsLimits(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var usage agent.Usage
	var err error
	usage, err = session.Usage(context.Background())
	if err != nil {
		test.Fatalf("Usage: %v", err)
	}
	if usage.Plan != "team" || len(usage.Limits) != 2 || usage.Limits[0].Window != 5*time.Hour ||
		usage.Limits[1].Window != 7*24*time.Hour || usage.Limits[0].ResetsAt.Unix() != 1797394678 {
		test.Errorf("the usage is %+v", usage)
	}
	if len(fake.requests("account/rateLimits/read")) != 1 {
		test.Error("account/rateLimits/read was not sent")
	}
	var reader agent.UsageReader
	var isReader bool
	reader, isReader = agent.Session(session).(agent.UsageReader)
	if !isReader || reader == nil {
		test.Error("a Codex session is no UsageReader")
	}
}

// TestTheMCPSignInListsReloadsAndSignsIn lists the servers, reconnects
// one, and signs in to another through its callback.
func TestTheMCPSignInListsReloadsAndSignsIn(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var servers []agent.MCPServer
	var err error
	servers, err = session.MCPServers(context.Background())
	if err != nil {
		test.Fatalf("MCPServers: %v", err)
	}
	var wanted []agent.MCPServer = []agent.MCPServer{
		{Name: "botropolis", Connected: true, Tools: 2},
		{Name: "figma", SignedOut: true},
		{Name: "broken", Problem: "failed: exited"},
	}
	if !slices.Equal(servers, wanted) {
		test.Errorf("the servers are %+v, want %+v", servers, wanted)
	}
	var server agent.MCPServer
	server, err = session.ReconnectMCP(context.Background(), "botropolis")
	if err != nil || !server.Connected || len(fake.requests("config/mcpServer/reload")) != 1 {
		test.Errorf("ReconnectMCP: %+v, %v", server, err)
	}
	_, err = session.FinishMCPLogin(context.Background(), "http://127.0.0.1:1/callback")
	if !errors.Is(err, agent.ErrNoMCPSignIn) {
		test.Errorf("finishing a sign-in never started: %v", err)
	}
	var address string
	address, err = session.StartMCPLogin(context.Background(), "figma")
	if err != nil || address != "https://auth.example/authorize?state=fake" {
		test.Fatalf("StartMCPLogin: %q, %v", address, err)
	}
	var login []map[string]any = fake.requests("mcpServer/oauth/login")
	if len(login) != 1 || login[0]["name"] != "figma" || login[0]["threadId"] != "thr_new" {
		test.Errorf("mcpServer/oauth/login was sent %v", login)
	}
	var called bool
	var callback http.HandlerFunc = func(writer http.ResponseWriter, request *http.Request) {
		called = request.URL.Query().Get("code") == "abc"
		fake.sendJSON(map[string]any{"method": "mcpServer/oauthLogin/completed",
			"params": map[string]any{"name": "figma", "success": true, "error": nil}})
	}
	var listener *httptest.Server = httptest.NewServer(callback)
	defer listener.Close()
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server, err = session.FinishMCPLogin(callContext, listener.URL+"/callback?code=abc")
	if err != nil || !called || server.Name != "figma" {
		test.Errorf("FinishMCPLogin: %+v, %v, callback called %v", server, err, called)
	}
}

// TestEveryApprovalIsRefused makes the requests a bot cannot answer and
// checks each answer.
func TestEveryApprovalIsRefused(test *testing.T) {
	checkApprovalRefusals(test, CodexStarter{})
	checkApprovalRefusals(test, CodexStarter{AutoReview: true})
	checkApprovalRefusals(test, CodexStarter{Unattended: true})
}

// Even with automatic review, a request reaching the bot is for a human.
func checkApprovalRefusals(test *testing.T, starter CodexStarter) {
	test.Helper()
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.threadPolicy = fullAccessAnswer()
	startWith(test, fake, botRequest(test.TempDir()), starter)
	var cases map[string]string = map[string]string{
		"item/commandExecution/requestApproval": `{"decision":"decline"}`,
		"item/fileChange/requestApproval":       `{"decision":"decline"}`,
		"execCommandApproval":                   `{"decision":"denied"}`,
		"mcpServer/elicitation/request":         `{"action":"decline"}`,
		"item/tool/requestUserInput":            `{"answers":{}}`,
	}
	var method string
	var wanted string
	for method, wanted = range cases {
		fake.sendJSON(map[string]any{"id": method, "method": method, "params": map[string]any{"threadId": "thr_new"}})
		var answer receivedMessage
		var found bool
		answer, found = fake.answerTo(method)
		if !found || string(answer.Result) != wanted {
			test.Errorf("%s was answered %s, want %s", method, answer.Result, wanted)
		}
	}
	fake.sendJSON(map[string]any{"id": "other", "method": "item/permissions/requestApproval", "params": map[string]any{}})
	var answer receivedMessage
	var found bool
	answer, found = fake.answerTo("other")
	if !found || answer.Error == nil {
		test.Errorf("a permissions request was answered %+v", answer)
	}
}

// TestALockedDownSessionIsReadOnlyWithOnlyItsToolServer starts a locked
// down session with further MCP servers and checks none of them, nor the
// machine's own, nor Codex's apps, are loaded.
func TestALockedDownSessionIsReadOnlyWithOnlyItsToolServer(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var request agent.SessionRequest = botRequest(test.TempDir())
	request.LockedDown = true
	request.Lean = true
	request.MCPServers = map[string]map[string]any{"github": {"url": "https://example.com/mcp"}}
	startOn(test, fake, request)
	var arguments []string = fake.launchedArguments()
	var joined string = strings.Join(arguments, " ")
	var wanted string
	for _, wanted = range []string{`-c features.apps=false`, `-c web_search="disabled"`,
		`-c mcp_servers.botropolis.command="/opt/bot/tools"`} {
		if !strings.Contains(joined, wanted) {
			test.Errorf("the locked-down app-server ran with %q, missing %s", arguments, wanted)
		}
	}
	if strings.Contains(joined, "github") {
		test.Errorf("a locked-down session loaded a further MCP server: %q", arguments)
	}
	var started []map[string]any = fake.requests("thread/start")
	if len(started) != 1 || started[0]["sandbox"] != "read-only" || started[0]["approvalPolicy"] != "never" {
		test.Fatalf("thread/start was sent %v", started)
	}
	var configuration map[string]any
	configuration, _ = started[0]["config"].(map[string]any)
	var turnedOff map[string]any = map[string]any{"mcp_servers.github.enabled": false, "mcp_servers.machine.enabled": false}
	if !reflect.DeepEqual(configuration, turnedOff) {
		test.Errorf("the thread's configuration is %v, want %v", configuration, turnedOff)
	}
}

// TestAStrictMCPSessionTurnsOffTheMachinesServers starts a StrictMCP
// session and checks its thread turns off the servers Codex's own
// configuration gives, keeping the tool server and its further one.
func TestAStrictMCPSessionTurnsOffTheMachinesServers(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var request agent.SessionRequest = botRequest(test.TempDir())
	request.StrictMCP = true
	request.MCPServers = map[string]map[string]any{"github": {"url": "https://example.com/mcp"}}
	startOn(test, fake, request)
	var started []map[string]any = fake.requests("thread/start")
	if len(started) != 1 {
		test.Fatalf("thread/start was sent %v", started)
	}
	var configuration map[string]any
	configuration, _ = started[0]["config"].(map[string]any)
	var turnedOff map[string]any = map[string]any{"mcp_servers.machine.enabled": false}
	if !reflect.DeepEqual(configuration, turnedOff) {
		test.Errorf("the thread's configuration is %v, want %v", configuration, turnedOff)
	}
}

// TestASessionNeitherLockedDownNorStrictKeepsTheMachinesServers checks
// an ordinary session reads no configuration and turns nothing off.
func TestASessionNeitherLockedDownNorStrictKeepsTheMachinesServers(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	startOn(test, fake, botRequest(test.TempDir()))
	var started []map[string]any = fake.requests("thread/start")
	if len(started) != 1 || started[0]["config"] != nil || len(fake.requests("config/read")) != 0 {
		test.Errorf("an ordinary session's thread/start was sent %v", started)
	}
}

// TestALeanSessionLoadsItsFurtherServers checks MCPServers become
// overrides, and one with neither url nor command is left out with a
// warning.
func TestALeanSessionLoadsItsFurtherServers(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var request agent.SessionRequest = botRequest(test.TempDir())
	request.Lean = true
	request.MCPServers = map[string]map[string]any{
		"github": {"url": "https://example.com/mcp"},
		"local":  {"command": "/bin/server", "args": []any{"--stdio"}},
		"empty":  {},
	}
	var warnings []string
	request.OnWarning = func(warning string) { warnings = append(warnings, warning) }
	startOn(test, fake, request)
	var joined string = strings.Join(fake.launchedArguments(), " ")
	var wanted string
	for _, wanted = range []string{`mcp_servers.github.url="https://example.com/mcp"`, `mcp_servers.local.command="/bin/server"`,
		`mcp_servers.local.args=["--stdio"]`} {
		if !strings.Contains(joined, wanted) {
			test.Errorf("the app-server ran with %s, missing %s", joined, wanted)
		}
	}
	if strings.Contains(joined, "mcp_servers.empty") || len(warnings) != 1 {
		test.Errorf("the server with neither was not left out with a warning: %v", warnings)
	}
}

// TestStopEndsTheProcess stops a session and checks the fake ended, and
// that a later Ask fails.
func TestStopEndsTheProcess(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	session.Stop()
	if !fake.wasStopped() {
		test.Error("Stop left the app-server running")
	}
	var err error
	_, err = session.Ask("chat-1", "Still there?", nil)
	if err == nil {
		test.Error("a stopped session took a question")
	}
}

// TestAFailedStartStopsTheServerAndSaysWhy fails thread/start.
func TestAFailedStartStopsTheServerAndSaysWhy(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.failStart = true
	var err error
	_, err = CodexStarter{launch: fake.launch}.Start(botRequest(test.TempDir()))
	if err == nil || !strings.Contains(err.Error(), "not signed in") {
		test.Errorf("the failed start said %v", err)
	}
	if !fake.wasStopped() {
		test.Error("a failed start left the app-server running")
	}
}

// TestAMissingProgramIsTheLauncherMissing starts a launcher that is not
// on this machine.
func TestAMissingProgramIsTheLauncherMissing(test *testing.T) {
	var request agent.SessionRequest = botRequest(test.TempDir())
	request.Launcher = "/nonexistent/codex-gone"
	var err error
	_, err = CodexStarter{}.Start(request)
	if !errors.Is(err, agent.ErrLauncherMissing) {
		test.Errorf("a missing launcher: %v", err)
	}
}

// TestAnUnaskedTurnGoesToOnUnaskedTurn plays a turn no Ask waits for.
func TestAnUnaskedTurnGoesToOnUnaskedTurn(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var request agent.SessionRequest = botRequest(test.TempDir())
	var told chan agent.Turn = make(chan agent.Turn, 1)
	request.OnUnaskedTurn = func(origin string, turn agent.Turn) { told <- turn }
	var running []bool
	request.OnTurnByItself = func(isRunning bool) { running = append(running, isRunning) }
	startOn(test, fake, request)
	var line string
	for _, line = range strings.Split(strings.TrimSpace(string(readTestdata(test, "command-turn.jsonl"))), "\n") {
		fake.send(strings.ReplaceAll(line, recordedThread, "thr_new"))
	}
	var turn agent.Turn
	select {
	case turn = <-told:
	case <-time.After(5 * time.Second):
		test.Fatal("the unasked turn was never told")
	}
	if turn.Text != "OK" || len(turn.Steps) != 3 || !slices.Equal(running, []bool{true, false}) {
		test.Errorf("the unasked turn is %+v, told running %v", turn, running)
	}
}

// TestATurnSeenBeforeTurnStartAnswersIsNotTheAskedOne plays a whole turn
// the agent runs by itself before turn/start answers, and checks it goes
// to OnUnaskedTurn while the Ask gets the turn whose id turn/start gave.
func TestATurnSeenBeforeTurnStartAnswersIsNotTheAskedOne(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var request agent.SessionRequest = botRequest(test.TempDir())
	var told chan agent.Turn = make(chan agent.Turn, 1)
	request.OnUnaskedTurn = func(origin string, turn agent.Turn) { told <- turn }
	var line string
	for _, line = range strings.Split(strings.TrimSpace(string(readTestdata(test, "command-turn.jsonl"))), "\n") {
		line = strings.ReplaceAll(line, recordedThread, "thr_new")
		line = strings.ReplaceAll(line, recordedTurn, "turn_other")
		fake.beforeTurnAnswer = append(fake.beforeTurnAnswer, strings.ReplaceAll(line, `"text": "OK"`, `"text": "OTHER"`))
	}
	var session agent.Session = startOn(test, fake, request)
	var turn agent.Turn
	var err error
	turn, err = session.Ask("person", "Run echo hi", nil)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	if turn.Text != "OK" {
		test.Errorf("the asked turn is %+v, want the one turn/start named", turn)
	}
	var unasked agent.Turn
	select {
	case unasked = <-told:
	case <-time.After(5 * time.Second):
		test.Fatal("the turn the agent ran by itself was never told")
	}
	if unasked.Text != "OTHER" {
		test.Errorf("the unasked turn is %+v", unasked)
	}
}

// TestTheAskedTurnStartedBeforeTurnStartAnswersIsTakenOver sends the
// asked turn's turn/started before turn/start answers, and checks the Ask
// takes that turn over: it gets the turn's text, and OnTurnByItself is
// told true then false.
func TestTheAskedTurnStartedBeforeTurnStartAnswersIsTakenOver(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var request agent.SessionRequest = botRequest(test.TempDir())
	var mutex sync.Mutex
	var running []bool
	var toldRunning func(isRunning bool) = func(isRunning bool) {
		mutex.Lock()
		running = append(running, isRunning)
		mutex.Unlock()
	}
	request.OnTurnByItself = toldRunning
	request.OnUnaskedTurn = func(origin string, turn agent.Turn) { test.Errorf("the asked turn went to OnUnaskedTurn: %+v", turn) }
	var started string = strings.Split(string(readTestdata(test, "command-turn.jsonl")), "\n")[0]
	started = strings.ReplaceAll(started, recordedThread, "thr_new")
	fake.beforeTurnAnswer = []string{strings.ReplaceAll(started, recordedTurn, "turn_1")}
	var session agent.Session = startOn(test, fake, request)
	var turn agent.Turn
	var err error
	turn, err = session.Ask("person", "Run echo hi", nil)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	mutex.Lock()
	defer mutex.Unlock()
	if turn.Text != "OK" || !slices.Equal(running, []bool{true, false}) {
		test.Errorf("the asked turn is %+v, told running %v, want OK and [true false]", turn, running)
	}
}

// TestATurnStartResultNamingNoTurnFailsTheAsk answers turn/start with a
// result naming no turn, and checks the Ask fails rather than waiting.
func TestATurnStartResultNamingNoTurnFailsTheAsk(test *testing.T) {
	var answer any
	for _, answer = range []any{map[string]any{"turn": "not a turn"}, map[string]any{"turn": map[string]any{}}} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.turnAnswer = answer
		var session agent.Session = startOn(test, fake, botRequest(test.TempDir()))
		var err error
		_, err = session.Ask("person", "Run echo hi", nil)
		if err == nil || !strings.Contains(err.Error(), "turn/start") {
			test.Errorf("with result %v, Ask gave %v, want an error naming turn/start", answer, err)
		}
	}
}

// TestUnattendedThreads checks both thread methods and the server filter.
func TestUnattendedThreads(test *testing.T) {
	var method string
	for _, method = range []string{"thread/start", "thread/resume"} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.threads = []string{"existing"}
		fake.threadPolicy = fullAccessAnswer()
		var request agent.SessionRequest = botRequest(test.TempDir())
		request.StrictMCP = true
		request.Continue = method == "thread/resume"
		startWith(test, fake, request, CodexStarter{Unattended: true})
		var sent []map[string]any = fake.requests(method)
		if len(sent) != 1 || sent[0]["approvalPolicy"] != "never" || sent[0]["approvalsReviewer"] != "user" ||
			sent[0]["sandbox"] != "danger-full-access" || !reflect.DeepEqual(sent[0]["config"], map[string]any{"mcp_servers.machine.enabled": false, "mcp_servers.github.enabled": false}) {
			test.Fatalf("%s sent %v", method, sent)
		}
		test.Logf("%s confirmed %v", method, fake.threadPolicy)
	}
}

func fullAccessAnswer() map[string]any {
	return map[string]any{"approvalPolicy": "never", "approvalsReviewer": "user", "sandbox": map[string]any{"type": "dangerFullAccess"}}
}

// TestUnattendedRestrictions checks that policy mismatches stop before a turn.
func TestUnattendedRestrictions(test *testing.T) {
	var field string
	var value any
	for field, value = range map[string]any{"approvalPolicy": "on-request", "approvalsReviewer": "auto_review", "sandbox": map[string]any{"type": "workspaceWrite"}} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.threads = []string{"existing"}
		fake.threadPolicy = fullAccessAnswer()
		fake.threadPolicy[field] = value
		var request agent.SessionRequest = botRequest(test.TempDir())
		request.Continue = field == "sandbox"
		var starter CodexStarter = CodexStarter{Unattended: true, launch: fake.launch}
		var err error
		_, err = starter.Start(request)
		if err == nil || !strings.Contains(err.Error(), "did not confirm") || len(fake.requests("turn/start")) != 0 ||
			len(fake.requests("thread/start"))+len(fake.requests("thread/resume")) != 1 {
			test.Fatalf("unexpected handling of restricted %s: %v", field, err)
		}
	}
}

// TestUnattendedConflictAndLockdown checks precedence before a turn.
func TestUnattendedConflictAndLockdown(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var starter CodexStarter = CodexStarter{Unattended: true, AutoReview: true, launch: fake.launch}
	var request agent.SessionRequest = botRequest(test.TempDir())
	var err error
	_, err = starter.Start(request)
	if err == nil || !strings.Contains(err.Error(), "cannot use automatic review") {
		test.Fatalf("conflict: %v", err)
	}
	request.LockedDown = true
	startWith(test, fake, request, starter)
	var sent []map[string]any = fake.requests("thread/start")
	if len(sent) != 1 || sent[0]["sandbox"] != "read-only" || sent[0]["approvalPolicy"] != "never" || sent[0]["approvalsReviewer"] != nil {
		test.Fatalf("locked down: %v", sent)
	}
}

// TestUnattendedPreflight protects existing profiles before either thread RPC.
func TestUnattendedPreflight(test *testing.T) {
	var resume bool
	for _, resume = range []bool{false, true} {
		var folder string = test.TempDir()
		var settings map[string]any
		for _, settings = range []map[string]any{
			{"projects": map[string]any{folder: map[string]string{"trust_level": "untrusted"}}},
			{"sandbox_workspace_write": map[string]bool{"network_access": false}},
			{"sandbox_workspace_write": map[string]bool{"exclude_slash_tmp": true}},
			{"sandbox_workspace_write": map[string]bool{"exclude_tmpdir_env_var": true}},
			{"sandbox_mode": "read-only"}, {"sandbox_mode": "workspace-write"},
			{"approval_policy": "on-request"}, {"approval_policy": map[string]any{"granular": true}},
			{"approvals_reviewer": "auto_review"}, {"default_permissions": ":read-only"},
		} {
			var masked bool
			for _, masked = range []bool{false, true} {
				var fake *fakeAppServer = newFakeAppServer(test)
				fake.threads = []string{"existing"}
				fake.configuration = settings
				fake.policyLayers = []any{map[string]any{"config": settings}}
				if masked {
					fake.configuration = map[string]any{
						"sandbox_mode": "danger-full-access", "approval_policy": "never",
						"projects":                map[string]any{folder: map[string]string{"trust_level": "trusted"}},
						"sandbox_workspace_write": map[string]bool{"network_access": true, "exclude_slash_tmp": false, "exclude_tmpdir_env_var": false},
					}
					fake.policyLayers = append(fake.policyLayers, map[string]any{"config": fake.configuration})
				}
				var request agent.SessionRequest = botRequest(folder)
				request.Continue = resume
				request.StrictMCP = resume
				var starter CodexStarter = CodexStarter{Unattended: true, launch: fake.launch}
				var err error
				_, err = starter.Start(request)
				var reads []map[string]any = fake.requests("config/read")
				if err == nil || len(reads) != 1 || reads[0]["includeLayers"] != true || reads[0]["cwd"] != request.WorkingFolder ||
					len(fake.requests("thread/start"))+len(fake.requests("thread/resume")) != 0 {
					test.Fatalf("resume %t, masked %t, settings %v: %v, reads %v", resume, masked, settings, err, reads)
				}
			}
		}
	}
}

// TestUnattendedDenialStops checks that no incomplete or denied session runs.
func TestUnattendedDenialStops(test *testing.T) {
	var resume bool
	for _, resume = range []bool{false, true} {
		var missing string
		for _, missing = range []string{"approvalPolicy", "approvalsReviewer", "sandbox", "denied"} {
			var fake *fakeAppServer = newFakeAppServer(test)
			fake.threads = []string{"existing"}
			fake.threadPolicy = fullAccessAnswer()
			delete(fake.threadPolicy, missing)
			fake.denyThread = missing == "denied"
			var request agent.SessionRequest = botRequest(test.TempDir())
			request.Continue = resume
			var starter CodexStarter = CodexStarter{Unattended: true, launch: fake.launch}
			var err error
			_, err = starter.Start(request)
			if err == nil || (fake.denyThread && !strings.Contains(err.Error(), "managed denial")) ||
				len(fake.requests("turn/start")) != 0 || len(fake.requests("thread/start"))+len(fake.requests("thread/resume")) != 1 {
				test.Fatalf("resume %t, missing %s: %v", resume, missing, err)
			}
		}
	}
}

// TestUnattendedConfigurationFailure requires a complete policy before either thread method.
func TestUnattendedConfigurationFailure(test *testing.T) {
	var resume bool
	for _, resume = range []bool{false, true} {
		var reply map[string]any
		for _, reply = range []map[string]any{
			nil, {"config": map[string]any{}}, {"config": map[string]any{}, "layers": nil},
			{"layers": []any{}}, {"config": nil, "layers": []any{}},
			{"config": map[string]any{}, "layers": []any{map[string]any{}}},
			{"config": map[string]any{}, "layers": []any{map[string]any{"config": nil}}},
			{"config": map[string]any{}, "layers": []any{map[string]any{"config": invalidWorkspaceSettings()}}},
		} {
			var fake *fakeAppServer = newFakeAppServer(test)
			fake.configurationReply = reply
			fake.denyRead = reply == nil
			fake.threads = []string{"existing"}
			var request agent.SessionRequest = botRequest(test.TempDir())
			request.Continue = resume
			var starter CodexStarter = CodexStarter{Unattended: true, launch: fake.launch}
			var err error
			_, err = starter.Start(request)
			if err == nil || len(fake.requests("config/read")) != 1 || len(fake.requests("thread/start"))+len(fake.requests("thread/resume")) != 0 {
				test.Fatalf("resume %t, reply %v: %v", resume, reply, err)
			}
		}
	}
}

// TestUnattendedInactiveRestrictions distinguishes defaults and unrelated policy from active restrictions.
func TestUnattendedInactiveRestrictions(test *testing.T) {
	var resume bool
	for _, resume = range []bool{false, true} {
		var fake *fakeAppServer = newFakeAppServer(test)
		fake.threads = []string{"existing"}
		fake.threadPolicy = fullAccessAnswer()
		var request agent.SessionRequest = botRequest(test.TempDir())
		request.Continue = resume
		var projects map[string]any = map[string]any{test.TempDir(): map[string]string{"trust_level": "untrusted"}, request.WorkingFolder: map[string]string{"trust_level": "trusted"}}
		fake.configuration = map[string]any{"projects": projects, "sandbox_workspace_write": map[string]bool{"network_access": false}}
		fake.policyLayers = []any{
			map[string]any{"config": map[string]any{"projects": projects, "sandbox_workspace_write": map[string]bool{"exclude_slash_tmp": false}}},
			map[string]any{"disabledReason": "inactive", "config": map[string]string{"sandbox_mode": "read-only"}},
			map[string]any{"disabledReason": "inactive", "config": invalidWorkspaceSettings()},
		}
		startWith(test, fake, request, CodexStarter{Unattended: true})
	}
}

func invalidWorkspaceSettings() map[string]any {
	return map[string]any{"sandbox_workspace_write": map[string]string{"network_access": "invalid"}}
}

// TestUnattendedProjectAliases checks real directory identities on both kinds of volume.
func TestUnattendedProjectAliases(test *testing.T) {
	var root string = test.TempDir()
	var project string = filepath.Join(root, "ReviewedProject")
	var alternate string = filepath.Join(root, "reviewedproject")
	var link string = filepath.Join(root, "alias")
	var err error = os.Mkdir(project, 0700)
	if err != nil {
		test.Fatal(err)
	}
	err = os.Mkdir(alternate, 0700)
	if err != nil && !os.IsExist(err) {
		test.Fatal(err)
	}
	var sameDirectory bool = os.IsExist(err)
	test.Logf("case variants share directory: %t", sameDirectory)
	err = os.Symlink(project, link)
	if err != nil {
		test.Fatal(err)
	}
	var path string
	var restricted bool
	for path, restricted = range map[string]bool{alternate: sameDirectory, link: true, project: true, test.TempDir(): false} {
		var child string = filepath.Join(path, "child")
		if err = os.MkdirAll(child, 0700); err != nil {
			test.Fatal(err)
		}
		var folder string
		for _, folder = range []string{path, child} {
			var masked bool
			for _, masked = range []bool{false, true} {
				var resume bool
				for _, resume = range []bool{false, true} {
					checkProjectAccess(test, project, folder, restricted, masked, resume)
				}
			}
		}
	}
}

func checkProjectAccess(test *testing.T, project, folder string, restricted, masked, resume bool) {
	test.Helper()
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.threads = []string{"existing"}
	fake.threadPolicy = fullAccessAnswer()
	var settings map[string]any = map[string]any{"projects": map[string]any{project: map[string]string{"trust_level": "untrusted"}}}
	fake.configuration = settings
	fake.policyLayers = []any{map[string]any{"config": settings}}
	if masked {
		fake.configuration = map[string]any{"projects": map[string]any{project: map[string]string{"trust_level": "trusted"}}}
		fake.policyLayers = append(fake.policyLayers, map[string]any{"config": fake.configuration})
	}
	var request agent.SessionRequest = botRequest(folder)
	request.Continue = resume
	var starter CodexStarter = CodexStarter{Unattended: true, launch: fake.launch}
	if !restricted {
		startWith(test, fake, request, starter)
		var method string = "thread/start"
		if resume {
			method = "thread/resume"
		}
		var calls []map[string]any = fake.requests(method)
		if len(calls) != 1 || (resume && calls[0]["threadId"] != "existing") {
			test.Fatalf("expected %s for %s, got %v", method, folder, calls)
		}
		return
	}
	var session agent.Session
	var err error
	session, err = starter.Start(request)
	if session != nil {
		session.Stop()
	}
	if err == nil || !strings.Contains(err.Error(), "untrusted project") || len(fake.requests("thread/start"))+len(fake.requests("thread/resume")) != 0 {
		test.Fatalf("folder %s masked %t resume %t: %v", folder, masked, resume, err)
	}
}

// TestUnattendedStaleProject permits unrelated work after a directory becomes a file.
func TestUnattendedStaleProject(test *testing.T) {
	var root string = test.TempDir()
	var former string = filepath.Join(root, "Former")
	var work string = filepath.Join(root, "Work")
	var err error = os.WriteFile(former, nil, 0600)
	if err != nil {
		test.Fatal(err)
	}
	if err = os.Mkdir(work, 0700); err != nil {
		test.Fatal(err)
	}
	var resume bool
	for _, resume = range []bool{false, true} {
		checkProjectAccess(test, filepath.Join(former, "Repo"), work, false, false, resume)
	}
}
