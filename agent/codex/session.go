// One Codex session: its thread, each question a turn whose items become
// steps, and the session's controls.

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// clientName names botkit to the app-server.
const clientName string = "botkit"

// CodexSession is one `codex app-server` and the thread it holds.
type CodexSession struct {
	server launchedServer
	folder string
	link   *connection

	// mutex guards everything below it.
	mutex            sync.Mutex
	thread           string
	selection        agent.CodexEffortSelection
	requireSupported bool
	exactResume      bool
	// askedEffort is the effort the request asked for, which effort is
	// fitted to each model the session runs on; it never changes.
	askedEffort string
	status      agent.Status
	fillKnown   bool
	stopped     bool
	stopOnce    sync.Once
	// asked is the turn an Ask waits for, nil when none does.
	asked *runningTurn
	// others are the turns the session runs that no Ask waits for, by id.
	others map[string]*runningTurn
	// Usage can arrive after Ask returns. Keep the latest turn until
	// another starts. Only a turn/start reply confirms a model switch.
	// Keep each confirmed turn's order so replay cannot promote it.
	pendingUsage  map[string]*earlyReport
	seenTurns     map[string]uint64
	latestTurn    string
	observation   uint64
	latestOrder   uint64
	awaitingModel bool
	// reasoning holds boundaries between cumulative thread estimates.
	reasoning []reasoningRange
	// compactions are told each compaction's end.
	compactions []chan struct{}
	// signingIn is the MCP server a sign-in was started for, empty for none;
	// signInEnded is told how it ended.
	signingIn   string
	signInEnded chan error

	onUnaskedTurn  func(origin string, turn agent.Turn)
	onTurnByItself func(running bool)
	onWarning      func(warning string)
}

// earlyReport remembers where an unconfirmed turn first reported usage.
// An unrelated ID must not advance the thread until its start is confirmed.
type earlyReport struct {
	increments           []reasoningSample
	requiresConfirmation bool
	order                uint64
	usage                *usageNotice
}

// reasoningSample preserves the observation order of an early increment.
type reasoningSample struct {
	order uint64
	total int
}

// runningTurn is one turn as its items come.
type runningTurn struct {
	order         uint64
	previousModel bool
	pendingWindow *usageNotice
	identifier    string
	origin        string
	turn          agent.Turn
	// finalText is the last agent message said, the turn's answer.
	finalText string
	// lastTotal is the latest cumulative sample attributed to this turn.
	lastTotal int
	progress  agent.ProgressReport
	ended     chan agent.Turn
}

// newSession is a session on server, not yet opened.
func newSession(request agent.SessionRequest, server launchedServer) *CodexSession {
	var session *CodexSession = &CodexSession{
		server:           server,
		folder:           request.WorkingFolder,
		requireSupported: request.CodexRequireSupportedEffort,
		exactResume:      request.CodexResumeThreadIdentifier != nil,
		askedEffort:      request.Effort,
		others:           map[string]*runningTurn{},
		pendingUsage:     make(map[string]*earlyReport),
		seenTurns:        map[string]uint64{},
		onUnaskedTurn:    request.OnUnaskedTurn,
		onTurnByItself:   request.OnTurnByItself,
		onWarning:        request.OnWarning,
	}
	session.link = newConnection(server.input, session.notified, refuseRequest)
	var readOutput func() = func() {
		defer server.output.Close()
		session.link.read(server.output)
	}
	go readOutput()
	return session
}

// threadParameters are thread/start's and thread/resume's shared fields.
type threadParameters struct {
	ThreadIdentifier      string `json:"threadId,omitempty"`
	WorkingFolder         string `json:"cwd,omitempty"`
	DeveloperInstructions string `json:"developerInstructions,omitempty"`
	Model                 string `json:"model,omitempty"`
	ApprovalPolicy        string `json:"approvalPolicy"`
	ApprovalsReviewer     string `json:"approvalsReviewer,omitempty"`
	Sandbox               string `json:"sandbox"`
	// Configuration overrides Codex's configuration for the thread.
	Configuration map[string]any `json:"config,omitempty"`
}

// threadAnswer is thread/start's and thread/resume's answer.
type threadAnswer struct {
	ApprovalPolicy    any    `json:"approvalPolicy"`
	ApprovalsReviewer string `json:"approvalsReviewer"`
	Sandbox           struct {
		Type string `json:"type"`
	} `json:"sandbox"`
	Thread struct {
		Identifier string `json:"id"`
	} `json:"thread"`
	Model string `json:"model"`
}

// open gives exact resume precedence over the usual fresh or Continue
// behaviour and checks the reply before publishing the session.
func (session *CodexSession) open(callContext context.Context, request agent.SessionRequest, starter CodexStarter) error {
	var err error = handshake(callContext, session.link)
	if err != nil {
		return err
	}
	var parameters threadParameters = threadParameters{
		WorkingFolder:         request.WorkingFolder,
		DeveloperInstructions: request.Instructions,
		Model:                 request.Model,
		ApprovalPolicy:        "never",
		Sandbox:               sandboxOf(request),
	}
	var unattended bool = starter.Unattended && !request.LockedDown
	if unattended {
		parameters.Sandbox = "danger-full-access"
		// Some accounts default to auto_review even when the reviewer is omitted.
		parameters.ApprovalsReviewer = "user"
	}
	if starter.AutoReview && !request.LockedDown {
		parameters.ApprovalPolicy = "on-request"
		parameters.ApprovalsReviewer = "auto_review"
	}
	if unattended || request.LockedDown || request.StrictMCP {
		var foreign []string
		foreign, err = session.checkConfiguration(callContext, request, unattended)
		if err != nil {
			return err
		}
		if len(foreign) > 0 {
			parameters.Configuration = map[string]any{}
			var name string
			for _, name = range foreign {
				parameters.Configuration["mcp_servers."+name+".enabled"] = false
			}
		}
	}
	var method string = "thread/start"
	if request.CodexResumeThreadIdentifier != nil {
		parameters.ThreadIdentifier = *request.CodexResumeThreadIdentifier
		method = "thread/resume"
	} else if request.Continue {
		var newest string
		newest, err = newestThread(callContext, session.link, request.WorkingFolder)
		if err != nil {
			return err
		}
		if newest != "" {
			parameters.ThreadIdentifier = newest
			method = "thread/resume"
		}
	}
	var answer threadAnswer
	err = session.link.call(callContext, method, parameters, &answer)
	if request.CodexResumeThreadIdentifier != nil {
		err = checkResume(parameters, answer, err)
	}
	if err != nil {
		return err
	}
	if unattended && (answer.ApprovalPolicy != "never" || answer.ApprovalsReviewer != "user" || answer.Sandbox.Type != "dangerFullAccess") {
		return fmt.Errorf("codex: %s did not confirm unattended policy (approval %v, reviewer %q, sandbox %q)",
			method, answer.ApprovalPolicy, answer.ApprovalsReviewer, answer.Sandbox.Type)
	}
	if answer.Thread.Identifier == "" {
		return fmt.Errorf("codex: %s answered no thread", method)
	}
	var model string = answer.Model
	if model == "" {
		model = request.Model
	}
	var selection agent.CodexEffortSelection
	selection, err = session.fittedEffort(callContext, model)
	if session.exactResume {
		if lookupInterrupted(err) {
			return &CodexResumeError{Reason: "resume unavailable", Cause: err}
		}
		select {
		case <-callContext.Done():
			return &CodexResumeError{Reason: "resume unavailable", Cause: callContext.Err()}
		case <-session.link.done:
			return &CodexResumeError{Reason: "resume unavailable", Cause: errConnectionClosed}
		case <-session.server.process.Exited():
			return &CodexResumeError{Reason: "resume unavailable", Cause: session.endedError(errConnectionClosed)}
		default:
		}
	}
	if err != nil {
		return err
	}
	session.mutex.Lock()
	session.thread = answer.Thread.Identifier
	session.status.SessionIdentifier = session.thread
	session.status.Model = model
	session.selection = selection
	session.mutex.Unlock()
	return nil
}

// EffortSelection reports the parameters for the next Ask.
func (session *CodexSession) EffortSelection() agent.CodexEffortSelection {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	return session.selection
}

// CodexEffortError reports why an effort could not be selected safely.
type CodexEffortError struct {
	Model     string
	Requested string
	Support   string
}

// Error identifies the model and the requested effort's support.
func (failure *CodexEffortError) Error() string {
	return fmt.Sprintf("codex: effort %q for %q has support %s", failure.Requested, failure.Model, failure.Support)
}

// A missing catalog can be tolerated only if the lookup was answered.
func lookupInterrupted(err error) bool {
	return errors.Is(err, errConnectionClosed) || errors.Is(err, errWriteFailed) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func (session *CodexSession) fittedEffort(callContext context.Context, model string) (agent.CodexEffortSelection, error) {
	var wanted string = session.askedEffort
	if wanted == "" {
		return agent.CodexEffortSelection{Model: model}, nil
	}
	var models []CodexModel
	var err error
	if session.exactResume {
		models, err = listModelsUntil(callContext, session.link, model)
		if lookupInterrupted(err) {
			return agent.CodexEffortSelection{}, err
		}
	} else {
		models, err = listModels(callContext, session.link)
	}
	var selection agent.CodexEffortSelection = selectEffort(models, model, wanted, session.exactResume)
	if selection.Selected == "" || (session.requireSupported && selection.Support != "supported") {
		return agent.CodexEffortSelection{}, &CodexEffortError{Model: model, Requested: wanted, Support: selection.Support}
	}
	if session.exactResume && selection.Support == "unknown" && err == nil {
		err = errors.New("no effort metadata for this model")
	}
	if err != nil && session.onWarning != nil {
		session.onWarning(fmt.Sprintf("codex: the models could not be read, so effort %s is kept for %s: %v", wanted, model, err))
	}
	return selection, nil
}

type workspaceLimits struct {
	Network            *bool `json:"network_access"`
	ExcludeTemporary   bool  `json:"exclude_slash_tmp"`
	ExcludeEnvironment bool  `json:"exclude_tmpdir_env_var"`
}

// Check both the path supplied to Codex and its resolved location.
func withinProject(folder, project string) bool {
	var absolute string
	var err error
	absolute, err = filepath.Abs(folder)
	if err != nil {
		return true
	}
	var resolved string
	resolved, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return true
	}
	var canonical string
	canonical, err = filepath.EvalSymlinks(project)
	if err != nil {
		canonical = filepath.Clean(project)
	}
	var relative string
	relative, err = filepath.Rel(project, absolute)
	if err == nil && filepath.IsLocal(relative) {
		return true
	}
	relative, err = filepath.Rel(canonical, resolved)
	if err == nil && filepath.IsLocal(relative) {
		return true
	}
	// A volume can resolve different spellings to the same directory.
	// Compare identities without folding case on case-sensitive volumes.
	var identity os.FileInfo
	identity, err = os.Stat(project)
	if err != nil {
		// A stale project cannot exist below a regular file.
		return !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR)
	}
	return hasAncestor(absolute, identity) || (resolved != absolute && hasAncestor(resolved, identity))
}

func hasAncestor(folder string, project os.FileInfo) bool {
	for {
		var current os.FileInfo
		var err error
		current, err = os.Stat(folder)
		if err != nil || os.SameFile(current, project) {
			// Do not grant access if we cannot establish the folder's identity.
			return true
		}
		var parent string = filepath.Dir(folder)
		if parent == folder {
			return false
		}
		folder = parent
	}
}

// threadConfiguration holds the explicit settings that a thread override
// could otherwise replace. Approval policies may also be granular objects.
type threadConfiguration struct {
	Projects map[string]struct {
		Trust string `json:"trust_level"`
	} `json:"projects"`
	Workspace   workspaceLimits            `json:"sandbox_workspace_write"`
	Approval    any                        `json:"approval_policy"`
	Reviewer    string                     `json:"approvals_reviewer"`
	Sandbox     string                     `json:"sandbox_mode"`
	Permissions string                     `json:"default_permissions"`
	Servers     map[string]json.RawMessage `json:"mcp_servers"`
}

func (configuration *threadConfiguration) checkUnattended(folder string, layer bool) error {
	if configuration == nil {
		return errors.New("codex: missing configuration for unattended session")
	}
	// The merged object fills in network_access=false even when omitted.
	// Only raw active layers identify an explicit workspace limit.
	var workspace *workspaceLimits = &configuration.Workspace
	if layer && ((workspace.Network != nil && !*workspace.Network) || workspace.ExcludeTemporary || workspace.ExcludeEnvironment) {
		return errors.New("codex: sandbox_workspace_write restricts unattended access")
	}
	var project string
	for project = range configuration.Projects {
		if configuration.Projects[project].Trust == "untrusted" && withinProject(folder, project) {
			return errors.New("codex: untrusted project restricts unattended access")
		}
	}
	switch {
	case configuration.Sandbox != "" && configuration.Sandbox != "danger-full-access":
		return errors.New("codex: sandbox_mode restricts unattended access")
	case configuration.Approval != nil && configuration.Approval != "never":
		return errors.New("codex: approval_policy restricts unattended access")
	case configuration.Reviewer != "" && configuration.Reviewer != "user":
		return errors.New("codex: approvals_reviewer conflicts with unattended access")
	case configuration.Permissions != "" && configuration.Permissions != ":danger-full-access":
		return errors.New("codex: cannot override default_permissions for unattended access")
	}
	return nil
}

// checkConfiguration checks explicit policy before a thread is opened and
// returns the foreign servers that locked-down and strict sessions disable.
func (session *CodexSession) checkConfiguration(callContext context.Context, request agent.SessionRequest, unattended bool) ([]string, error) {
	var answer struct {
		Configuration *threadConfiguration `json:"config"`
		Layers        []struct {
			Configuration json.RawMessage `json:"config"`
			Disabled      *string         `json:"disabledReason"`
		} `json:"layers"`
	}
	var parameters map[string]any = map[string]any{"cwd": request.WorkingFolder}
	if unattended {
		parameters["includeLayers"] = true
	}
	var err error = session.link.call(callContext, "config/read", parameters, &answer)
	if err != nil {
		return nil, err
	}
	if unattended {
		if err = answer.Configuration.checkUnattended(request.WorkingFolder, false); err != nil {
			return nil, err
		}
		// A project layer must not mask a restriction from the user.
		if answer.Layers == nil {
			return nil, errors.New("codex: config/read omitted policy layers")
		}
		var index int
		for index = range answer.Layers {
			if answer.Layers[index].Disabled != nil {
				continue
			}
			var active *threadConfiguration
			if err = json.Unmarshal(answer.Layers[index].Configuration, &active); err != nil {
				return nil, fmt.Errorf("codex: reading active configuration layer: %w", err)
			}
			if err = active.checkUnattended(request.WorkingFolder, true); err != nil {
				return nil, err
			}
		}
	}
	if answer.Configuration == nil || (!request.LockedDown && !request.StrictMCP) {
		return nil, nil
	}
	var foreign []string
	var name string
	for name = range answer.Configuration.Servers {
		var own bool = request.ToolServer != nil && name == request.ToolServer.Name
		if !request.LockedDown && request.MCPServers[name] != nil {
			own = true
		}
		if !own {
			foreign = append(foreign, name)
		}
	}
	sort.Strings(foreign)
	return foreign, nil
}

// sandboxOf is the sandbox a request's session runs in: read-only when
// locked down, the working folder writable by default.
func sandboxOf(request agent.SessionRequest) string {
	if request.LockedDown {
		return "read-only"
	}
	return "workspace-write"
}

// newestThread is the newest unarchived thread of folder, empty when it
// has none.
func newestThread(callContext context.Context, link *connection, folder string) (string, error) {
	var answer struct {
		Data []struct {
			Identifier string `json:"id"`
		} `json:"data"`
	}
	var err error = link.call(callContext, "thread/list", map[string]any{
		"cwd": folder, "limit": 1, "sortKey": "updated_at", "sortDirection": "desc", "archived": false,
	}, &answer)
	if err != nil {
		return "", err
	}
	if len(answer.Data) == 0 {
		return "", nil
	}
	return answer.Data[0].Identifier, nil
}

// textInput is a turn's input: one text.
func textInput(text string) []map[string]any {
	return []map[string]any{{"type": "text", "text": text}}
}

// Ask starts a turn with question and waits for it to end.
func (session *CodexSession) Ask(origin string, question string, progress agent.ProgressReport) (agent.Turn, error) {
	session.mutex.Lock()
	if session.stopped {
		session.mutex.Unlock()
		return agent.Turn{}, errors.New("codex: the session is stopped")
	}
	var asked *runningTurn = &runningTurn{origin: origin, progress: progress,
		ended: make(chan agent.Turn, 1)}
	session.asked = asked
	var parameters map[string]any = map[string]any{"threadId": session.thread, "input": textInput(question)}
	var selection agent.CodexEffortSelection = session.selection
	if selection.Model != "" {
		parameters["model"] = selection.Model
	}
	if selection.Selected != "" {
		parameters["effort"] = selection.Selected
	}
	session.mutex.Unlock()
	var forget func() = func() {
		session.mutex.Lock()
		if session.asked != nil && session.asked.ended == asked.ended {
			session.asked = nil
		}
		session.mutex.Unlock()
	}
	defer forget()
	// unbound is why turn/start's result named no turn; it is written on
	// the reading goroutine before callThen returns.
	var unbound error
	var started func(result json.RawMessage) = func(result json.RawMessage) {
		unbound = session.turnAnswered(asked, result)
	}
	var err error = session.link.callThen(context.Background(), "turn/start", parameters, nil, started)
	if err != nil {
		return agent.Turn{}, session.endedError(err)
	}
	if unbound != nil {
		return agent.Turn{}, unbound
	}
	var turn agent.Turn
	select {
	case turn = <-asked.ended:
		turn.CodexEffort = selection
		return turn, nil
	case <-session.link.done:
		return agent.Turn{}, session.endedError(errConnectionClosed)
	}
}

// turnAnswered binds the asked turn to the identifier turn/start's
// result gives, on the reading goroutine so before the turn's
// notifications that follow. A turn already seen under that identifier,
// its turn/started read first, becomes the asked one, and OnTurnByItself
// is told it is no longer running by itself. A result naming no turn is
// an error, the asked turn left unbound.
func (session *CodexSession) turnAnswered(asked *runningTurn, result json.RawMessage) error {
	var answer struct {
		Turn struct {
			Identifier string `json:"id"`
		} `json:"turn"`
	}
	var err error = json.Unmarshal(result, &answer)
	if err != nil {
		return fmt.Errorf("codex: reading turn/start's result: %w", err)
	}
	if answer.Turn.Identifier == "" {
		return errors.New("codex: turn/start's result names no turn")
	}
	session.mutex.Lock()
	asked.identifier = answer.Turn.Identifier
	// A delayed reply binds Ask but cannot reorder observed turns.
	var early *runningTurn = session.others[asked.identifier]
	if early == nil {
		session.observeTurn(asked)
	} else {
		session.observeTurn(early)
	}
	if !asked.previousModel {
		session.awaitingModel = false
	}
	var told func(running bool)
	if early != nil && session.asked == asked {
		early.origin = asked.origin
		early.progress = asked.progress
		early.ended = asked.ended
		delete(session.others, asked.identifier)
		session.asked = early
		told = session.onTurnByItself
	}
	if asked.pendingWindow != nil && session.latestTurn == asked.identifier && !session.awaitingModel {
		session.recordWindow(asked.pendingWindow)
	}
	asked.pendingWindow = nil
	session.mutex.Unlock()
	if told != nil {
		told(false)
	}
	return nil
}

// endedError is err, with how the server failed when it has ended.
func (session *CodexSession) endedError(err error) error {
	select {
	case <-session.server.process.Exited():
		var ended error = session.server.process.Wait()
		if ended != nil {
			return fmt.Errorf("codex: the app-server ended: %w", ended)
		}
		return errors.New("codex: the app-server ended")
	default:
		return err
	}
}

// Steer adds question to the running turn, under identifier; with no turn
// running it is refused.
func (session *CodexSession) Steer(origin string, identifier string, question string) error {
	session.mutex.Lock()
	var running *runningTurn = session.asked
	var thread string = session.thread
	session.mutex.Unlock()
	if running == nil || running.identifier == "" {
		return errors.New("codex: no turn is running to steer into")
	}
	var err error = session.link.call(context.Background(), "turn/steer", map[string]any{
		"threadId": thread, "expectedTurnId": running.identifier, "input": textInput(question),
		"clientUserMessageId": identifier,
	}, nil)
	if err != nil {
		return err
	}
	session.mutex.Lock()
	running.turn.Steered = append(running.turn.Steered, identifier)
	session.mutex.Unlock()
	return nil
}

// Interrupt stops the running turn; the waiting Ask returns it failed.
func (session *CodexSession) Interrupt(callContext context.Context) error {
	session.mutex.Lock()
	var running *runningTurn = session.asked
	var thread string = session.thread
	session.mutex.Unlock()
	if running == nil || running.identifier == "" {
		return nil
	}
	return session.link.call(callContext, "turn/interrupt", map[string]any{"threadId": thread, "turnId": running.identifier}, nil)
}

// SwitchModel runs the turns that follow on model, in Codex's naming, at
// the effort asked fitted to it (fittedEffort); the model and its effort
// change together, so no turn starts on one with the other's.
func (session *CodexSession) SwitchModel(callContext context.Context, model string) (string, error) {
	var selection agent.CodexEffortSelection
	var err error
	selection, err = session.fittedEffort(callContext, model)
	if err != nil {
		return "", err
	}
	session.mutex.Lock()
	defer session.mutex.Unlock()
	if session.status.Model != model {
		var pending *earlyReport
		for _, pending = range session.pendingUsage {
			pending.requiresConfirmation = true
		}
		session.status.ContextTokens = 0
		session.fillKnown = false
		session.status.ContextWindow = 0
		if session.asked != nil {
			session.asked.previousModel = true
		}
		// The previous turn can still report its reasoning while it finishes.
		if session.asked == nil {
			session.latestTurn = ""
		}
		session.awaitingModel = true
	}
	session.selection = selection
	session.status.Model = model
	return model, nil
}

// Compact compacts the thread through thread/compact/start and waits for
// the compaction to end; Codex takes no instructions for it.
func (session *CodexSession) Compact(callContext context.Context, instructions string) error {
	var ended chan struct{} = make(chan struct{}, 1)
	session.mutex.Lock()
	session.compactions = append(session.compactions, ended)
	var thread string = session.thread
	session.mutex.Unlock()
	var err error = session.link.call(callContext, "thread/compact/start", map[string]any{"threadId": thread}, nil)
	if err != nil {
		return err
	}
	select {
	case <-ended:
		return nil
	case <-session.link.done:
		return session.endedError(errConnectionClosed)
	case <-callContext.Done():
		return callContext.Err()
	}
}

// Status is the session's model and how full its context is.
func (session *CodexSession) Status() agent.Status {
	var status agent.Status
	status, _ = session.StatusWithContextTokens()
	return status
}

// StatusWithContextTokens reports status and whether its ContextTokens count
// was measured for the active model. A measured zero is valid even when
// ContextWindow is unknown.
func (session *CodexSession) StatusWithContextTokens() (agent.Status, bool) {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	var status agent.Status = session.status
	select {
	case <-session.link.done:
	case <-session.server.process.Exited():
	default:
		if !session.stopped {
			return status, session.fillKnown
		}
	}
	status.ContextTokens = 0
	status.ContextWindow = 0
	return status, false
}

// Stop ends the app-server.
func (session *CodexSession) Stop() {
	var stop func() = func() {
		session.mutex.Lock()
		session.stopped = true
		session.mutex.Unlock()
		_ = session.server.input.Close()
		session.server.process.Stop(stopGrace)
	}
	session.stopOnce.Do(stop)
}

// itemNotice is item/started's and item/completed's payload.
type itemNotice struct {
	ThreadIdentifier string          `json:"threadId"`
	TurnIdentifier   string          `json:"turnId"`
	Item             json.RawMessage `json:"item"`
}

// turnNotice is turn/started's and turn/completed's payload.
type turnNotice struct {
	ThreadIdentifier string `json:"threadId"`
	Turn             struct {
		Identifier string `json:"id"`
		Status     string `json:"status"`
		Error      *struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"turn"`
}

// usageNotice is thread/tokenUsage/updated's payload.
type usageNotice struct {
	TurnIdentifier   string `json:"turnId"`
	ThreadIdentifier string `json:"threadId"`
	TokenUsage       struct {
		Last               tokenBreakdown `json:"last"`
		Total              tokenBreakdown `json:"total"`
		ModelContextWindow *int           `json:"modelContextWindow"`
	} `json:"tokenUsage"`
}

// tokenBreakdown is one count of tokens.
type tokenBreakdown struct {
	InputTokens           *int `json:"inputTokens"`
	OutputTokens          *int `json:"outputTokens"`
	ReasoningOutputTokens int  `json:"reasoningOutputTokens"`
	TotalTokens           int  `json:"totalTokens"`
}

// fill distinguishes absent counts from an explicit zero.
func (tokens tokenBreakdown) fill() (int, bool) {
	var count int
	var part *int
	for _, part = range []*int{tokens.InputTokens, tokens.OutputTokens} {
		if part != nil {
			if *part < 0 || count+*part < 0 {
				return 0, false
			}
			count += *part
		}
	}
	return count, tokens.InputTokens != nil || tokens.OutputTokens != nil
}

// notified folds one notification into the session.
func (session *CodexSession) notified(method string, parameters json.RawMessage) {
	switch method {
	case "turn/started":
		session.turnStarted(parameters)
	case "item/started", "item/completed":
		session.itemNoticed(method == "item/completed", parameters)
	case "turn/completed":
		session.turnCompleted(parameters)
	case "thread/tokenUsage/updated":
		session.usageUpdated(parameters)
	case "thread/compacted":
		session.compacted()
	case "mcpServer/oauthLogin/completed":
		session.signInCompleted(parameters)
	}
}

// turnFor is the turn identifier names: the asked one once turn/start has
// answered its identifier, one already seen, or a new one the agent runs
// by itself; Ask takes over one seen before turn/start answered. Called
// with the mutex held.
func (session *CodexSession) turnFor(identifier string) (*runningTurn, bool) {
	if session.asked != nil && session.asked.identifier != "" && session.asked.identifier == identifier {
		return session.asked, false
	}
	var other *runningTurn = session.others[identifier]
	if other != nil {
		return other, false
	}
	other = &runningTurn{identifier: identifier}
	session.others[identifier] = other
	return other, true
}

// observeTurn orders turns by first observation, whether notification or
// reply. A replay cannot make a superseded turn current. Called under lock.
func (session *CodexSession) observeTurn(running *runningTurn) {
	var identifier string = running.identifier
	if identifier == "" || session.seenTurns[identifier] != 0 {
		return
	}
	var pending *earlyReport = session.pendingUsage[identifier]
	delete(session.pendingUsage, identifier)
	if pending != nil {
		running.order = pending.order
		var increment reasoningSample
		for _, increment = range pending.increments {
			session.recordReasoning(increment.order, running, increment.total, false)
		}
		if running.order > session.latestOrder {
			// Claim only unnamed increments received after this candidate.
			var sample reasoningRange
			for _, sample = range session.reasoning {
				if sample.owner == nil && sample.provisional && running.order < sample.order {
					session.recordReasoning(running.order, running, sample.total, true)
				}
			}
		}
	} else {
		running.order = session.nextObservation()
	}
	session.seenTurns[identifier] = running.order
	if running.order <= session.latestOrder {
		return
	}
	if session.asked != nil {
		session.asked.pendingWindow = nil
	}
	session.latestOrder = running.order
	session.latestTurn = identifier
	if pending != nil {
		if pending.requiresConfirmation && !session.awaitingModel {
			session.status.ContextTokens, session.fillKnown, session.status.ContextWindow = 0, false, 0
			return
		}
		session.acceptWindow(pending.usage)
	}
}

// turnStarted notes a turn the agent begins by itself.
func (session *CodexSession) turnStarted(parameters json.RawMessage) {
	var notice turnNotice
	if json.Unmarshal(parameters, &notice) != nil {
		return
	}
	session.mutex.Lock()
	var began bool
	var running *runningTurn
	running, began = session.turnFor(notice.Turn.Identifier)
	if notice.ThreadIdentifier == session.thread {
		session.observeTurn(running)
	}
	var told func(running bool) = session.onTurnByItself
	session.mutex.Unlock()
	if began && told != nil {
		told(true)
	}
}

// itemNoticed adds an item's step to its turn.
func (session *CodexSession) itemNoticed(completed bool, parameters json.RawMessage) {
	var notice itemNotice
	if json.Unmarshal(parameters, &notice) != nil {
		return
	}
	var item threadItem
	if json.Unmarshal(notice.Item, &item) != nil {
		return
	}
	session.mutex.Lock()
	var running *runningTurn
	running, _ = session.turnFor(notice.TurnIdentifier)
	var steps []agent.Step = stepsOf(item, completed)
	if completed && item.Type == "agentMessage" && strings.TrimSpace(item.Text) != "" {
		running.finalText = item.Text
	}
	if completed && item.Type == "contextCompaction" {
		session.endCompactions()
	}
	var step agent.Step
	for _, step = range steps {
		step.ThinkingTokens = running.turn.ThinkingTokens
		running.turn.Steps = append(running.turn.Steps, step)
	}
	var progress agent.ProgressReport = running.progress
	var snapshot agent.Turn = snapshotOf(running.turn)
	session.mutex.Unlock()
	if len(steps) > 0 && progress != nil {
		progress(snapshot)
	}
}

// turnCompleted ends a turn: the asked one goes to its Ask, another to
// OnUnaskedTurn.
func (session *CodexSession) turnCompleted(parameters json.RawMessage) {
	var notice turnNotice
	if json.Unmarshal(parameters, &notice) != nil {
		return
	}
	session.mutex.Lock()
	var running *runningTurn
	running, _ = session.turnFor(notice.Turn.Identifier)
	var turn agent.Turn = snapshotOf(running.turn)
	turn.EndedAt = time.Now()
	switch notice.Turn.Status {
	case "completed":
		turn.Text = running.finalText
	case "interrupted":
		turn.Failed = true
		turn.Text = "interrupted"
	default:
		turn.Failed = true
		turn.Text = "the turn failed"
		if notice.Turn.Error != nil && notice.Turn.Error.Message != "" {
			turn.Text = notice.Turn.Error.Message
		}
	}
	var askedTurn bool = running == session.asked
	if askedTurn {
		// The reader can receive more usage before Ask wakes up.
		session.asked = nil
	} else {
		delete(session.others, running.identifier)
	}
	var unasked func(origin string, turn agent.Turn) = session.onUnaskedTurn
	session.finishReasoning(running, askedTurn || unasked != nil)
	var told func(running bool) = session.onTurnByItself
	session.mutex.Unlock()
	if askedTurn {
		running.ended <- turn
		return
	}
	if told != nil {
		told(false)
	}
	if unasked != nil {
		unasked(running.origin, turn)
	}
}

// usageUpdated keeps the context's fill and the turns' reasoning.
func (session *CodexSession) usageUpdated(parameters json.RawMessage) {
	var notice usageNotice
	if json.Unmarshal(parameters, &notice) != nil {
		return
	}
	session.mutex.Lock()
	defer session.mutex.Unlock()
	if session.thread == "" || notice.ThreadIdentifier != session.thread {
		return
	}
	var identifier string = notice.TurnIdentifier
	if identifier != "" && session.seenTurns[identifier] == 0 {
		var pending *earlyReport = session.pendingUsage[identifier]
		if pending == nil {
			pending = &earlyReport{order: session.nextObservation()}
			session.pendingUsage[identifier] = pending
		}
		var previous int
		if pending.usage != nil {
			previous = pending.usage.TokenUsage.Total.ReasoningOutputTokens
		}
		var total int = notice.TokenUsage.Total.ReasoningOutputTokens
		if total > previous {
			pending.increments = append(pending.increments, reasoningSample{order: session.nextObservation(), total: total})
		} else {
			notice.TokenUsage.Total.ReasoningOutputTokens = previous
		}
		pending.requiresConfirmation = session.awaitingModel
		pending.usage = &notice
		return
	}
	var provisional bool
	if identifier == "" {
		provisional = session.replacePendingWindows(&notice)
		identifier = session.latestTurn
	}
	var running *runningTurn = session.activeTurn(identifier)
	var order uint64 = session.seenTurns[identifier]
	var total int = notice.TokenUsage.Total.ReasoningOutputTokens
	// Reasoning belongs to the first reporter of an increase. A start
	// establishes context order only. Smaller late samples can still
	// identify an earlier turn's share of a later estimate.
	if provisional || running != nil {
		order = session.nextObservation()
	}
	session.recordReasoning(order, running, total, provisional)
	if identifier == session.latestTurn {
		session.acceptWindow(&notice)
	}
}

// nextObservation orders events under the session lock.
func (session *CodexSession) nextObservation() uint64 {
	session.observation++
	return session.observation
}

// activeTurn finds a confirmed running owner under the session lock.
func (session *CodexSession) activeTurn(identifier string) *runningTurn {
	if identifier != "" && session.asked != nil && session.asked.identifier == identifier {
		return session.asked
	}
	return session.others[identifier]
}

// replacePendingWindows preserves first observation order but uses the
// model state at replacement. Without a running owner the next confirmed
// candidate can claim the unnamed increment alongside its named total.
func (session *CodexSession) replacePendingWindows(notice *usageNotice) bool {
	var active bool = session.activeTurn(session.latestTurn) != nil
	var total int = notice.TokenUsage.Total.ReasoningOutputTokens
	var candidate *earlyReport
	var matched bool
	for _, candidate = range session.pendingUsage {
		if candidate.order <= session.latestOrder {
			continue
		}
		var replacement usageNotice = *notice
		replacement.TokenUsage.Total = candidate.usage.TokenUsage.Total
		candidate.usage = &replacement
		candidate.requiresConfirmation = session.awaitingModel
		if !active || replacement.TokenUsage.Total.ReasoningOutputTokens == total {
			matched = true
		}
	}
	return matched
}

// reasoningRange assigns the increment since the preceding cumulative
// sample to one turn. Order zero reserves an already delivered estimate.
type reasoningRange struct {
	total       int
	order       uint64
	owner       *runningTurn
	provisional bool
	firstStep   int
}

// finishReasoning freezes only increments actually delivered to a caller.
// A completed turn without a callback can still yield to a late sample.
func (session *CodexSession) finishReasoning(running *runningTurn, delivered bool) {
	var index int
	// An undelivered estimate can only yield to an earlier live turn.
	var earliestLive uint64 = session.observation + 1
	var earliestPending uint64 = earliestLive
	var highestPending int
	var pending *earlyReport
	for _, pending = range session.pendingUsage {
		if len(pending.increments) > 0 {
			earliestPending = min(earliestPending, pending.increments[0].order)
			highestPending = max(highestPending, pending.increments[len(pending.increments)-1].total)
		}
	}
	var other *runningTurn
	for _, other = range session.others {
		if other.order != 0 {
			earliestLive = min(earliestLive, other.order)
		}
	}
	if session.asked != nil && session.asked != running && session.asked.order != 0 {
		earliestLive = min(earliestLive, session.asked.order)
	}
	var lower int
	for index = range session.reasoning {
		var sample *reasoningRange = &session.reasoning[index]
		if sample.owner == running {
			sample.owner = nil
			if delivered {
				sample.order = 0
			}
		}
		// An unresolved ID can only split ranges containing its samples.
		// A stale ID must not keep the entire later thread history alive.
		var claimable bool = sample.order > earliestPending && (sample.provisional || lower < highestPending)
		lower = sample.total
		if sample.owner == nil && sample.order <= earliestLive && !claimable {
			sample.order = 0
			sample.provisional = false
		}
	}
	// Consecutive delivered intervals share a single upper boundary.
	var kept int
	for index = range session.reasoning {
		if kept > 0 && session.reasoning[kept-1].order == 0 && session.reasoning[index].order == 0 {
			kept--
		}
		session.reasoning[kept] = session.reasoning[index]
		kept++
	}
	clear(session.reasoning[kept:])
	session.reasoning = session.reasoning[:kept]
	// No future start can claim tokens already returned to callers.
	if kept > 0 && session.reasoning[0].order == 0 {
		var deliveredThrough int = session.reasoning[0].total
		for _, pending = range session.pendingUsage {
			for len(pending.increments) > 0 && pending.increments[0].total <= deliveredThrough {
				pending.increments = pending.increments[1:]
			}
			if len(pending.increments) == 0 {
				pending.increments = nil
			}
		}
	}
}

// recordReasoning attributes only confirmed increments. A late earlier
// sample can split a later owner's estimate until that estimate is delivered.
func (session *CodexSession) recordReasoning(order uint64, running *runningTurn, total int, provisional bool) {
	if total <= 0 {
		return
	}
	var index int = sort.Search(len(session.reasoning), func(index int) bool { return session.reasoning[index].total >= total })
	var start int
	if index > 0 {
		start = session.reasoning[index-1].total
	}
	var sample reasoningRange = reasoningRange{total: total, order: order, owner: running, provisional: provisional}
	if running != nil {
		sample.firstStep = len(running.turn.Steps)
	}
	if index < len(session.reasoning) {
		var prior *reasoningRange = &session.reasoning[index]
		var equal bool = prior.total == total
		// Repeated totals add nothing. A pending named report can confirm
		// an unnamed increment, but never change an emitted callback.
		var confirms bool = equal && prior.provisional && running != nil && (prior.owner != nil && !provisional || prior.owner == nil && running.order < prior.order)
		if confirms && prior.owner == nil {
			// Claim the increment at its report time. Backdating it to
			// the start would swallow intervening named increases.
			sample.order = prior.order
		}
		if confirms && prior.owner == running && running != nil {
			prior.provisional = false
			return
		}
		var earlier bool = order < prior.order && (running != nil || !equal)
		if running != nil {
			// A late lower sample can split an estimate. An exact
			// repeat must use report order even if its turn began first.
			earlier = (earlier || !equal && running.order < prior.order) && total > running.lastTotal
		}
		if order == 0 || prior.order == 0 || (!confirms && !earlier) {
			return
		}
		if prior.owner != nil {
			prior.owner.subtractReasoning(prior.firstStep, total-start)
		}
		if equal {
			session.reasoning[index] = sample
		} else {
			session.reasoning = slices.Insert(session.reasoning, index, sample)
		}
	} else {
		session.reasoning = append(session.reasoning, sample)
	}
	if running != nil {
		running.lastTotal = max(running.lastTotal, total)
		running.turn.ThinkingTokens += total - start
	}
}

// subtractReasoning keeps the final steps consistent with their turn.
func (running *runningTurn) subtractReasoning(firstStep, delta int) {
	running.turn.ThinkingTokens = max(0, running.turn.ThinkingTokens-delta)
	var index int
	for index = firstStep; index < len(running.turn.Steps); index++ {
		var step *agent.Step = &running.turn.Steps[index]
		step.ThinkingTokens = max(0, step.ThinkingTokens-delta)
	}
}

// acceptWindow holds a switched model's measurement until the reply
// confirms the current turn. Unnamed reports cannot confirm capacity.
func (session *CodexSession) acceptWindow(notice *usageNotice) {
	if !session.awaitingModel {
		session.recordWindow(notice)
		return
	}
	if session.asked != nil {
		if notice.TurnIdentifier == "" {
			notice.TokenUsage.ModelContextWindow = nil
		}
		session.asked.pendingWindow = notice
	}
}

// recordWindow replaces both measurements together under the session lock.
func (session *CodexSession) recordWindow(notice *usageNotice) {
	session.status.ContextTokens, session.fillKnown = notice.TokenUsage.Last.fill()
	session.status.ContextWindow = 0
	if notice.TokenUsage.ModelContextWindow != nil && *notice.TokenUsage.ModelContextWindow > 0 {
		session.status.ContextWindow = *notice.TokenUsage.ModelContextWindow
	}
}

// compacted ends every compaction waited for.
func (session *CodexSession) compacted() {
	session.mutex.Lock()
	defer session.mutex.Unlock()
	session.endCompactions()
}

// endCompactions tells each compaction waited for that it ended. Called
// with the mutex held.
func (session *CodexSession) endCompactions() {
	var ended chan struct{}
	for _, ended = range session.compactions {
		ended <- struct{}{}
	}
	session.compactions = nil
}

// snapshotOf is a copy of turn whose lists its later steps do not change.
func snapshotOf(turn agent.Turn) agent.Turn {
	turn.Steps = append([]agent.Step(nil), turn.Steps...)
	turn.Steered = append([]string(nil), turn.Steered...)
	return turn
}

// refuseRequest answers a request the app-server makes: every approval
// declined, every question to a person answered with nothing, as a bot has
// no one to ask; anything else refused as not supported.
func refuseRequest(method string, parameters json.RawMessage) (any, *rpcError) {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return map[string]any{"decision": "decline"}, nil
	case "execCommandApproval", "applyPatchApproval":
		return map[string]any{"decision": "denied"}, nil
	case "mcpServer/elicitation/request":
		return map[string]any{"action": "decline"}, nil
	case "item/tool/requestUserInput":
		return map[string]any{"answers": map[string]any{}}, nil
	}
	return nil, &rpcError{Code: -32601, Message: "botkit answers no " + method}
}
