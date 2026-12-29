// A Claude Code session: its process started, each question asked as a
// turn, the turn's frames read back, and the session's controls.

// Package claudecode runs Claude Code behind the agent contract: one
// resident `claude -p` process per session, started through its launcher,
// driven over stream-json on standard input and output
// (docs/botkit-design.md §Agent harnesses).
package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/internal/subprocess"
)

// How long a control request may wait for its answer, and how long a
// stopping session is given to end by itself once its input is closed.
const (
	controlTimeout time.Duration = 30 * time.Second
	stopGrace      time.Duration = 10 * time.Second
)

// ErrSessionEnded is returned to a question asked of a session whose process
// has exited.
var ErrSessionEnded error = errors.New("the Claude Code session has ended")

// ClaudeStarter starts Claude Code sessions.
type ClaudeStarter struct {
	// SecretKey, when set, is the Claude API key every session of a Claude
	// launcher runs on, given as ANTHROPIC_API_KEY; empty, each runs on its
	// launcher's sign-in (BotDevTeam's docs/claude-api-key-design.md).
	SecretKey string
	// Plugins lists a launcher profile's plugins, to turn them off in a lean
	// session (lean.go); nil is LauncherPlugins.
	Plugins PluginLister
	// Launchers resolves a request's Launcher into its command and
	// environment; nil is agent.PlainLaunchers.
	Launchers agent.Launchers
}

// defaultProgram is the program a request naming no launcher runs.
const defaultProgram string = "claude"

// programOf is the program that runs launcherName: its command, or Claude
// Code's own program when it names none.
func programOf(launchers agent.Launchers, launcherName string) string {
	var program string = launchers.Command(launcherName)
	if program == "" {
		return defaultProgram
	}
	return program
}

// Start spawns the launcher in the request's folder and returns the session.
func (starter ClaudeStarter) Start(request agent.SessionRequest) (agent.Session, error) {
	var launchers agent.Launchers = agent.LaunchersOr(starter.Launchers)
	if launchers.Provider(request.Launcher) == agent.ProviderOpenCode {
		return nil, fmt.Errorf("%s is an OpenCode launcher: Claude Code does not run it", request.Launcher)
	}
	var plugins PluginLister = starter.Plugins
	if plugins == nil {
		plugins = LauncherPlugins{Launchers: launchers}
	}
	return startSession(request, starter.SecretKey, plugins, launchers)
}

// ClaudeSession is one resident Claude Code process.
type ClaudeSession struct {
	process *subprocess.OwnedProcess
	input   io.WriteCloser

	// writeMutex keeps two lines from interleaving on standard input.
	writeMutex sync.Mutex

	// now, when set, stands in for time.Now where a turn's end is stamped,
	// for tests; set before the session reads its output.
	now func() time.Time

	// stateMutex guards everything below it.
	stateMutex            sync.Mutex
	status                agent.Status
	turnEnded             chan agent.Turn
	pendingControls       map[string]chan controlResponse
	nextRequestIdentifier int
	// askWaiting is true while an Ask waits for its turn's result; a result
	// that arrives while none waits is no answer to any question.
	askWaiting bool
	// askOrigin is the origin of the question being answered.
	askOrigin string
	// askProgress receives the asked turn so far; current is that turn, or
	// the turn Claude Code runs by itself, as it is built.
	askProgress agent.ProgressReport
	current     agent.Turn
	// taskOrigins maps each background task to the origin of the turn that
	// started it.
	taskOrigins map[string]string
	// steered maps each message steered in and not yet answered, by its
	// uuid, to its origin.
	steered map[string]string
	// givenUp are the messages steered in that no turn answered as a
	// question waited for them (waitForWokenTurns), told on the next
	// asked turn's Unanswered.
	givenUp []string
	// unclaimedReports are, in order, the reports of such tasks that came
	// while no question waited, not yet taken up by a turn Claude Code ran
	// by itself.
	unclaimedReports []taskReport
	// wokenTurnRunning is true from the first frame of a turn Claude Code
	// runs by itself to its result.
	wokenTurnRunning bool
	// onUnaskedTurn receives turns no question asked for.
	onUnaskedTurn func(origin string, turn agent.Turn)
	// onTurnByItself is told as a turn Claude Code runs by itself begins and
	// ends; nil, no one is.
	onTurnByItself func(running bool)
	// onCallUsage is told each main-conversation call's tokens, once.
	onCallUsage func(usage agent.CallUsage)
	// mcpSigningIn is the MCP server a sign-in was started for and not yet
	// finished; empty when none (mcp.go).
	mcpSigningIn string
}

// arguments are the command-line arguments for request.
func arguments(request agent.SessionRequest, launchers agent.Launchers) ([]string, error) {
	var collected []string = []string{
		"--print",
		"--output-format", "stream-json",
		"--verbose",
		"--input-format", "stream-json",
		// Each result names the user messages its turn answered, steered
		// ones among them (Steer).
		"--replay-user-messages",
		"--dangerously-skip-permissions",
	}
	if request.Continue {
		collected = append(collected, "--continue")
	}
	if strings.TrimSpace(request.Instructions) != "" {
		collected = append(collected, "--append-system-prompt", request.Instructions)
	}
	var servers map[string]any = map[string]any{}
	if isLean(request, launchers) || isStrict(request, launchers) {
		var name string
		var server map[string]any
		for name, server = range request.MCPServers {
			servers[name] = server
		}
	}
	if request.ToolServer != nil {
		servers[request.ToolServer.Name] = map[string]any{"command": request.ToolServer.Command, "args": request.ToolServer.Arguments}
	}
	if len(servers) > 0 {
		var configuration []byte
		var err error
		configuration, err = json.Marshal(map[string]any{"mcpServers": servers})
		if err != nil {
			return nil, fmt.Errorf("claude: encoding the tool server's configuration: %w", err)
		}
		collected = append(collected, "--mcp-config", string(configuration))
	}
	// A Codex launcher takes neither of Claude's flags.
	if !(launchers.Provider(request.Launcher) == agent.ProviderCodex) {
		if request.Model != "" {
			collected = append(collected, "--model", request.Model)
		}
		if request.Effort != "" {
			collected = append(collected, "--effort", request.Effort)
		}
	}
	if request.LockedDown {
		collected = append(collected, "--tools", "", "--strict-mcp-config", "--setting-sources", "")
	}
	if isStrict(request, launchers) {
		collected = append(collected, "--strict-mcp-config")
	}
	return collected, nil
}

// apiKeyVariable is the environment variable Claude Code reads an API key from.
const secretKeyVariable string = "ANTHROPIC_API_KEY"

// sessionEnvironment is the provider's environment without CLAUDECODE and without
// any API key it inherited, a kept launcher's profile folder set
// (launcher.Environment), then the request's variables, then secretKey for a
// Claude launcher when one is given: the key reaches a session only from
// claude_auth, never from the provider's own environment.
func sessionEnvironment(request agent.SessionRequest, secretKey string, launchers agent.Launchers) []string {
	var environment []string = environmentWithout(environmentWithout(os.Environ(), "CLAUDECODE"), secretKeyVariable)
	environment = launchers.Environment(request.Launcher, environment)
	environment = append(environment, request.Environment...)
	if secretKey != "" && !(launchers.Provider(request.Launcher) == agent.ProviderCodex) {
		environment = append(environment, secretKeyVariable+"="+secretKey)
	}
	return environment
}

// startSession spawns the session's process and starts reading its
// output; secretKey, when set, is the API key it runs on; plugins lists the
// profile's plugins for a lean session.
func startSession(request agent.SessionRequest, secretKey string, plugins PluginLister,
	launchers agent.Launchers) (*ClaudeSession, error) {
	var collected []string
	var err error
	collected, err = arguments(request, launchers)
	if err != nil {
		return nil, err
	}
	var environment []string = sessionEnvironment(request, secretKey, launchers)
	var settings []string
	settings, err = settingsArguments(request, environment, plugins, launchers)
	if err != nil {
		return nil, err
	}
	collected = append(collected, settings...)
	var program string = programOf(launchers, request.Launcher)
	var command *exec.Cmd = exec.Command(program, collected...)
	command.Dir = request.WorkingFolder
	command.Env = environment

	var input io.WriteCloser
	input, err = command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("claude: the input pipe: %w", err)
	}
	var outputReader *os.File
	var outputWriter *os.File
	outputReader, outputWriter, err = os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("claude: the output pipe: %w", err)
	}
	command.Stdout = outputWriter

	var process *subprocess.OwnedProcess
	process, err = subprocess.Start(command)
	outputWriter.Close()
	if err != nil {
		outputReader.Close()
		return nil, fmt.Errorf("claude: starting %s: %w", request.Launcher, err)
	}
	var session *ClaudeSession = &ClaudeSession{
		process:         process,
		input:           input,
		turnEnded:       make(chan agent.Turn, 1),
		pendingControls: map[string]chan controlResponse{},
		taskOrigins:     map[string]string{},
		steered:         map[string]string{},
		onUnaskedTurn:   request.OnUnaskedTurn,
		onTurnByItself:  request.OnTurnByItself,
		onCallUsage:     request.OnCallUsage,
	}
	var readOutput func() = func() {
		defer outputReader.Close()
		session.readFrames(outputReader)
	}
	go readOutput()
	return session, nil
}

// Ask sends question as a user message and waits for the turn's result.
func (session *ClaudeSession) Ask(origin string, question string, progress agent.ProgressReport) (agent.Turn, error) {
	var line []byte
	var err error
	line, err = encodeUserMessage(question)
	if err != nil {
		return agent.Turn{}, err
	}
	session.waitForWokenTurns()
	session.stateMutex.Lock()
	session.askWaiting = true
	session.askOrigin = origin
	session.askProgress = progress
	session.current = agent.Turn{}
	session.stateMutex.Unlock()
	var stopWaiting func() = func() {
		session.stateMutex.Lock()
		session.askWaiting = false
		session.askProgress = nil
		session.stateMutex.Unlock()
	}
	defer stopWaiting()
	err = session.write(line)
	if err != nil {
		return agent.Turn{}, err
	}
	var turn agent.Turn
	select {
	case turn = <-session.turnEnded:
		return turn, nil
	case <-session.process.Exited():
		return agent.Turn{}, session.endedError()
	}
}

// Steer writes question into the session as a user message under id, a
// uuid. Claude Code reads it at the running turn's next step; the result
// of the turn that answers it names id (user_message_uuids), and so does
// that turn's Steered. One the running turn's result does not name gets a
// turn of its own next, told as a turn no question asked for, from origin.
// The asked turn names it in Unanswered when it failed or was stopped, and
// the next asked turn does when its own turn does not come.
func (session *ClaudeSession) Steer(origin string, identifier string, question string) error {
	var line []byte
	var err error
	line, err = encodeSteeredMessage(identifier, question)
	if err != nil {
		return err
	}
	session.stateMutex.Lock()
	session.steered[identifier] = origin
	session.stateMutex.Unlock()
	err = session.write(line)
	if err != nil {
		session.stateMutex.Lock()
		delete(session.steered, identifier)
		session.stateMutex.Unlock()
	}
	return err
}

// Interrupt asks Claude Code to stop the running turn, and any queued.
func (session *ClaudeSession) Interrupt(callContext context.Context) error {
	var err error
	_, err = session.control(callContext, map[string]any{"subtype": "interrupt", "cancel_queued": true})
	return err
}

// SwitchModel changes the model for the turns that follow.
func (session *ClaudeSession) SwitchModel(callContext context.Context, model string) (string, error) {
	var answer controlResponse
	var err error
	answer, err = session.control(callContext, map[string]any{"subtype": "set_model", "model": model})
	if err != nil {
		return "", err
	}
	var reported struct {
		Model string `json:"model"`
	}
	err = json.Unmarshal(answer.Response, &reported)
	if err != nil || reported.Model == "" {
		reported.Model = model
	}
	session.stateMutex.Lock()
	session.status.Model = reported.Model
	session.stateMutex.Unlock()
	return reported.Model, nil
}

// usageLimitWindows are the lengths of the limits get_usage names.
var usageLimitWindows map[string]time.Duration = map[string]time.Duration{
	"five_hour": 5 * time.Hour, "seven_day": 7 * 24 * time.Hour, "seven_day_opus": 7 * 24 * time.Hour,
}

// Usage asks Claude Code how much of its plan the account has spent, with
// the get_usage control request: the only place a --print session tells
// it. Claude Code calls it experimental, so everything read is optional.
func (session *ClaudeSession) Usage(callContext context.Context) (agent.Usage, error) {
	var answer controlResponse
	var err error
	answer, err = session.control(callContext, map[string]any{"subtype": "get_usage"})
	if err != nil {
		return agent.Usage{}, err
	}
	return parseUsage(answer.Response)
}

// parseUsage reads get_usage's answer: the subscription, and each named
// limit's utilization and reset time. Its rate_limits also hold entries
// that are no limit (lists, flags) and names Claude Code adds as it likes,
// so each limit is read on its own and anything else passed over.
func parseUsage(response json.RawMessage) (agent.Usage, error) {
	var reported struct {
		SubscriptionType string                     `json:"subscription_type"`
		RateLimits       map[string]json.RawMessage `json:"rate_limits"`
	}
	var err error = json.Unmarshal(response, &reported)
	if err != nil {
		return agent.Usage{}, fmt.Errorf("claude: reading get_usage's answer: %w", err)
	}
	var usage agent.Usage = agent.Usage{Plan: reported.SubscriptionType}
	var name string
	var raw json.RawMessage
	for name, raw = range reported.RateLimits {
		var window time.Duration
		var known bool
		window, known = usageLimitWindows[name]
		if !known {
			continue
		}
		var limit struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		}
		if json.Unmarshal(raw, &limit) != nil || limit.Utilization == nil {
			continue
		}
		var resets time.Time
		resets, _ = time.Parse(time.RFC3339Nano, limit.ResetsAt)
		usage.Limits = append(usage.Limits, agent.UsageLimit{Window: window, Percent: int(*limit.Utilization + 0.5), ResetsAt: resets})
	}
	var shortestFirst func(left int, right int) bool = func(left int, right int) bool {
		return usage.Limits[left].Window < usage.Limits[right].Window
	}
	sort.Slice(usage.Limits, shortestFirst)
	return usage, nil
}

// HasConversation asks Claude Code, with the export_conversation control
// request, whether the conversation the session took up holds anything: it
// answers the conversation as text, empty when there is none. Asked before
// any turn, it tells a --continue that found no conversation to continue
// from one that resumed one, wherever Claude Code keeps it.
func (session *ClaudeSession) HasConversation(callContext context.Context) (bool, error) {
	var answer controlResponse
	var err error
	answer, err = session.control(callContext, map[string]any{"subtype": "export_conversation"})
	if err != nil {
		return false, err
	}
	return parseConversationExport(answer.Response)
}

// parseConversationExport reads export_conversation's answer: whether the
// conversation's text holds anything. An answer without its text is an
// error, never taken as an empty conversation.
func parseConversationExport(response json.RawMessage) (bool, error) {
	var exported struct {
		Text *string `json:"text"`
	}
	var err error = json.Unmarshal(response, &exported)
	if err != nil {
		return false, fmt.Errorf("claude: reading export_conversation's answer: %w", err)
	}
	if exported.Text == nil {
		return false, errors.New("claude: export_conversation answered no text")
	}
	return strings.TrimSpace(*exported.Text) != "", nil
}

// Status reports the model and how full the context is.
func (session *ClaudeSession) Status() agent.Status {
	session.stateMutex.Lock()
	defer session.stateMutex.Unlock()
	return session.status
}

// Stop closes the session's input, which ends Claude Code once it has
// finished writing, and ends the process group if it has not within the
// grace period.
func (session *ClaudeSession) Stop() {
	session.writeMutex.Lock()
	session.input.Close()
	session.writeMutex.Unlock()
	var timer *time.Timer = time.NewTimer(stopGrace)
	defer timer.Stop()
	select {
	case <-session.process.Exited():
	case <-timer.C:
	}
	session.process.Stop(stopGrace)
}

// wokenTurnWait bounds how long a question waits for turns Claude Code is
// running by itself to end; past it, they are taken as folded elsewhere. A
// variable, so a test can shorten it.
var wokenTurnWait time.Duration = 2 * time.Minute

// foldedReportWait is how long a question waits for a turn of its own for a
// report that came during a woken turn; past it, with no such turn begun,
// the report is taken as folded into that turn. A variable, so a test can
// shorten it.
var foldedReportWait time.Duration = 10 * time.Second

// waitForWokenTurns holds a question until the turns Claude Code runs by
// itself have ended, so a woken turn's result is never taken for the
// question's answer, nor the answer sent where the woken turn's work began.
// A message steered in that the last turn did not answer gets such a turn,
// so it is waited for too; past wokenTurnWait it is given up.
func (session *ClaudeSession) waitForWokenTurns() {
	var started time.Time = time.Now()
	for {
		session.stateMutex.Lock()
		var waited time.Duration = time.Since(started)
		var steering bool = len(session.steered) > 0
		var wakes bool = session.wokenTurnRunning || steering || slices.ContainsFunc(session.unclaimedReports, taskReport.wakesATurn)
		var pending int = len(session.unclaimedReports)
		var giveUp bool = (wakes && waited > wokenTurnWait) || (!wakes && waited > foldedReportWait)
		if pending == 0 && !session.wokenTurnRunning && !steering {
			session.stateMutex.Unlock()
			return
		}
		if giveUp {
			log.Printf("claude: %d background reports and %d steered messages had no turn of their own; asking anyway",
				pending, len(session.steered))
			session.givenUp = append(session.givenUp, session.forgetSteered()...)
			session.unclaimedReports = nil
			session.wokenTurnRunning = false
			session.stateMutex.Unlock()
			return
		}
		session.stateMutex.Unlock()
		select {
		case <-session.process.Exited():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// control sends a control request and waits for its answer.
func (session *ClaudeSession) control(callContext context.Context, request map[string]any) (controlResponse, error) {
	return session.controlWithin(callContext, request, controlTimeout)
}

// controlWithin sends a control request and waits up to timeout for its
// answer.
func (session *ClaudeSession) controlWithin(callContext context.Context, request map[string]any, timeout time.Duration) (controlResponse, error) {
	session.stateMutex.Lock()
	session.nextRequestIdentifier++
	var requestIdentifier string = "devteam-" + strconv.Itoa(session.nextRequestIdentifier)
	var answered chan controlResponse = make(chan controlResponse, 1)
	session.pendingControls[requestIdentifier] = answered
	session.stateMutex.Unlock()
	var forget func() = func() {
		session.stateMutex.Lock()
		delete(session.pendingControls, requestIdentifier)
		session.stateMutex.Unlock()
	}
	defer forget()

	var line []byte
	var err error
	line, err = json.Marshal(map[string]any{"type": "control_request", "request_id": requestIdentifier, "request": request})
	if err != nil {
		return controlResponse{}, fmt.Errorf("claude: encoding a %v request: %w", request["subtype"], err)
	}
	err = session.write(append(line, '\n'))
	if err != nil {
		return controlResponse{}, err
	}
	var timer *time.Timer = time.NewTimer(timeout)
	defer timer.Stop()
	var answer controlResponse
	select {
	case answer = <-answered:
		if answer.Subtype != "success" {
			return answer, fmt.Errorf("claude: %v refused: %s", request["subtype"], answer.Error)
		}
		return answer, nil
	case <-callContext.Done():
		return controlResponse{}, callContext.Err()
	case <-timer.C:
		return controlResponse{}, fmt.Errorf("claude: %v: %w (%s)", request["subtype"], agent.ErrNoAnswer, timeout)
	case <-session.process.Exited():
		return controlResponse{}, session.endedError()
	}
}

// write sends one line to Claude Code's standard input.
func (session *ClaudeSession) write(line []byte) error {
	session.writeMutex.Lock()
	defer session.writeMutex.Unlock()
	var err error
	_, err = session.input.Write(line)
	if err != nil {
		return fmt.Errorf("claude: writing to the session: %w (%v)", err, session.endedError())
	}
	return nil
}

// readFrames reads every output line until the process closes its output,
// keeping the status and handing results and control answers to whoever
// waits for them.
func (session *ClaudeSession) readFrames(output io.Reader) {
	var reader *bufio.Reader = bufio.NewReader(output)
	var turnFailedToDecode bool
	var byItself bool
	// Told as the frames show it, without the lock, so the receiver may call
	// back in; a turn still running as the output closes has ended.
	var tellTurnByItself func(running bool) = func(running bool) {
		if running == byItself {
			return
		}
		byItself = running
		if session.onTurnByItself != nil {
			session.onTurnByItself(running)
		}
	}
	defer tellTurnByItself(false)
	// The call last told: an answer's content blocks come as frames of
	// their own, each repeating the call's message ID and usage.
	var lastCall string
	var tellCallUsage func(decoded frame) = func(decoded frame) {
		var usage agent.CallUsage
		var call string
		var counted bool
		usage, call, counted = decoded.callUsage()
		if !counted || session.onCallUsage == nil || (call != "" && call == lastCall) {
			return
		}
		lastCall = call
		session.onCallUsage(usage)
	}
	for {
		var line []byte
		var err error
		line, err = reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			var decoded frame
			var decodeError error
			decoded, decodeError = decodeFrame(line)
			if decodeError != nil {
				log.Printf("claude: %v", decodeError)
				turnFailedToDecode = true
			} else {
				var report agent.ProgressReport
				var snapshot agent.Turn
				report, snapshot = session.handleFrame(decoded, turnFailedToDecode)
				// Told without the lock, so the receiver may call back in.
				if report != nil {
					report(snapshot)
				}
				tellCallUsage(decoded)
				session.stateMutex.Lock()
				var woken bool = session.wokenTurnRunning
				session.stateMutex.Unlock()
				tellTurnByItself(woken)
				if decoded.endsTurn() {
					turnFailedToDecode = false
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// handleFrame updates the status from one frame, and hands a turn's result
// or a control answer to its waiter. When the frame advanced an asked turn,
// it returns who to tell and the turn so far.
func (session *ClaudeSession) handleFrame(decoded frame, linesLost bool) (agent.ProgressReport, agent.Turn) {
	session.stateMutex.Lock()
	defer session.stateMutex.Unlock()
	var tokens int
	var counted bool
	tokens, counted = decoded.contextTokens()
	if counted {
		session.status.ContextTokens = tokens
	}
	var steps []agent.Step = decoded.progress()
	var thinking int
	var thought bool
	thinking, thought = decoded.thinkingTokens()
	if !session.askWaiting && (len(steps) > 0 || thought || decoded.startsTurn()) {
		session.wokenTurnRunning = true
	}
	if len(steps) > 0 || thought {
		session.current.ThinkingTokens += thinking
		session.addSteps(steps)
		if session.askWaiting && session.askProgress != nil {
			return session.askProgress, snapshotOf(session.current)
		}
		return nil, agent.Turn{}
	}
	if decoded.startsTurn() && decoded.Model != "" {
		session.status.Model = decoded.Model
	}
	if decoded.startsTurn() && decoded.SessionIdentifier != "" {
		session.status.SessionIdentifier = decoded.SessionIdentifier
	}
	var resets time.Time
	var limited bool
	resets, limited = decoded.limitedUntil()
	if limited {
		session.current.LimitedUntil = resets
		return nil, agent.Turn{}
	}
	if decoded.Type == "control_response" && decoded.Response != nil {
		var waiter chan controlResponse
		var waiting bool
		waiter, waiting = session.pendingControls[decoded.Response.RequestIdentifier]
		if waiting {
			// The waiter's channel holds one answer; a second for the same
			// request is not waited for, and must not block the reader.
			select {
			case waiter <- *decoded.Response:
			default:
			}
		}
		return nil, agent.Turn{}
	}
	var started agent.BackgroundTask
	var isStart bool
	started, isStart = decoded.startedTask()
	if isStart {
		if !session.askWaiting {
			return nil, agent.Turn{}
		}
		session.taskOrigins[started.Identifier] = session.askOrigin
		session.current.StartedTasks = append(session.current.StartedTasks, started)
		if session.askProgress != nil {
			return session.askProgress, snapshotOf(session.current)
		}
		return nil, agent.Turn{}
	}
	var reported agent.BackgroundTask
	var isReport bool
	reported, isReport = decoded.reportedTask()
	if isReport {
		var origin string
		var known bool
		origin, known = session.taskOrigins[reported.Identifier]
		if known {
			delete(session.taskOrigins, reported.Identifier)
			// Reported during an asked turn, it is folded into that turn,
			// which answers it. Reported between turns, Claude Code runs a
			// turn of its own for it; during a turn Claude Code runs by
			// itself, it may be folded into that turn or get one of its own,
			// which the turns that follow tell (claimReports).
			if session.askWaiting {
				session.current.ReportedTasks = append(session.current.ReportedTasks, reported)
			} else {
				session.unclaimedReports = append(session.unclaimedReports,
					taskReport{origin: origin, task: reported, wakes: !session.wokenTurnRunning})
			}
		}
		return nil, agent.Turn{}
	}
	if decoded.endsTurn() {
		var window int = decoded.contextWindow(session.status.Model)
		if window > 0 {
			session.status.ContextWindow = window
		}
		var turn agent.Turn = snapshotOf(session.current)
		// Stamped here, on the reader and under the lock, in the order the
		// output shows it, never where the turn is handed over
		// (BotDevTeam's docs/deterministic-workflow-design.md §A usage limit ends at the
		// bot's next activity).
		turn.EndedAt = session.clock()
		turn.Text = decoded.Result
		turn.Failed = decoded.turnFailed()
		var steeredFrom string
		turn.Steered, steeredFrom = session.answeredSteered(decoded.UserMessageUUIDs)
		// A message steered into an asked turn that failed, or was
		// stopped, gets no turn of its own: it is told unanswered, with
		// those given up before.
		if session.askWaiting {
			if turn.Failed {
				session.givenUp = append(session.givenUp, session.forgetSteered()...)
			}
			turn.Unanswered, session.givenUp = session.givenUp, nil
		}
		session.current = agent.Turn{}
		if turn.Failed && strings.TrimSpace(turn.Text) == "" {
			turn.Text = "the turn ended in an error (" + decoded.Subtype + ")"
		}
		// The result carries the final text whole: a lost line never
		// changes it, and the runner tells the loss only in a post it makes
		// anyway, never as a second copy of a text already posted.
		turn.OutputLost = linesLost
		// A result no Ask waits for — a turn Claude Code ran by itself when
		// background work finished — answers no question: handed to the next
		// Ask, it would put every answer after it one turn late. It goes to
		// onUnaskedTurn, with the origin of the turn that started the work.
		if !session.askWaiting {
			session.wokenTurnRunning = false
			var origin string
			origin, session.unclaimedReports, turn.ReportedTasks = claimReports(session.unclaimedReports)
			if origin == "" {
				origin = steeredFrom
			}
			if session.onUnaskedTurn == nil {
				log.Printf("claude: a turn ended with no question waiting for it; its result is left")
				return nil, agent.Turn{}
			}
			// Handed over without the lock: the receiver may call back in.
			var handOver func() = func() { session.onUnaskedTurn(origin, turn) }
			go handOver()
			return nil, agent.Turn{}
		}
		session.askWaiting = false
		session.turnEnded <- turn
	}
	return nil, agent.Turn{}
}

// clock is now, or the time it stands in for.
func (session *ClaudeSession) clock() time.Time {
	if session.now != nil {
		return session.now()
	}
	return time.Now()
}

// addSteps appends steps to the turn being built, each stamped with the
// reasoning so far; a failure takes the call its result names, and is left
// out when the turn has no such call, as a sub-agent's has not.
func (session *ClaudeSession) addSteps(steps []agent.Step) {
	var step agent.Step
	for _, step = range steps {
		step.ThinkingTokens = session.current.ThinkingTokens
		if step.Kind == agent.StepToolFailure {
			var call agent.ToolCall
			var found bool
			call, found = callNamed(session.current.Steps, step.Tool.Identifier)
			if !found {
				continue
			}
			step.Tool = call
		}
		session.current.Steps = append(session.current.Steps, step)
	}
}

// callNamed finds the tool call id names among steps.
func callNamed(steps []agent.Step, identifier string) (agent.ToolCall, bool) {
	var index int
	for index = len(steps) - 1; index >= 0; index-- {
		if steps[index].Kind == agent.StepToolCall && steps[index].Tool.Identifier == identifier {
			return steps[index].Tool, true
		}
	}
	return agent.ToolCall{}, false
}

// snapshotOf copies a turn, so the turn still being built is never shared.
func snapshotOf(turn agent.Turn) agent.Turn {
	turn.Steps = append([]agent.Step(nil), turn.Steps...)
	turn.StartedTasks = append([]agent.BackgroundTask(nil), turn.StartedTasks...)
	turn.ReportedTasks = append([]agent.BackgroundTask(nil), turn.ReportedTasks...)
	return turn
}

// endedError describes the session's process having ended, quoting what it
// said on standard error.
func (session *ClaudeSession) endedError() error {
	select {
	case <-session.process.Exited():
	default:
		return nil
	}
	var err error = session.process.Wait()
	if err == nil {
		return ErrSessionEnded
	}
	return fmt.Errorf("%w: %v", ErrSessionEnded, err)
}

// answeredSteered returns the steered messages among answered, a result's
// user message uuids, forgetting them, and the origin of the first; called
// with the state lock held.
func (session *ClaudeSession) answeredSteered(answered []string) ([]string, string) {
	var steered []string
	var origin string
	var identifier string
	for _, identifier = range answered {
		var from string
		var known bool
		from, known = session.steered[identifier]
		if !known {
			continue
		}
		delete(session.steered, identifier)
		steered = append(steered, identifier)
		if origin == "" {
			origin = from
		}
	}
	return steered, origin
}

// forgetSteered forgets every message steered in and not yet answered,
// and returns their ids; called with the state lock held.
func (session *ClaudeSession) forgetSteered() []string {
	var ids []string
	var identifier string
	for identifier = range session.steered {
		ids = append(ids, identifier)
	}
	slices.Sort(ids)
	clear(session.steered)
	return ids
}

// encodeSteeredMessage encodes question as one stream-json user message
// line under the uuid id.
func encodeSteeredMessage(identifier string, question string) ([]byte, error) {
	var message map[string]any = map[string]any{
		"type": "user",
		"uuid": identifier,
		"message": map[string]any{
			"role":    "user",
			"content": []map[string]string{{"type": "text", "text": question}},
		},
	}
	var line []byte
	var err error
	line, err = json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("claude: encoding a steered message: %w", err)
	}
	return append(line, '\n'), nil
}

// encodeUserMessage encodes question as one stream-json user message line.
func encodeUserMessage(question string) ([]byte, error) {
	var message map[string]any = map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": []map[string]string{{"type": "text", "text": question}},
		},
	}
	var line []byte
	var err error
	line, err = json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("claude: encoding a question: %w", err)
	}
	return append(line, '\n'), nil
}

// environmentWithout returns environment without the named variable: a
// session started from within Claude Code must not believe it is nested.
func environmentWithout(environment []string, name string) []string {
	var kept []string = make([]string, 0, len(environment))
	var entry string
	for _, entry = range environment {
		if strings.HasPrefix(entry, name+"=") {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}
