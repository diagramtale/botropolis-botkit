# `agent/codex`

**Holds:** Codex behind the agent contract (`agent`): one `codex
app-server` per session, driven over its JSON-RPC on standard input and
output (docs/botkit-design.md §Agent harnesses, Codex), started as the
request's `Launcher`, a program by name or path, or `codex` when it
names none; a starter given `Launchers` runs the command and environment
they answer instead. `rpc.go` is the connection, `starter.go` the
command and its overrides, `session.go` the thread and its turns,
`items.go` a turn's items as its steps, `controls.go` usage and the MCP
sign-in.

**Imports:** `agent` and `internal/subprocess`.

**Used by:** `agent/harness`, as the `codex` harness.

**Its rules:**

- A session is one thread. `Start` makes the handshake (`initialize`,
  `initialized`), then `thread/start` with the request's working
  folder, `Instructions` as the developer instructions, `Model`,
  approvals `never` and the sandbox; with `Continue`, `thread/list`
  finds the folder's newest unarchived thread and `thread/resume` takes
  it up, or a thread is started when there is none. A start that fails
  stops the server and says why.
- The tool server and, for a `Lean` or `StrictMCP` session not locked
  down, `MCPServers` (read as Claude Code configures them: `url` or
  `command`, `args`, `env`; one with neither left out, `OnWarning`
  told) are `-c mcp_servers.<name>…` overrides. The tool server gets
  the request's `Environment` by its variables' names (`env_vars`),
  never their values on the command line.
- A `LockedDown` session runs in the `read-only` sandbox, with Codex's
  apps, browser use, computer use and image generation turned off, and
  web search disabled. It and a `StrictMCP` one turn off the MCP servers
  Codex's own configuration gives (its `config.toml`'s and the
  project's, read with `config/read`): each is
  `mcp_servers.<name>.enabled = false` in the thread's configuration,
  so it never starts and is listed as `disabled`. A `-c mcp_servers={}`
  would not do it: Codex merges it with `config.toml` and removes no
  server. Otherwise the sandbox is
  `workspace-write`. `Lean` and `BashGuard` have no Codex counterpart
  and are ignored.
- Every approval the server asks for is declined, and every question to
  a person answered with nothing (`mcpServer/elicitation/request`
  declined, `item/tool/requestUserInput` no answers); any other request
  of the server's is refused as not supported.
- `Ask` is `turn/start` with the question, the model and `Effort`. A
  turn's steps, in order: each agent message, whole, as it completes;
  each MCP call (`mcp__<server>__<tool>`), dynamic tool call, shell
  command (`shell`, `{"command"}`) and web search (`web_search`) as it
  starts, and as a failure when it completes `failed` or `declined`.
  `turn/completed` ends it: its text is the last agent message;
  `failed` is failed with the turn's error, `interrupted` failed.
  `ThinkingTokens` is the reasoning tokens the turn spent, from
  `thread/tokenUsage/updated`, which also gives `Status` its context.
  A turn no `Ask` waits for goes to `OnUnaskedTurn`, `OnTurnByItself`
  told as it begins and ends.
- `Interrupt` is `turn/interrupt`; `Steer` is `turn/steer` into the
  running turn, named in its `Steered`, refused with no turn running;
  `Compact` is `thread/compact/start`, waiting for `thread/compacted`,
  its instructions ignored; `SwitchModel` applies to the next
  `turn/start`. `Usage` is `account/rateLimits/read`: the plan, and the
  primary and secondary windows, the shortest first. The MCP sign-in is
  `mcpServerStatus/list` (Codex's own `codex_apps` left out),
  `config/mcpServer/reload`, `mcpServer/oauth/login`, and the browser's
  callback handed to Codex's own listener, waiting for
  `mcpServer/oauthLogin/completed`.
- Codex signs in with its own `codex login`, in `CODEX_HOME`, which a
  bot sets through the request's `Environment`. A model is in Codex's
  naming, as `model/list` gives it.

**Tests:** `session_test.go` against `fake_test.go`, a fake app-server
in the test's process, its turns played from a turn recorded from Codex
0.156.1 (`testdata/`); `live_session_test.go` against real Codex, only
when `BOTKIT_LIVE_CODEX` names a launcher, since it spends the
account's usage.
