# `agent`

**Holds:** the contract between a bot and the AI coding agent that is its
mind, its agent harness (docs/botkit-design.md §Agent harnesses):
`Starter`, `Session`, `SessionRequest`, `Turn`, `Step`, `Status`, the
optional `Steerer`, `Compactor`, `MCPSignIn`, `UsageReader` and
`ConversationChecker`, and `Launchers`, which resolves a request's
`Launcher` into what runs it. No agent's own code: each harness is a
package below, `claudecode`, `opencode`, `codex`, and `harness` picks one
by name.
Moved from devteam's `internal/agent`, which devteam then imports from
here.

**Imports:** the standard library only, asserted by
`standard_library_test.go`.

**Used by:** the harnesses below, which implement it; `harness`; a bot,
which drives a session only through it; and devteam.

**Its rules:** `Ask` is called one turn at a time, naming the question's
origin (a conversation); `Interrupt` makes the waiting `Ask` return the
turn failed; `Stop` ends the session and everything it started. A turn
the agent runs by itself, when background work it started finishes, goes
to `SessionRequest.OnUnaskedTurn` with the origin of the turn that
started the work. A turn names the background tasks it starts
(`StartedTasks`, told to its progress report as each starts) and those
whose reports it takes up (`ReportedTasks`). Its `Steps` are, in order,
each text block said, each tool called and each call that failed with
its error text, each carrying the turn's `ThinkingTokens` when it was
taken, so the reasoning between two steps can be told.

A session offers more by optional interfaces, asked for by type
assertion: `ConversationChecker` tells whether the conversation a
session took up holds anything, so a session continuing a conversation
that does not exist yet is told apart without knowing where the agent
keeps it; `UsageReader` reads the plan's usage, its `UsageLimit`s
carrying their `Kind` and, for a per-model limit, their `Model`, and a
read that fails says why with `ErrNoAnswer` or `ErrLauncherMissing`.

A request's `OnCallUsage` is told the tokens of each call the agent makes
to its model in the main conversation, once per call, as `CallUsage`: its
input, cache writes, cache reads and output. A harness that cannot tell
them yet tells none, saying so in its README.

A request `LockedDown` starts a session with none of the agent's own
tools (shell, files, web, sub-agents), no tool server but its
`ToolServer`, and none of its launcher profile's own settings: what a
bot open to the public runs with. `Lean`, `StrictMCP`, `MCPServers` and
`BashGuard` are options a harness without such a thing ignores, saying
so in its README.

A `Launcher` is the program that starts the agent, by name or path;
empty runs the harness's own. `PlainLaunchers`, what a starter given no
`Launchers` uses, runs it as it is; devteam gives its profile
launchers' `Launchers` instead.

**Names:** botkit's code rules (AGENTS.md §Code Quality): no
initialism, so `SessionIdentifier`, `ToolCall.Identifier`.
