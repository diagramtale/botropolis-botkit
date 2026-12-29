# `agent/claudecode`

**Holds:** Claude Code behind the agent contract (`agent`): one resident
`claude -p` process per session, started as the request's `Launcher`, a
program by name or path, or `claude` when it names none; a starter given
`Launchers` runs the command and environment they answer for it instead
(devteam's profile launchers). Moved from devteam's `internal/claude`
(docs/botkit-design.md §Agent harnesses). Driven over stream-json: questions as
user messages, `interrupt` and `set_model` as control requests, and the
session's MCP servers listed, reconnected and signed in with `mcp_status`,
`mcp_reconnect`, `mcp_authenticate` and `mcp_oauth_callback_url` (`mcp.go`).

**Imports:** `agent` and `internal/subprocess`.

**Used by:** `agent/harness`, as the `claude-code` harness, and devteam.

**Its rules:**

- A turn's result goes to the `Ask` waiting for it, and to no other: a result
  no question waits for is left, so no answer is ever a turn late.
- A second answer to one control request never blocks the reader.
- `OnTurnByItself` is told true as a turn Claude Code runs by itself
  begins and false as it ends, or as the output closes, in order, never
  the same twice in a row; an asked turn is never told
  (`turn_by_itself_test.go`).
- A background task is tied to the origin of the turn that started it; when
  it reports between turns, the turn Claude Code runs for it goes to
  `OnUnaskedTurn` with that origin. A question waits for such turns to end
  first, so the two never swap results.
- Such a task is in the `StartedTasks` of the asked turn that started it,
  with its `task_started` description, and in the `ReportedTasks` of the turn
  that takes up its `task_notification`, failed unless `completed`; a
  sub-agent's own tasks are in neither. Each report belongs to one turn: one
  that comes during a turn Claude Code runs by itself is left for a turn of
  its own origin, and taken as folded if none begins within
  `foldedReportWait` of the next question (`task_reports.go`,
  `frame_test.go`).
- A turn's steps come from the main conversation's frames alone: an
  assistant frame's text and `tool_use` blocks, and a user frame's
  `tool_result` blocks with `is_error`, matched to their call by
  `tool_use_id`. Its `ThinkingTokens` is the sum of the `thinking_tokens`
  frames' `estimated_tokens_delta`, as their `estimated_tokens` counts one
  thinking block only (`frame_test.go`).
- `OnCallUsage` is told each main-conversation call once, from its
  first assistant frame: the frames of one answer's content blocks repeat
  its message `id` and usage, and a sub-agent's frames are not told
  (`call_usage_test.go`).
- A session started from within Claude Code does not inherit `CLAUDECODE`.
- A session never inherits `ANTHROPIC_API_KEY`: it gets one only from the
  starter's `SecretKey` (devteam's `claude_auth = "api_key"`), and only on a
  launcher that is not a Codex one (`launch_test.go`;
  BotDevTeam's docs/claude-api-key-design.md).
- A session is launched with exactly `--print --output-format
  stream-json --verbose --input-format stream-json
  --dangerously-skip-permissions`, then `--continue` when it continues
  its conversation, `--append-system-prompt` with its instructions and
  `--mcp-config` naming its tool server, `--model` and `--effort` from
  its request's `Model` and `Effort` when set and its launcher is not a
  Codex one (BotDevTeam's docs/session-model-effort-design.md), and, when its request
  is `LockedDown` (the Allowance widget's usage reads), `--tools ""`,
  `--strict-mcp-config` and `--setting-sources ""`, so it has no
  built-in tool, no other MCP server, and none of the profile's
  `CLAUDE.md`, settings, plugins or hooks; when its request is `Lean`
  and not `LockedDown`, on a launcher that is not a Codex one (devteam's
  bots, BotDevTeam's docs/token-efficiency-design.md §B),
  `--strict-mcp-config` and `--settings` turning off each plugin
  `<launcher> plugin list --json` reports enabled, auto memory, and
  every `CLAUDE.md` and rule under `~/.claude*`, its `--mcp-config`
  naming its request's `MCPServers` beside its tool server (no other
  session gets them): the profile's other settings, hooks and
  environment stay; plugins that cannot be listed, through the starter's
  `PluginLister`, stay on, and the request's `OnWarning` is told
  (`lean_test.go`); never `--system-prompt-snapshot`, and its
  environment adds or changes no `ENABLE_TOOL_SEARCH` (`launch_test.go`;
  BotDevTeam's docs/compaction-design.md §When the bot's tools changed, not launching with
  `ENABLE_TOOL_SEARCH=false`).
- `HasConversation` is Claude Code's `export_conversation` control request:
  the conversation the session took up as text, empty when `--continue`
  found none to continue; an answer without its text is an error, never an
  empty conversation (`frame_test.go`; against real Claude Code, also with
  the folder made again, `live_session_test.go`).
- `ReadUsage` reads one profile's allowance for a usage widget such as devteam's Allowance widget. It
  starts a locked-down session of the launcher in a scratch folder, with
  no API key, sends it only `get_usage` and stops it. `parseAllowance`
  keeps the plan and each entry of `rate_limits.limits` in order, with
  `five_hour` and `seven_day` when there is no list, and nothing else of
  the answer. A missing launcher is `agent.ErrLauncherMissing`, and no
  answer within 30 s is `agent.ErrNoAnswer` (`allowance_test.go`, on the
  answers recorded in `testdata/`;
  BotDevTeam's docs/subscription-allowance-widget-design.md).

**Tests:** `frame_test.go` on recorded frames; `live_session_test.go` against
real Claude Code, only when `BOTKIT_LIVE_LAUNCHER` names a launcher, since
it spends the account's usage. Each live test removes, when it ends, the
project folder Claude Code made for its conversation under the launcher's
`CLAUDE_CONFIG_DIR`, which it reads from the Claude Code process's
environment in `/proc`. Where that cannot be found (not Linux, or a launcher
that sets no `CLAUDE_CONFIG_DIR`), the test logs why and leaves the folder;
it does not fail for it. A symbolic link in the temporary folder's path is
resolved first.
