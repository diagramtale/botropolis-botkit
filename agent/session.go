// The agent contract: a session, its request, its turns and its usage.

// Package agent is the contract between a bot and the AI session that is its
// mind, its agent harness: what a session is asked, what a turn reports, and
// the controls every harness offers (docs/botkit-design.md §Agent
// harnesses). It imports nothing but the standard library, so a bot runs on
// Claude Code, OpenCode or Codex by configuration alone, and the code that
// drives a bot can be tested without a subprocess.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// SessionRequest is what a session is started with.
type SessionRequest struct {
	// Launcher is the program that starts the agent, by name or path; empty
	// runs the harness's own (claude, opencode, codex). A starter given
	// Launchers resolves it into its command and environment, as devteam
	// does for its profile launchers (claude-cobble).
	Launcher string
	// WorkingFolder is the session's folder. A bot's sessions live in its own
	// folder, so the most recent one there is the bot's.
	WorkingFolder string
	// Instructions are appended to the agent's system prompt: the bot's role.
	Instructions string
	// Continue resumes the most recent session in WorkingFolder, or starts a
	// new one when the folder has none. False starts fresh unless an exact
	// Codex thread is requested.
	Continue bool
	// CodexResumeThreadIdentifier requires this exact thread and Model,
	// overriding Continue. Nil leaves normal startup unchanged.
	CodexResumeThreadIdentifier *string
	// CodexRequireSupportedEffort rejects unsupported or unverified effort
	// on Codex startup and model switches.
	CodexRequireSupportedEffort bool
	// ToolServer is the MCP server offering the session the bot's own tools,
	// such as its Botropolis tools; nil offers none.
	ToolServer *ToolServer
	// LockedDown starts the session with none of the agent's built-in
	// tools (no shell, files, web or sub-agents), no tool server but
	// ToolServer, and none of the launcher profile's own settings (its
	// CLAUDE.md, the plugins and hooks it turns on): the Allowance
	// widget's usage reads
	// (BotDevTeam's docs/subscription-allowance-widget-design.md).
	LockedDown bool
	// Lean starts the session without what the launcher profile loads that
	// a bot never uses: its plugins (and their skills and hooks), its own
	// CLAUDE.md and rules, and auto memory. The profile's settings, hooks,
	// environment and MCP servers stay, as does the working folder's
	// CLAUDE.md (BotDevTeam's docs/token-efficiency-design.md §B). LockedDown, when set,
	// wins.
	Lean bool
	// StrictMCP starts the session with --strict-mcp-config: no MCP server
	// but ToolServer and MCPServers, no claude.ai connector and none of the
	// profile's servers (BotDevTeam's docs/session-mcp-config-design.md). Lean or not
	// makes no difference; LockedDown, when set, wins, and a Codex launcher
	// run by the Claude Code harness takes no such flag; the Codex harness
	// turns off, for the session's thread, the MCP servers Codex's own
	// configuration gives.
	StrictMCP bool
	// MCPServers are further MCP servers a Lean or StrictMCP session loads,
	// by name, each its Claude Code configuration as config.toml's
	// bot_mcp_servers gives it; nil for none. A session neither Lean nor
	// StrictMCP, a LockedDown one, or one on a Codex launcher run by the
	// Claude Code harness loads none of them.
	MCPServers map[string]map[string]any
	// BashGuard, when set, is the command, by absolute path and arguments,
	// a PreToolUse hook on Bash runs before every shell command of the
	// session, refusing those that wait on GitHub themselves or detach a
	// process (BotDevTeam's docs/github-watches-design.md §3); nil runs none. A
	// LockedDown session, one on a Codex launcher run by the Claude Code
	// harness, or one of the Codex harness, which has no such hook, takes
	// none; the OpenCode harness denies the commands the guard refuses by
	// its permissions.
	BashGuard []string
	// OnWarning, when set, is told what starting the session could not do
	// as asked, such as a lean session whose profile's plugins could not
	// be listed and so stay on; the session starts all the same.
	OnWarning func(warning string)
	// Model is the model the session runs on, passed as --model; empty passes
	// none (BotDevTeam's docs/session-model-effort-design.md).
	Model string
	// Effort is the session's reasoning effort, passed as --effort: low,
	// medium, high, xhigh or max; empty passes none.
	Effort string
	// Environment holds variables, "NAME=value", added to the session's
	// environment, which its tool server inherits.
	Environment []string
	// OnUnaskedTurn receives a turn no question asked for: one the agent ran
	// by itself, such as when background work it started finished, for a
	// message steered in with no turn running, or for one whose asked turn
	// ended well without answering. Origin is the origin of the question
	// whose turn started that work, or of the message steered in; empty when
	// it cannot be told.
	OnUnaskedTurn func(origin string, turn Turn)
	// OnTurnByItself, when set, is told true as the agent begins a turn by
	// itself, such as OnUnaskedTurn's, and false as that turn ends or the
	// agent's process ends, in order, never twice the same in a row.
	OnTurnByItself func(running bool)
	// OnCallUsage, when set, is told the tokens of each call the agent
	// makes to its model in the main conversation, once per call, as its
	// answer comes; a sub-agent's calls are not told. A harness that cannot
	// tell a call's tokens tells none (BotDevTeam's
	// docs/kai-widgets-design.md §A delivery bot's Status widget).
	OnCallUsage func(usage CallUsage)
}

// CallUsage is the tokens of one call to the model: those it read, uncached,
// written to the cache and read from it, and those it wrote.
type CallUsage struct {
	// SessionIdentifier names the agent's conversation the call is in.
	SessionIdentifier   string
	InputTokens         int
	CacheCreationTokens int
	CacheReadTokens     int
	OutputTokens        int
}

// ContextTokens is the context the call read: its input, cached or not.
func (usage CallUsage) ContextTokens() int {
	return usage.InputTokens + usage.CacheCreationTokens + usage.CacheReadTokens
}

// ToolServer is an MCP server the session spawns on standard input and output.
type ToolServer struct {
	// Name is the server's name in the session: its tools are mcp__<name>__<tool>.
	Name string
	// Command is the program, by absolute path.
	Command string
	// Arguments are its arguments.
	Arguments []string
}

// CodexEffortSelection describes the SDK choice for turn/start.
// Support concerns Requested. Selected is empty when effort is omitted.
// Neither field confirms provider execution.
type CodexEffortSelection struct {
	Model     string
	Requested string
	Selected  string
	// Support is "supported", "unsupported", "unknown" or empty for no request.
	Support string
}

// Turn is what one question produced, or has produced so far.
type Turn struct {
	// CodexEffort records the parameters of this completed Ask.
	CodexEffort CodexEffortSelection
	// Text is the turn's final answer, or what went wrong when it failed;
	// empty while the turn runs.
	Text string
	// Failed is true when the turn ended in an error or was interrupted.
	Failed bool
	// Steps are what the agent did during the turn, in order: each text
	// block it said, whole, each tool it called, and each of those calls
	// that failed; only ever appended to. A sub-agent's own are not among
	// them.
	Steps []Step
	// ThinkingTokens is the agent's estimate of its reasoning in the turn
	// so far.
	ThinkingTokens int
	// StartedTasks are the background tasks the turn started, which run past
	// it; only ever appended to. A sub-agent's own tasks are not among them.
	StartedTasks []BackgroundTask
	// ReportedTasks are the background tasks whose reports the turn takes
	// up: those that reported while it ran, or the one whose report made the
	// agent run it by itself.
	ReportedTasks []BackgroundTask
	// LimitedUntil, when set, is when the plan's usage limit that stopped
	// the turn resets.
	LimitedUntil time.Time
	// EndedAt is when the session read the turn's end, as its output
	// orders it; zero while it runs, or when the session cannot tell.
	EndedAt time.Time
	// Steered are the IDs of the messages steered into the session
	// (Steerer) that the turn answered.
	Steered []string
	// Unanswered are the IDs of messages steered in that the session gave
	// up on: no turn names them in its Steered, and none will.
	Unanswered []string
	// OutputLost is set when a line of the session's output during the
	// turn could not be read. Text is still the whole final answer; what
	// may be missing is a step the trace would have posted
	// (BotDevTeam's docs/live-trace-design.md §The final text posted once).
	OutputLost bool
}

// Steerer is a session that can add a message to a turn it runs.
type Steerer interface {
	// Steer writes question, from origin, into the session under id, for a
	// turn to answer. The turn that answers it names id in its Steered. A
	// session that gives up on the message instead names id in a turn's
	// Unanswered. With no turn running, a session either runs a turn of
	// its own for the message, told as a turn no question asked for, or
	// refuses with an error.
	Steer(origin string, identifier string, question string) error
}

// Compactor is a session that compacts its conversation through its agent's
// own operation, rather than by a /compact prompt.
type Compactor interface {
	// Compact summarises the session's conversation, so it carries on with
	// its history condensed, and returns what went wrong when it did not.
	// instructions, empty for none, say what the summary must keep, as
	// /compact's own text does for Claude Code; a session whose agent takes
	// none compacts plainly. It returns when it finishes, when its context ends, or
	// when the session is interrupted or stopped.
	Compact(callContext context.Context, instructions string) error
}

// BackgroundTask is one background task of the session, as a turn starts it
// or takes up its report.
type BackgroundTask struct {
	// Identifier names the task in its session.
	Identifier string
	// Description is the task as the agent describes it; set where the task
	// starts.
	Description string
	// Failed is true, on a report, when the task failed or was stopped.
	Failed bool
}

// StepKind tells what a step of a turn was.
type StepKind int

const (
	// StepText is a text block the agent said: Step.Text.
	StepText StepKind = iota
	// StepToolCall is a tool the agent called: Step.Tool.
	StepToolCall StepKind = iota
	// StepToolFailure is a call of Step.Tool that failed, Step.Text its
	// error text.
	StepToolFailure StepKind = iota
)

// Step is one thing the agent did during a turn.
type Step struct {
	Kind StepKind
	// Text is what was said, for StepText; the error, for StepToolFailure.
	Text string
	// Tool is the call, for StepToolCall and StepToolFailure.
	Tool ToolCall
	// ThinkingTokens is the turn's ThinkingTokens as the step was taken,
	// so the reasoning between two steps can be told.
	ThinkingTokens int
}

// ToolCall is one tool the agent used, with the arguments it sent.
type ToolCall struct {
	// Identifier names the call in its session, which names it again in its result.
	Identifier string
	Name       string
	Input      json.RawMessage
}

// ProgressReport receives the turn so far, each time it changes.
type ProgressReport func(turn Turn)

// Status is a session's state as the status control reports it.
type Status struct {
	// Model is the model the session runs on.
	Model string
	// ContextTokens is how much of the context the last answer occupied.
	ContextTokens int
	// ContextWindow is the model's context size; 0 when not yet known.
	ContextWindow int
	// SessionIdentifier names the agent's conversation; empty until it is known.
	SessionIdentifier string
}

// Usage is how much of its plan the session's account has spent.
type Usage struct {
	// Plan is the subscription, as the agent names it: max, pro, team.
	Plan string
	// Limits are the plan's limits, the shortest first.
	Limits []UsageLimit
}

// UsageLimit is one limit of a plan: how much of it is spent, of how long a
// window, and when it resets.
type UsageLimit struct {
	Window   time.Duration
	Percent  int
	ResetsAt time.Time
	// Kind is the limit's kind as Claude Code names it: session,
	// weekly_all, weekly_scoped or another; empty where it names none
	// (BotDevTeam's docs/subscription-allowance-widget-design.md).
	Kind string
	// Model is a weekly_scoped limit's model, as Claude Code shows it:
	// Fable.
	Model string
}

// Why a usage read failed, for what the Allowance widget says of it
// (BotDevTeam's docs/subscription-allowance-widget-design.md §The card).
var (
	// ErrNoAnswer is a read the agent did not answer in time.
	ErrNoAnswer error = errors.New("no answer in time")
	// ErrLauncherMissing is a read whose launcher is not on this machine.
	ErrLauncherMissing error = errors.New("the launcher is not installed")
)

// Session is one running agent conversation. Its methods are safe to call
// from several goroutines, but Ask is called one turn at a time.
type Session interface {
	// Ask sends question as the next turn and waits until the turn ends.
	// Origin names where the question came from, such as a conversation;
	// background work the turn starts is attributed to it. Progress, when not
	// nil, is given the turn so far as it changes, on the session's own
	// goroutine: it must return quickly.
	Ask(origin string, question string, progress ProgressReport) (Turn, error)
	// Interrupt stops the running turn; the waiting Ask returns it failed.
	Interrupt(callContext context.Context) error
	// SwitchModel changes the model for the turns that follow, returning the
	// model the agent reports it now runs on.
	SwitchModel(callContext context.Context, model string) (string, error)
	// Status reports the session's model and how full its context is.
	Status() Status
	// Stop ends the session and everything it started.
	Stop()
}

// UsageReader is a session that can tell how much of its plan its
// account has spent. A caller asks a Session for it by type assertion.
type UsageReader interface {
	// Usage asks how much of its plan the session's account has spent.
	Usage(callContext context.Context) (Usage, error)
}

// ConversationChecker is a session that can tell whether the conversation
// it took up holds anything. A caller asks a Session for it by type
// assertion.
type ConversationChecker interface {
	// HasConversation asks the agent whether the conversation the session
	// took up holds anything: false when it started one anew, as a session
	// continuing a conversation does where there is none to continue.
	HasConversation(callContext context.Context) (bool, error)
}

// Starter starts sessions of one agent.
type Starter interface {
	// Start starts a session as request describes.
	Start(request SessionRequest) (Session, error)
}
