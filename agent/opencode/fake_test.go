// A fake OpenCode HTTP server for this package's tests: the API surface
// devteam uses, behind the password the server was started with, never a
// mock of the client this package owns (BotDevTeam's docs/opencode-harness-design.md
// §How it works).

package opencode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOpenCode is one fake server, with what the test asked of it and what
// it was told.
type fakeOpenCode struct {
	test    *testing.T
	mutex   sync.Mutex
	process *fakeProcess

	command  *exec.Cmd
	password string
	refused  int

	store             *fakeSessionStore
	sessionIdentifier string
	scripts           [][]byte
	next              int

	subscribers map[chan []byte]struct{}

	created     createSessionRequest
	createdOnce bool
	prompts     []string
	prompted    []string
	context     []json.RawMessage
	interrupted bool
	switched    []fakeModelSwitch
	listFails   bool
	switchFails bool

	compactions    []fakeCompaction
	compactHeld    bool
	compactFails   bool
	compactFailure string
	steers         []fakeSteer
	steersHeld     bool
	steerResponses chan struct{}
	cancelled      []string
}

// fakeCompaction is one compaction a session was asked for.
type fakeCompaction struct {
	SessionIdentifier string
	Identifier        string
}

// fakeSteer is one message steered into a session, as the fake was told.
type fakeSteer struct {
	SessionIdentifier string
	Identifier        string
	Text              string
	Delivery          string
}

// newFakeOpenCode is a fake server whose session is sessionIdentifier, and whose
// prompts are answered with scripts, one per prompt in order.
func newFakeOpenCode(test *testing.T, sessionIdentifier string, scripts ...[]byte) *fakeOpenCode {
	return &fakeOpenCode{
		test:              test,
		store:             newFakeSessionStore(),
		sessionIdentifier: sessionIdentifier,
		scripts:           scripts,
		subscribers:       map[chan []byte]struct{}{},
	}
}

// newFakeOpenCodeWithStore is a fake server keeping its sessions in store,
// shared with the fakes of the same bot's other server starts, as the real
// server's data folder is across a restart.
func newFakeOpenCodeWithStore(test *testing.T, store *fakeSessionStore, sessionIdentifier string, scripts ...[]byte) *fakeOpenCode {
	var fake *fakeOpenCode = newFakeOpenCode(test, sessionIdentifier, scripts...)
	fake.store = store
	return fake
}

// fakeSessionStore is the sessions one fake data folder keeps, in the order
// they were created.
type fakeSessionStore struct {
	mutex    sync.Mutex
	sessions []fakeStoredSession
}

// fakeStoredSession is one session the fake data folder keeps.
type fakeStoredSession struct {
	Identifier       string
	Directory        string
	ParentIdentifier string
	Archived         bool
	Model            *modelReference
}

// fakeModelSwitch is one model a session was switched to, and the session it
// was switched on.
type fakeModelSwitch struct {
	SessionIdentifier string
	Model             modelReference
}

// newFakeSessionStore is an empty data folder.
func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{}
}

// add records session as the newest.
func (store *fakeSessionStore) add(session fakeStoredSession) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.sessions = append(store.sessions, session)
}

// fakeListing is what a session listing asks for, as the API's query names
// it.
type fakeListing struct {
	directory   string
	newestFirst bool
	limit       int
	rootsOnly   bool
	unarchived  bool
}

// list returns the sessions the listing asks for, in its order.
func (store *fakeSessionStore) list(listing fakeListing) []fakeStoredSession {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	var found []fakeStoredSession = make([]fakeStoredSession, 0, listing.limit)
	var step int
	for step = 0; step < len(store.sessions) && len(found) < listing.limit; step++ {
		var index int = step
		if listing.newestFirst {
			index = len(store.sessions) - 1 - step
		}
		var session fakeStoredSession = store.sessions[index]
		if session.Directory != listing.directory ||
			(listing.rootsOnly && session.ParentIdentifier != "") ||
			(listing.unarchived && session.Archived) {
			continue
		}
		found = append(found, session)
	}
	return found
}

// launch starts the fake server on the port the command names, standing in
// for `opencode serve`.
func (fake *fakeOpenCode) launch(command *exec.Cmd, baseAddress string) (launchedServer, error) {
	var port string = argumentValue(command.Args, "--port")
	if port == "" {
		return launchedServer{}, errors.New("the server command names no port")
	}
	var listener net.Listener
	var err error
	listener, err = net.Listen("tcp", serverHostname+":"+port)
	if err != nil {
		return launchedServer{}, err
	}
	fake.mutex.Lock()
	fake.command = command
	fake.password = environmentVariables(command.Env)[passwordVariable]
	fake.mutex.Unlock()
	var server *httptest.Server = httptest.NewUnstartedServer(http.HandlerFunc(fake.serve))
	server.Listener = listener
	server.Start()
	var process *fakeProcess = &fakeProcess{server: server, exited: make(chan struct{})}
	fake.mutex.Lock()
	fake.process = process
	fake.mutex.Unlock()
	var stopAtTheEnd func() = func() { process.Stop(0) }
	fake.test.Cleanup(stopAtTheEnd)
	return launchedServer{process: process, baseAddress: "http://" + listener.Addr().String()}, nil
}

// fakeProcess is the server process a fake launch reports: Stop closes the
// fake server.
type fakeProcess struct {
	server  *httptest.Server
	exited  chan struct{}
	once    sync.Once
	mutex   sync.Mutex
	stopped bool
}

// Exited is closed once the fake server has stopped.
func (process *fakeProcess) Exited() <-chan struct{} {
	return process.exited
}

// Wait waits for the fake server to stop, and reports no failure.
func (process *fakeProcess) Wait() error {
	<-process.exited
	return nil
}

// Stop stops the fake server.
func (process *fakeProcess) Stop(grace time.Duration) {
	var stop func() = func() {
		process.mutex.Lock()
		process.stopped = true
		process.mutex.Unlock()
		process.server.Close()
		close(process.exited)
	}
	process.once.Do(stop)
}

// wasStopped reports whether the fake server was stopped.
func (process *fakeProcess) wasStopped() bool {
	process.mutex.Lock()
	defer process.mutex.Unlock()
	return process.stopped
}

// serve answers the requests a harness makes, refusing any without
// the server's password.
func (fake *fakeOpenCode) serve(writer http.ResponseWriter, request *http.Request) {
	if !fake.authorized(request) {
		fake.mutex.Lock()
		fake.refused++
		fake.mutex.Unlock()
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	var path string = request.URL.Path
	switch {
	case path == "/api/info" && request.Method == http.MethodGet:
		writeJSON(writer, map[string]any{"data": map[string]any{"ready": true}})
	case path == "/api/session" && request.Method == http.MethodPost:
		fake.createSession(writer, request)
	case path == "/api/session" && request.Method == http.MethodGet:
		fake.listSessions(writer, request)
	case path == "/api/event" && request.Method == http.MethodGet:
		fake.streamEvents(writer, request)
	case strings.HasPrefix(path, "/api/session/"):
		fake.sessionOperation(writer, request, strings.TrimPrefix(path, "/api/session/"))
	default:
		http.NotFound(writer, request)
	}
}

// authorized reports whether the request carries the server's password.
func (fake *fakeOpenCode) authorized(request *http.Request) bool {
	var user string
	var password string
	var ok bool
	user, password, ok = request.BasicAuth()
	if !ok || user != serverUsername {
		return false
	}
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return password != "" && password == fake.password
}

// createSession records the request and answers with the fake's session.
func (fake *fakeOpenCode) createSession(writer http.ResponseWriter, request *http.Request) {
	var body createSessionRequest
	var err error = json.NewDecoder(request.Body).Decode(&body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	fake.mutex.Lock()
	fake.created = body
	fake.createdOnce = true
	fake.mutex.Unlock()
	fake.store.add(fakeStoredSession{
		Identifier: fake.sessionIdentifier,
		Directory:  body.Location.Directory,
		Model:      body.Model,
	})
	writeJSON(writer, map[string]any{"data": map[string]any{"id": fake.sessionIdentifier}})
}

// listSessions answers the sessions the query asks for, in the order it
// asks for.
func (fake *fakeOpenCode) listSessions(writer http.ResponseWriter, request *http.Request) {
	fake.mutex.Lock()
	var listFails bool = fake.listFails
	fake.mutex.Unlock()
	if listFails {
		http.Error(writer, "the fake's listing failed", http.StatusInternalServerError)
		return
	}
	var query url.Values = request.URL.Query()
	var listing fakeListing = fakeListing{
		directory:   query.Get("directory"),
		newestFirst: query.Get("order") == "desc",
		rootsOnly:   query.Get("parentID") == "null",
		unarchived:  query.Get("archived") == "false",
	}
	var err error
	listing.limit, err = strconv.Atoi(query.Get("limit"))
	if err != nil || listing.limit < 1 {
		listing.limit = 50
	}
	var found []fakeStoredSession = fake.store.list(listing)
	var data []map[string]any = make([]map[string]any, 0, len(found))
	var session fakeStoredSession
	for _, session = range found {
		data = append(data, map[string]any{"id": session.Identifier, "model": session.Model})
	}
	writeJSON(writer, map[string]any{"data": data, "cursor": map[string]any{}})
}

// sessionOperation answers one operation on a session.
func (fake *fakeOpenCode) sessionOperation(writer http.ResponseWriter, request *http.Request, rest string) {
	var identifier string
	var operation string
	var found bool
	identifier, operation, found = strings.Cut(rest, "/")
	if !found {
		operation = ""
	}
	switch {
	case operation == "" && request.Method == http.MethodGet:
		writeJSON(writer, map[string]any{"data": map[string]any{"id": identifier, "model": nil}})
	case operation == "prompt" && request.Method == http.MethodPost:
		fake.prompt(writer, request, identifier)
	case operation == "compact" && request.Method == http.MethodPost:
		fake.compact(writer, request, identifier)
	case strings.HasPrefix(operation, "inbox/") && request.Method == http.MethodDelete:
		fake.cancelInbox(writer, strings.TrimPrefix(operation, "inbox/"))
	case operation == "context" && request.Method == http.MethodGet:
		fake.mutex.Lock()
		var messages []json.RawMessage = fake.context
		fake.mutex.Unlock()
		if messages == nil {
			messages = []json.RawMessage{}
		}
		writeJSON(writer, map[string]any{"data": messages})
	case operation == "interrupt" && request.Method == http.MethodPost:
		fake.mutex.Lock()
		fake.interrupted = true
		fake.mutex.Unlock()
		fake.broadcast(interruptedScript(fake.sessionIdentifier))
		writer.WriteHeader(http.StatusNoContent)
	case operation == "model" && request.Method == http.MethodPost:
		var body struct {
			Model modelReference `json:"model"`
		}
		var err error = json.NewDecoder(request.Body).Decode(&body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		fake.mutex.Lock()
		var switchFails bool = fake.switchFails
		fake.switched = append(fake.switched, fakeModelSwitch{SessionIdentifier: identifier, Model: body.Model})
		fake.mutex.Unlock()
		if switchFails {
			http.Error(writer, "the fake's model switch failed", http.StatusInternalServerError)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(writer, request)
	}
}

// prompt records the question and answers with the next script, written to
// the event stream. A steered message is not a turn of its own: the fake
// delivers it into the running turn instead, unless the test holds it.
func (fake *fakeOpenCode) prompt(writer http.ResponseWriter, request *http.Request, identifier string) {
	var body promptRequest
	var err error = json.NewDecoder(request.Body).Decode(&body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	fake.mutex.Lock()
	if body.Delivery == "steer" {
		fake.steers = append(fake.steers, fakeSteer{
			SessionIdentifier: identifier, Identifier: body.Identifier, Text: body.Text, Delivery: body.Delivery,
		})
		var held bool = fake.steersHeld
		var responses chan struct{} = fake.steerResponses
		fake.mutex.Unlock()
		if responses != nil {
			<-responses
		}
		writer.WriteHeader(http.StatusOK)
		if !held {
			fake.broadcast(inboxScript(identifier, body.Identifier, body.Text))
		}
		return
	}
	fake.prompts = append(fake.prompts, body.Text)
	fake.prompted = append(fake.prompted, identifier)
	var script []byte
	if fake.next < len(fake.scripts) {
		script = fake.scripts[fake.next]
		fake.next++
	}
	var subscribers int = len(fake.subscribers)
	fake.mutex.Unlock()
	if script == nil {
		http.Error(writer, "the fake has no script for this prompt", http.StatusInternalServerError)
		return
	}
	if subscribers == 0 {
		http.Error(writer, "the fake has no event-stream subscriber", http.StatusInternalServerError)
		return
	}
	writer.WriteHeader(http.StatusOK)
	fake.broadcast(script)
}

// compact records the compaction, answers with its inbox item, and reports
// its outcome, unless the test holds it to end by itself.
func (fake *fakeOpenCode) compact(writer http.ResponseWriter, request *http.Request, sessionIdentifier string) {
	// The server's compact body takes nothing beyond these fields.
	var body compactRequest
	var decoder *json.Decoder = json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	var err error = decoder.Decode(&body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	fake.mutex.Lock()
	fake.compactions = append(fake.compactions, fakeCompaction{SessionIdentifier: sessionIdentifier, Identifier: body.Identifier})
	var held bool = fake.compactHeld
	var fails bool = fake.compactFails
	var message string = fake.compactFailure
	fake.mutex.Unlock()
	writeJSON(writer, map[string]any{"data": map[string]any{
		"id":        body.Identifier,
		"sessionID": sessionIdentifier,
		"type":      "compaction",
		"payload":   map[string]any{},
		"delivery":  "steer",
		"time":      map[string]any{"created": 1},
	}})
	if held {
		return
	}
	fake.broadcast(compactionStartedScript(sessionIdentifier, body.Identifier))
	fake.endCompaction(sessionIdentifier, body.Identifier, !fails, message)
}

// startHeldCompaction reports that the compaction the fake recorded last
// began, which the test held.
func (fake *fakeOpenCode) startHeldCompaction() {
	fake.mutex.Lock()
	var last fakeCompaction = fake.compactions[len(fake.compactions)-1]
	fake.mutex.Unlock()
	fake.broadcast(compactionStartedScript(last.SessionIdentifier, last.Identifier))
}

// endCompaction writes the outcome of one compaction to the event stream.
// The end names no input, as the server's does not, so the session counts it
// against the start it saw.
func (fake *fakeOpenCode) endCompaction(sessionIdentifier string, inputIdentifier string, succeeded bool, message string) {
	if succeeded {
		fake.broadcast(compactionEndedScript(sessionIdentifier))
		return
	}
	if message == "" {
		message = "the fake's compaction failed"
	}
	fake.broadcast(compactionFailedScript(sessionIdentifier, inputIdentifier, message))
}

// endHeldCompaction ends the compaction the fake recorded last, which the
// test held.
func (fake *fakeOpenCode) endHeldCompaction(succeeded bool, message string) {
	fake.mutex.Lock()
	var last fakeCompaction = fake.compactions[len(fake.compactions)-1]
	fake.mutex.Unlock()
	fake.endCompaction(last.SessionIdentifier, last.Identifier, succeeded, message)
}

// cancelInbox records a message removed from the session's inbox.
func (fake *fakeOpenCode) cancelInbox(writer http.ResponseWriter, inboxIdentifier string) {
	fake.mutex.Lock()
	fake.cancelled = append(fake.cancelled, inboxIdentifier)
	fake.mutex.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

// streamEvents holds the event stream open, writing each script broadcast.
func (fake *fakeOpenCode) streamEvents(writer http.ResponseWriter, request *http.Request) {
	var channel chan []byte = make(chan []byte, 16)
	fake.mutex.Lock()
	fake.subscribers[channel] = struct{}{}
	fake.mutex.Unlock()
	var remove func() = func() {
		fake.mutex.Lock()
		delete(fake.subscribers, channel)
		fake.mutex.Unlock()
	}
	defer remove()
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	var flusher http.Flusher
	var canFlush bool
	flusher, canFlush = writer.(http.Flusher)
	if !canFlush {
		return
	}
	_, _ = io.WriteString(writer, ": connected\n\n")
	flusher.Flush()
	for {
		var data []byte
		select {
		case data = <-channel:
			_, _ = writer.Write(data)
			flusher.Flush()
		case <-request.Context().Done():
			return
		}
	}
}

// broadcast writes data to every open event stream.
func (fake *fakeOpenCode) broadcast(data []byte) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	var channel chan []byte
	for channel = range fake.subscribers {
		select {
		case channel <- data:
		default:
			fake.test.Errorf("the fake's event stream is full")
		}
	}
}

// interruptedScript is the event stream announcing that the session's turn
// was interrupted.
func interruptedScript(sessionIdentifier string) []byte {
	var payload string = fmt.Sprintf(
		`data: {"id":"evt_interrupted","created":1,"type":"session.execution.interrupted","data":{"sessionID":%q,"reason":"user"}}`+"\n\n",
		sessionIdentifier)
	return []byte(payload)
}

// inboxScript is the event stream announcing that a steered message was
// queued and then delivered into the session.
func inboxScript(sessionIdentifier string, inboxIdentifier string, text string) []byte {
	var payload string = fmt.Sprintf(
		`data: {"id":"evt_inbox_enqueued_%s","created":1,"type":"session.inbox.enqueued","data":{"inboxID":%q,"sessionID":%q,"item":{"type":"user","payload":{"text":%q},"delivery":"steer"}}}`+"\n\n"+
			`data: {"id":"evt_inbox_delivered_%s","created":1,"type":"session.inbox.delivered","data":{"inboxID":%q,"sessionID":%q}}`+"\n\n",
		inboxIdentifier, inboxIdentifier, sessionIdentifier, text, inboxIdentifier, inboxIdentifier, sessionIdentifier)
	return []byte(payload)
}

// compactionStartedScript is the event stream announcing that a compaction
// began.
func compactionStartedScript(sessionIdentifier string, inputIdentifier string) []byte {
	var payload string = fmt.Sprintf(
		`data: {"id":"evt_compaction_started_%s","created":1,"type":"session.compaction.started","data":{"sessionID":%q,"reason":"manual","inputID":%q}}`+"\n\n",
		inputIdentifier, sessionIdentifier, inputIdentifier)
	return []byte(payload)
}

// compactionEndedScript is the event stream announcing that a compaction
// finished. It names no input, as the server's own end does not; only the
// start and a failure name the request.
func compactionEndedScript(sessionIdentifier string) []byte {
	var payload string = fmt.Sprintf(
		`data: {"id":"evt_compaction_ended","created":1,"type":"session.compaction.ended","data":{"sessionID":%q,"reason":"manual","text":"summarised"}}`+"\n\n",
		sessionIdentifier)
	return []byte(payload)
}

// compactionFailedScript is the event stream announcing that a compaction
// failed.
func compactionFailedScript(sessionIdentifier string, inputIdentifier string, message string) []byte {
	var payload string = fmt.Sprintf(
		`data: {"id":"evt_compaction_failed_%s","created":1,"type":"session.compaction.failed","data":{"sessionID":%q,"reason":"manual","inputID":%q,"error":{"type":"compaction.unavailable","message":%q}}}`+"\n\n",
		inputIdentifier, sessionIdentifier, inputIdentifier, message)
	return []byte(payload)
}

// writeJSON answers one request with body as JSON.
func writeJSON(writer http.ResponseWriter, body any) {
	var encoded []byte
	var err error
	encoded, err = json.Marshal(body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(encoded)
}

// argumentValue is the value of the flag named name in arguments.
func argumentValue(arguments []string, name string) string {
	var index int
	var argument string
	for index, argument = range arguments {
		if argument == name && index+1 < len(arguments) {
			return arguments[index+1]
		}
		var value string
		var found bool
		if value, found = strings.CutPrefix(argument, name+"="); found {
			return value
		}
	}
	return ""
}

// launchedCommand is the command the starter was about to start.
func (fake *fakeOpenCode) launchedCommand() *exec.Cmd {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.command
}

// createdRequest is the request that created the session.
func (fake *fakeOpenCode) createdRequest() (createSessionRequest, bool) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.created, fake.createdOnce
}

// askedQuestions is every question the starter sent.
func (fake *fakeOpenCode) askedQuestions() []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]string(nil), fake.prompts...)
}

// wasInterrupted reports whether the session was interrupted.
func (fake *fakeOpenCode) wasInterrupted() bool {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.interrupted
}

// switchedModels is every model switch the fake was sent, in order.
func (fake *fakeOpenCode) switchedModels() []fakeModelSwitch {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]fakeModelSwitch(nil), fake.switched...)
}

// promptedSessionIDs is every session a prompt was sent to, in order.
func (fake *fakeOpenCode) promptedSessionIDs() []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]string(nil), fake.prompted...)
}

// failListing makes the session listing answer with a failure.
func (fake *fakeOpenCode) failListing() {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.listFails = true
}

// failSwitching makes a model switch answer with a failure.
func (fake *fakeOpenCode) failSwitching() {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.switchFails = true
}

// serverWasStopped reports whether the fake's server was stopped.
func (fake *fakeOpenCode) serverWasStopped() bool {
	fake.mutex.Lock()
	var process *fakeProcess = fake.process
	fake.mutex.Unlock()
	return process != nil && process.wasStopped()
}

// setContext sets the messages the session's context reports.
func (fake *fakeOpenCode) setContext(messages []json.RawMessage) {
	fake.mutex.Lock()
	fake.context = messages
	fake.mutex.Unlock()
}

// holdCompaction makes a compaction wait for startHeldCompaction and
// endHeldCompaction instead of reporting its start and outcome by itself.
func (fake *fakeOpenCode) holdCompaction() {
	fake.mutex.Lock()
	fake.compactHeld = true
	fake.mutex.Unlock()
}

// failCompaction makes a compaction answer that it failed with message.
func (fake *fakeOpenCode) failCompaction(message string) {
	fake.mutex.Lock()
	fake.compactFails = true
	fake.compactFailure = message
	fake.mutex.Unlock()
}

// holdSteers makes a steered message wait in the inbox, undelivered.
func (fake *fakeOpenCode) holdSteers() {
	fake.mutex.Lock()
	fake.steersHeld = true
	fake.mutex.Unlock()
}

// holdSteerResponses makes the steer requests wait for releaseSteerResponses
// before answering, so a test can move the turn past the point the message
// was written into.
func (fake *fakeOpenCode) holdSteerResponses() {
	fake.mutex.Lock()
	fake.steerResponses = make(chan struct{})
	fake.mutex.Unlock()
}

// releaseSteerResponses answers the steer requests held so far.
func (fake *fakeOpenCode) releaseSteerResponses() {
	fake.mutex.Lock()
	var responses chan struct{} = fake.steerResponses
	fake.steerResponses = nil
	fake.mutex.Unlock()
	if responses != nil {
		close(responses)
	}
}

// compactedRequests is every compaction the fake was asked for, in order.
func (fake *fakeOpenCode) compactedRequests() []fakeCompaction {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]fakeCompaction(nil), fake.compactions...)
}

// steeredRequests is every message steered into the fake, in order.
func (fake *fakeOpenCode) steeredRequests() []fakeSteer {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]fakeSteer(nil), fake.steers...)
}

// cancelledInbox is every inbox message the fake was asked to remove, in
// order.
func (fake *fakeOpenCode) cancelledInbox() []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]string(nil), fake.cancelled...)
}

// finishExecution writes that the running turn succeeded.
func (fake *fakeOpenCode) finishExecution() {
	fake.mutex.Lock()
	var sessionIdentifier string = fake.sessionIdentifier
	fake.mutex.Unlock()
	fake.broadcast([]byte(fmt.Sprintf(
		`data: {"id":"evt_execution_succeeded","created":1,"type":"session.execution.succeeded","data":{"sessionID":%q}}`+"\n\n",
		sessionIdentifier)))
}

// refusedRequests is how many requests came without the server's password.
func (fake *fakeOpenCode) refusedRequests() int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.refused
}
