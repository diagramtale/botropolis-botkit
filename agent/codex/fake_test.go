// A fake `codex app-server` in the test's own process: it records every
// request and notification the session sends, answers each as Codex
// 0.156.1 does (its account and model calls as 0.172.0 does), and plays a
// turn's notifications as recorded in testdata.

package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordedThread and recordedTurn are the ids the recorded turn carries.
const (
	recordedThread string = "01a27bff-85e9-76e0-98be-d219d1bdeca6"
	recordedTurn   string = "01a27bff-87b8-7082-8816-f6e1ec81b487"
)

// receivedMessage is one message the session sent the fake.
type receivedMessage struct {
	Identifier *json.RawMessage `json:"id"`
	Method     string           `json:"method"`
	Parameters json.RawMessage  `json:"params"`
	Result     json.RawMessage  `json:"result"`
	Error      *rpcError        `json:"error"`
}

// fakeAppServer is the fake.
type fakeAppServer struct {
	test *testing.T
	// mutex guards everything below it.
	mutex    sync.Mutex
	command  *exec.Cmd
	received []receivedMessage
	// threads are the folder's threads thread/list answers, newest first.
	threads []string
	// turnLines are the notifications a turn plays, the recorded ids in
	// them replaced by the turn's own; nil plays the recorded turn.
	turnLines []string
	// holdTurns keeps a turn running until the test ends it.
	holdTurns bool
	// beforeTurnAnswer are lines sent before turn/start is answered.
	beforeTurnAnswer []string
	// turnAnswer, when not nil, is turn/start's result in place of the
	// turn it starts.
	turnAnswer any
	turns      int
	current    string
	thread     string
	output     *io.PipeWriter
	exited     chan struct{}
	stopOnce   sync.Once
	// failStart makes thread/start fail.
	failStart         bool
	dropResume        bool
	exitOnModels      bool
	stallModels       bool
	failNextModelPage bool
	failWriteMethod   string
	resumeFailure     string
	resumeAnswer      map[string]any
	// threadPolicy supplies the effective policy reported by the server.
	threadPolicy       map[string]any
	configuration      map[string]any
	policyLayers       []any
	configurationReply map[string]any
	denyRead           bool
	unansweredRead     chan struct{}
	denyThread         bool
	// account is account/read's account, nil when signed out.
	account map[string]any
	// models are model/list's models, two to a page; nil answers none.
	models []map[string]any
	// failModels makes model/list fail.
	failModels bool
	// failInitialize makes initialize fail.
	failInitialize bool
	// completeAtOnce sends a sign-in's account/login/completed straight
	// after account/login/start's answer.
	completeAtOnce bool
	// noAddress answers a sign-in with its id and no address to show.
	noAddress bool
}

// newFakeAppServer is a fake whose turns play the recorded turn.
func newFakeAppServer(test *testing.T) *fakeAppServer {
	return &fakeAppServer{test: test, exited: make(chan struct{})}
}

// readTestdata is a file of testdata.
func readTestdata(test *testing.T, name string) []byte {
	var content []byte
	var err error
	content, err = os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		test.Fatalf("reading testdata/%s: %v", name, err)
	}
	return content
}

// launch stands for starting the app-server: it keeps the command and
// serves the session over pipes.
func (fake *fakeAppServer) launch(command *exec.Cmd) (launchedServer, error) {
	var fromSession *io.PipeReader
	var toFake *io.PipeWriter
	fromSession, toFake = io.Pipe()
	var fromFake *io.PipeReader
	var toSession *io.PipeWriter
	fromFake, toSession = io.Pipe()
	fake.mutex.Lock()
	fake.command = command
	fake.output = toSession
	fake.mutex.Unlock()
	var serve func() = func() {
		fake.serve(fromSession)
	}
	go serve()
	var input io.WriteCloser = toFake
	if fake.failWriteMethod != "" {
		input = failedRequestWriter{WriteCloser: toFake, method: fake.failWriteMethod}
	}
	return launchedServer{input: input, output: fromFake, process: fake}, nil
}

type failedRequestWriter struct {
	io.WriteCloser
	method string
}

// Write fails only the selected RPC and forwards every other message.
func (writer failedRequestWriter) Write(line []byte) (int, error) {
	var request receivedMessage
	if json.Unmarshal(line, &request) == nil && request.Method == writer.method {
		return 0, io.ErrClosedPipe
	}
	return writer.WriteCloser.Write(line)
}

// Exited is closed once the fake was stopped.
func (fake *fakeAppServer) Exited() <-chan struct{} { return fake.exited }

// Stop ends the fake.
func (fake *fakeAppServer) Stop(grace time.Duration) {
	var stop func() = func() {
		close(fake.exited)
		fake.mutex.Lock()
		var output *io.PipeWriter = fake.output
		fake.mutex.Unlock()
		_ = output.Close()
	}
	fake.stopOnce.Do(stop)
}

// Wait waits for the fake to be stopped.
func (fake *fakeAppServer) Wait() error {
	<-fake.exited
	return nil
}

// wasStopped reports whether the session stopped the fake.
func (fake *fakeAppServer) wasStopped() bool {
	select {
	case <-fake.exited:
		return true
	default:
		return false
	}
}

// send writes one line to the session.
func (fake *fakeAppServer) send(line string) {
	fake.mutex.Lock()
	var output *io.PipeWriter = fake.output
	fake.mutex.Unlock()
	_, _ = io.WriteString(output, line+"\n")
}

// sendJSON writes value as one line to the session.
func (fake *fakeAppServer) sendJSON(value any) {
	var line []byte
	var err error
	line, err = json.Marshal(value)
	if err != nil {
		fake.test.Errorf("the fake encoding a line: %v", err)
		return
	}
	fake.send(string(line))
}

// serve reads the session's lines and answers each request.
func (fake *fakeAppServer) serve(input io.Reader) {
	var scanner *bufio.Scanner = bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for scanner.Scan() {
		var received receivedMessage
		if json.Unmarshal(scanner.Bytes(), &received) != nil {
			fake.test.Errorf("the fake read an unreadable line: %s", scanner.Text())
			continue
		}
		fake.mutex.Lock()
		fake.received = append(fake.received, received)
		fake.mutex.Unlock()
		if received.Method != "" && received.Identifier != nil {
			fake.answer(received)
		}
	}
}

// answer answers one request as Codex does.
func (fake *fakeAppServer) answer(request receivedMessage) {
	var parameters map[string]any
	_ = json.Unmarshal(request.Parameters, &parameters)
	var result any = map[string]any{}
	var after func()
	switch request.Method {
	case "initialize":
		fake.mutex.Lock()
		var refused bool = fake.failInitialize
		fake.mutex.Unlock()
		if refused {
			fake.sendJSON(map[string]any{"id": request.Identifier, "error": map[string]any{"code": -32000, "message": "bad config.toml"}})
			return
		}
		result = map[string]any{"userAgent": "fake", "platformOs": "linux"}
	case "thread/list":
		fake.mutex.Lock()
		var data []map[string]any = []map[string]any{}
		var thread string
		for _, thread = range fake.threads {
			data = append(data, map[string]any{"id": thread})
		}
		fake.mutex.Unlock()
		result = map[string]any{"data": data, "nextCursor": nil}
	case "thread/start":
		fake.mutex.Lock()
		var failing bool = fake.failStart
		fake.thread = "thr_new"
		fake.mutex.Unlock()
		if failing {
			fake.sendJSON(map[string]any{"id": request.Identifier, "error": map[string]any{"code": -32000, "message": "not signed in"}})
			return
		}
		result = map[string]any{"thread": map[string]any{"id": "thr_new"}, "model": "gpt-fake"}
	case "thread/resume":
		if fake.dropResume {
			_ = fake.output.Close()
			return
		}
		if fake.resumeFailure != "" {
			fake.sendJSON(map[string]any{"id": request.Identifier, "error": map[string]any{"code": -32602, "message": fake.resumeFailure}})
			return
		}
		var resumed string
		resumed, _ = parameters["threadId"].(string)
		fake.mutex.Lock()
		fake.thread = resumed
		fake.mutex.Unlock()
		result = map[string]any{"thread": map[string]any{"id": resumed}, "model": "gpt-fake"}
		if fake.resumeAnswer != nil {
			result = fake.resumeAnswer
		}
	case "turn/start":
		fake.mutex.Lock()
		fake.turns++
		fake.current = fmt.Sprintf("turn_%d", fake.turns)
		var turn string = fake.current
		var held bool = fake.holdTurns
		var early []string = fake.beforeTurnAnswer
		var answer any = fake.turnAnswer
		fake.mutex.Unlock()
		var line string
		for _, line = range early {
			fake.send(line)
		}
		result = map[string]any{"turn": map[string]any{"id": turn, "status": "inProgress", "items": []any{}}}
		if answer != nil {
			result = answer
			held = true
		}
		if !held {
			after = fake.playTurn
		}
	case "turn/interrupt":
		after = fake.interruptTurn
	case "thread/compact/start":
		var compacted func() = func() {
			fake.mutex.Lock()
			var thread string = fake.thread
			fake.mutex.Unlock()
			fake.sendJSON(map[string]any{"method": "thread/compacted", "params": map[string]any{"threadId": thread, "turnId": "turn_compact"}})
		}
		after = compacted
	case "account/rateLimits/read":
		result = json.RawMessage(readTestdata(fake.test, "rate-limits.json"))
	case "mcpServerStatus/list":
		result = map[string]any{"data": []map[string]any{
			{"name": "codex_apps", "authStatus": "unsupported", "runtimeStatus": "connected", "tools": map[string]any{"a": map[string]any{}}},
			{"name": "botropolis", "authStatus": "unsupported", "runtimeStatus": "connected",
				"tools": map[string]any{"send": map[string]any{}, "history": map[string]any{}}},
			{"name": "figma", "authStatus": "notLoggedIn", "runtimeStatus": "authenticationRequired", "tools": map[string]any{}},
			{"name": "broken", "authStatus": "unsupported", "runtimeStatus": "failed", "tools": map[string]any{}, "toolsError": "exited"},
		}, "nextCursor": nil}
	case "config/read":
		if fake.unansweredRead != nil {
			close(fake.unansweredRead)
			return
		}
		if fake.denyRead {
			fake.sendJSON(map[string]any{"id": request.Identifier, "error": map[string]any{"code": -32000, "message": "read denied"}})
			return
		}
		if fake.configurationReply != nil {
			result = fake.configurationReply
			break
		}
		var settings map[string]any = map[string]any{"mcp_servers": map[string]any{
			"botropolis": map[string]any{"command": "/opt/bot/tools"},
			"github":     map[string]any{"url": "https://example.com/mcp"},
			"machine":    map[string]any{"command": "/usr/local/bin/machine-server"},
		}}
		if fake.configuration != nil {
			settings = fake.configuration
		}
		var layers []any = fake.policyLayers
		if layers == nil {
			layers = []any{}
		}
		result = map[string]any{"config": settings, "layers": layers}
	case "account/read":
		fake.mutex.Lock()
		result = map[string]any{"account": fake.account, "requiresOpenaiAuth": true}
		fake.mutex.Unlock()
	case "account/login/start":
		fake.mutex.Lock()
		var atOnce bool = fake.completeAtOnce
		var bare bool = fake.noAddress
		fake.mutex.Unlock()
		var started string
		switch parameters["type"] {
		case "chatgptDeviceCode":
			started = "login_device"
			result = map[string]any{"type": "chatgptDeviceCode", "loginId": started,
				"verificationUrl": "https://auth.example/codex/device", "userCode": "ABCD-1234"}
		case "chatgpt":
			started = "login_browser"
			result = map[string]any{"type": "chatgpt", "loginId": started, "authUrl": "https://auth.example/oauth/authorize"}
		case "apiKey":
			// Codex 0.172.0 completes a key's sign-in naming none.
			result = map[string]any{"type": "apiKey"}
			var keyed func() = func() {
				fake.sendJSON(map[string]any{"method": "account/login/completed", "params": map[string]any{"loginId": nil, "success": true, "error": nil}})
			}
			after = keyed
		}
		if bare && started != "" {
			result = map[string]any{"type": parameters["type"], "loginId": started}
		}
		if atOnce && started != "" {
			var completed func() = func() {
				fake.completeLogin(started, "")
			}
			after = completed
		}
	case "account/login/cancel":
		var cancelled string
		cancelled, _ = parameters["loginId"].(string)
		var ended func() = func() {
			fake.completeLogin(cancelled, "Login was cancelled")
		}
		after = ended
	case "model/list":
		if fake.stallModels {
			return
		}
		if fake.exitOnModels {
			fake.Stop(0)
			return
		}
		fake.mutex.Lock()
		var models []map[string]any = fake.models
		var failing bool = fake.failModels || fake.failNextModelPage && parameters["cursor"] != nil
		fake.mutex.Unlock()
		if failing {
			fake.sendJSON(map[string]any{"id": request.Identifier, "error": map[string]any{"code": -32000, "message": "no catalog"}})
			return
		}
		result = fake.modelPage(models, parameters["cursor"])
	case "mcpServer/oauth/login":
		result = map[string]any{"authorizationUrl": "https://auth.example/authorize?state=fake"}
	}
	if request.Method == "thread/start" || request.Method == "thread/resume" {
		if fake.denyThread {
			fake.sendJSON(map[string]any{"id": request.Identifier, "error": map[string]any{"code": -32000, "message": "managed denial"}})
			return
		}
		var key string
		var value any
		for key, value = range fake.threadPolicy {
			result.(map[string]any)[key] = value
		}
	}
	fake.sendJSON(map[string]any{"id": request.Identifier, "result": result})
	if after != nil {
		after()
	}
}

// playTurn sends the running turn's notifications.
func (fake *fakeAppServer) playTurn() {
	fake.mutex.Lock()
	var lines []string = fake.turnLines
	var thread string = fake.thread
	var turn string = fake.current
	fake.mutex.Unlock()
	if lines == nil {
		lines = strings.Split(strings.TrimSpace(string(readTestdata(fake.test, "command-turn.jsonl"))), "\n")
	}
	var line string
	for _, line = range lines {
		line = strings.ReplaceAll(line, recordedThread, thread)
		fake.send(strings.ReplaceAll(line, recordedTurn, turn))
	}
}

// interruptTurn ends the running turn interrupted.
func (fake *fakeAppServer) interruptTurn() {
	fake.mutex.Lock()
	var thread string = fake.thread
	var turn string = fake.current
	fake.mutex.Unlock()
	fake.sendJSON(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": thread,
		"turn": map[string]any{"id": turn, "status": "interrupted", "items": []any{}, "error": nil}}})
}

// requests are the requests the session sent of method, their parameters
// in order.
func (fake *fakeAppServer) requests(method string) []map[string]any {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	var found []map[string]any
	var received receivedMessage
	for _, received = range fake.received {
		if received.Method == method {
			var parameters map[string]any = map[string]any{}
			_ = json.Unmarshal(received.Parameters, &parameters)
			found = append(found, parameters)
		}
	}
	return found
}

// answerTo is the session's answer to the request the fake made under
// identifier, waiting a while for it.
func (fake *fakeAppServer) answerTo(identifier string) (receivedMessage, bool) {
	var deadline time.Time = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		fake.mutex.Lock()
		var received receivedMessage
		for _, received = range fake.received {
			if received.Method == "" && received.Identifier != nil && string(*received.Identifier) == `"`+identifier+`"` {
				fake.mutex.Unlock()
				return received, true
			}
		}
		fake.mutex.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	return receivedMessage{}, false
}

// launchedArguments are the command's arguments after its program.
func (fake *fakeAppServer) launchedArguments() []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.command.Args[1:]
}

// modelPage is model/list's page at cursor, two models to a page, its
// cursor naming where the next begins.
func (fake *fakeAppServer) modelPage(models []map[string]any, cursor any) map[string]any {
	var start int
	var named string
	var isString bool
	named, isString = cursor.(string)
	if isString {
		_, _ = fmt.Sscanf(named, "from-%d", &start)
	}
	var end int = min(start+2, len(models))
	var page []map[string]any = []map[string]any{}
	if start < end {
		page = models[start:end]
	}
	var next any
	if end < len(models) {
		next = fmt.Sprintf("from-%d", end)
	}
	return map[string]any{"data": page, "nextCursor": next}
}

// completeLogin sends account/login/completed for the sign-in identifier
// names: a success, or a failure with reason.
func (fake *fakeAppServer) completeLogin(identifier string, reason string) {
	var parameters map[string]any = map[string]any{"loginId": identifier, "success": reason == "", "error": nil}
	if reason != "" {
		parameters["error"] = reason
	}
	fake.sendJSON(map[string]any{"method": "account/login/completed", "params": parameters})
}

// codexModel is a model as model/list gives it.
func codexModel(identifier string, isDefault bool, defaultEffort string, efforts ...string) map[string]any {
	var supported []map[string]any = []map[string]any{}
	var effort string
	for _, effort = range efforts {
		supported = append(supported, map[string]any{"reasoningEffort": effort, "description": effort})
	}
	return map[string]any{"id": identifier, "model": identifier, "displayName": strings.ToUpper(identifier),
		"isDefault": isDefault, "hidden": false, "defaultReasoningEffort": defaultEffort,
		"supportedReasoningEfforts": supported, "description": ""}
}
