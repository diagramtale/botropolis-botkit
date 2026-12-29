# `agent/opencode`

**Holds:** OpenCode behind the agent contract (`agent`): one `opencode
serve` per session, on a `127.0.0.1` port of its own, behind a
per-session password, reading a configuration the starter writes for
the bot, driven over its HTTP API and event stream. Moved from devteam's
`internal/opencode` (docs/botkit-design.md §Agent harnesses). How
OpenCode runs behind the contract, what v2.5.1 was checked for and the
package's acceptance criteria are canonical here; what devteam decides
(which launcher is OpenCode, a bot's model, installing and signing in
from the wizard) is in BotDevTeam's `docs/opencode-harness-design.md`.
The server is started as the request's `Launcher`, a program by name or
path, or `opencode` when it names none; a starter given `Launchers` runs
the command and environment they answer instead (devteam's kept
launchers). It runs in the bot's working folder (`server.go`,
`config.go`); `OpenCodeStarter` creates the session there and folds its
event stream into a turn's steps (`starter.go`, `session.go`,
`events.go`). `Installer` installs
the pinned OpenCode release where a machine has none (`install.go`,
`release.go`); `Accounts` reads a launcher's sign-ins and models
(`accounts.go`).

**Imports:** `agent` and `internal/subprocess`.

**Used by:** `agent/harness`, as the `opencode` harness, and devteam,
which also calls its launcher package's `ForgetPrograms` after
`Installer.Install`.

**Its rules:**

- One server per session, never shared, so a crash in one bot's server
  affects no other bot. The server binds to `127.0.0.1` on a port of its own,
  and requires the per-session password the starter generates, in
  `OPENCODE_PASSWORD` with the user `opencode`. Only the process that
  started it drives it.
- The per-bot configuration is written in a new folder under the starter's `Folder`
  (`<Folder>/opencode/session-*`, `0700`, its files `0600`), never in the
  bot's worktree, and removed when the server stops (AC7). It holds:
  - The request's tool server with its environment (devteam's
    `devteam mcp`, reading `DEVTEAM_BOT_TOKEN`).
  - The bot's further `MCPServers`, read as Claude Code configures them: one
    with a `url` is `remote`, one with a `command` is `local` (AC16). One
    with neither is left out, and the request's `OnWarning` is told.
  - The `provider/model` the request names.
  - `instructions` pointing at the bot's role, written beside the
    configuration.
  - `permissions` allowing every action.
- The tool server's environment is given to it alone, never to the
  `opencode serve` process, whose other children would inherit it. Any
  variable the request names is also kept out of the environment the server
  gets, and so is every `OPENCODE_*` variable that would point the
  server elsewhere.
- A session with a `BashGuard` gets `permissions` rules after the allow
  that deny the shell commands the guard refuses, matched on the command's
  text (AC16). This is weaker than Claude Code's hook:
  BotDevTeam's `docs/github-watches-design.md` §3
  records the gap.
- Every session reads an empty `OPENCODE_CONFIG_DIR`, so the machine's global
  configuration and its MCP servers never load. On v2.5.1, the worktree's own
  `opencode.json` still loads unless `OPENCODE_DISABLE_PROJECT_CONFIG=1` is
  set. A `StrictMCP` or `LockedDown` session sets it, so its MCP servers are
  the tool server and its `MCPServers` alone.
- A locked-down session denies every action and allows only the tool
  server's own tools (`<name>_*`), names no MCP server but it, and
  sets `OPENCODE_DISABLE_CLAUDE_CODE=1`, so `CLAUDE.md` and the `.claude`
  skills are skipped (AC8).
- `Lean` changes nothing: an OpenCode session loads no profile plugins
  or memory, so it is always lean.
- `stop` ends the server's whole process group, gracefully first, and
  removes the configuration. A server that exits before answering fails the
  start with its own failure.

- `Start` creates the session at the bot's working folder, on the
  request's `provider/model` (`#variant` when one is named; any other
  model is refused before a server starts), and opens the event stream.
- With `Continue`, `Start` takes up the newest top-level, unarchived session
  of the bot's working folder instead (a sub-agent's session has a parent
  and is never taken up). It puts the session on the request's model, or
  keeps the model it had when the request names none, and starts a new
  session when the folder has none. A listed session with no ID, a listing
  that fails or a model switch that fails fails the start and stops its
  server, rather than silently beginning a new conversation. The server's
  data folder keeps sessions across a restart, so a relaunch keeps the
  conversation (AC6).
- A turn's steps come from the event stream, in order (AC10):
  - each whole text block (`session.text.ended`);
  - each tool call (`session.tool.called`, its name taken from
    `session.tool.input.started`);
  - each failed call (`session.tool.failed`) matched to its call. A
    failure whose call the turn never saw is kept too, with the call's
    ID and no name, and logged.
- The final answer is the text blocks of the last assistant message. The
  turn's `ThinkingTokens` is the sum of the steps' `tokens.reasoning`, and
  `ContextTokens` is the last step's `tokens.input` plus its cache reads and
  writes. Each count is read as a JSON number, as the API sends it.
- A turn ends with `session.execution.succeeded`; `.failed` and
  `.interrupted` end it failed, and so does an event that cannot be read.
- The event stream is global: an event naming another session is ignored.
- `OnCallUsage` is not told yet.
- `Interrupt`, `SwitchModel` and `HasConversation` are the session's
  `interrupt`, `model` and `context` routes. `Usage` reports no plan usage,
  its API being experimental: it returns `ErrUsageNotSupported`, and
  `status` leaves its usage lines out.
- `Compact` (`agent.Compactor`) asks the session's `compact` route under an
  id the session names (`msg_devteam_compact_…`), and returns when that
  compaction ends or fails, when its context ends, or when the session
  stops. The server names the request only in `session.compaction.started`
  and `.failed`, so the end that counts is the one after this request's
  start; another compaction's start, end or failure changes nothing. A
  second `Compact` is refused while one waits. OpenCode's compaction takes
  no instructions, so they go unused.
- `Steer` (`agent.Steerer`) posts the message to the running turn's inbox
  with `steer` delivery under `msg_` plus the session's id, and
  `session.inbox.delivered` puts the id in the turn's `Steered`. A message
  the turn ends without reading goes in its `Unanswered` and is removed from
  the inbox, so the runner runs it next and it is never answered twice; a
  post that lands after its turn ended is removed again. With no turn
  running, `Steer` refuses, since the server would run a turn of its own.
- The session's model, for `Status`, is the one `session.step.started`
  names. A turn's `EndedAt` is the time of the execution's end event, and
  its `OutputLost` is set when an event of the turn cannot be read.
- An OpenCode session never raises an unasked turn: `OnUnaskedTurn` and
  `OnTurnByItself` go unused.
- `agent.MCPSignIn` is not implemented, so a caller's MCP sign-in
  answers unavailable.
- `Stop` closes the event stream, then stops the server as above.

**Installing OpenCode** (`release.go`, `install.go`): when the machine has
no `opencode` to run, `Installer` downloads the pinned release's
(`PinnedRelease`, v2.5.1) asset for this machine from GitHub,
`opencode-<linux|darwin>-<x64|arm64>`, `.tar.gz` on Linux and `.zip` on a
Mac, checks its SHA-256 against the one carried, and unpacks only its
`opencode` into `opencode/<version>/` in the installer's `Folder`, `0700`. An asset
whose checksum differs is deleted and nothing of it is run. At its start
A provider looks for these copies after the machine's own (`InstalledCopies`,
`launcher.UseInstalled`), removes those of any other version once the pinned
one is there (`RemoveOtherVersions`; a session's `session-*` folder is never
one), and installs the pinned one when it had installed another. It never
changes a copy of OpenCode it did not install. `install_test.go` runs it
against a fake release server (AC20).

**A launcher's sign-ins and models** (`accounts.go`): for the setup
wizard, `OpenAccounts` starts a short-lived `opencode serve` on a kept
OpenCode launcher's own folders (`launcher.OpenCodeEnvironment`), in an
empty working folder, behind a random password, project configuration
off. It lists the providers with their sign-in methods and stored
sign-ins, connects a key, starts, follows, completes
and cancels a sign-in link, disconnects a sign-in, and lists the chat
models of the connected providers and the default. A key or a code
OpenCode says back is hidden in the error. `SignedInProviders` asks the
person's own data folder the same way, with the XDG variables unset
(`accounts_test.go`, against a fake keeping each data folder's sign-ins
apart; BotDevTeam's `docs/opencode-harness-design.md` §Installing OpenCode, signing in
and choosing a model). A bot's own server runs on its launcher's folders
too (`serverEnvironment`).

## Checked on v2.5.1

The pinned version was checked for what this package relies on:

- `OPENCODE_CONFIG` and `OPENCODE_CONFIG_DIR` are read: with them set, the
  global configuration does not load and the starter's does.
- `OPENCODE_PASSWORD` (and the older `OPENCODE_SERVER_PASSWORD`) is
  honoured: without the password the server answers 401.
- The configuration's keys match the published schema
  (`https://opencode.ai/config.json`): `permissions` as an ordered list of
  `action`, `resource` and `effect`; `mcp.servers` as `local` with
  `command`, `environment`, `cwd`, or `remote` with `url` and `headers`;
  `instructions` as a list of paths; `model` as `provider/model`.
- `POST /api/session/{id}/compact` takes only `id` and `delivery`, no
  prompt. `session.compaction.started` and `.failed` name the request's
  `inputID`; `.ended` names none.
- A prompt with `delivery: steer` and an `id` beginning `msg_` is delivered
  before the agent's next model call, and `session.inbox.delivered` names
  its `inboxID`. Sending the same id again returns the first item.
  `DELETE /api/session/{id}/inbox/{inboxID}` removes an item not yet
  delivered and does nothing to one already delivered.
- `POST …/connect/key` takes `{"key"}` and answers 204, without checking
  the key. `POST …/connect/oauth` takes `{"methodID"}` and answers
  `attemptID`, `url`, `instructions`, `mode` and, when something may be
  pasted back, `paste: true`; `GET …/connect/oauth/{attempt}` answers
  `pending`, `complete`, `failed` with a `message`, or `expired`;
  `POST …/complete` takes `{"code"}`.
- The credentials are kept in `opencode.db` under `XDG_DATA_HOME`: two
  launchers on two folders share none.
- `OPENCODE_DISABLE_CLAUDE_CODE`'s effect needs a model turn to observe,
  and is still to be checked by hand with OpenCode signed in.

## Acceptance criteria

Moved from BotDevTeam's `docs/opencode-harness-design.md`, keeping their
names there:

- **AC6** A session started with `Continue` takes up the newest session
  of its working folder, or starts one when the folder has none, and runs
  on the model the request names, or the one it had when the request
  names none. Test: `continue_test.go`'s
  `TestAContinuedSessionTakesUpTheSessionItsFolderHolds`,
  `TestAContinuedSessionTakesUpTheNewestSessionOfItsFolder`,
  `TestContinuingAFolderWithNoSessionStartsOne` and
  `TestAContinuedSessionKeepsItsModelWhenTheRequestNamesNone`, over the
  fake server keeping its sessions across two starts.
- **AC7** The per-bot configuration names the tool server with the bot's
  token, allows every action, and lives under the starter's `Folder`, not
  in the bot's worktree; the token is not in the `opencode serve`
  process's environment. Test:
  `TestStartingAServerWritesTheBotsConfigurationUnderDevteamsFolder` and
  `TestTheMachinesOpenCodeVariablesAreNotPassedOn` (`server_test.go`).
  That the tool server is the effective MCP server set alone is checked by
  hand with OpenCode installed.
- **AC8** A locked-down session's configuration denies every built-in tool
  and names no MCP server but the tool server, and the server reads an
  empty `OPENCODE_CONFIG_DIR` and skips the worktree's project
  configuration, `CLAUDE.md` and `.claude` skills. Test:
  `TestALockedDownServerDeniesEveryToolButItsToolServers`
  (`server_test.go`).
- **AC10** A recorded event stream maps to a turn's steps: text, tool
  calls and tool failures in order. Test: `session_test.go`'s
  `TestATextTurnMapsToItsTextStep`, `TestAToolTurnMapsToItsCallAndAnswer`,
  `TestAFailedToolMapsToAFailureStep` and
  `TestATurnReportsItsStepsAsTheyArrive`, over the payloads in
  `testdata/`. That the chat reads right is checked by a person.
- **AC16** A session's configuration holds its `MCPServers` beside the tool
  server, and the `permissions` rules that deny the commands its
  `BashGuard` refuses. Test:
  `TestADeliveryBotsServerHoldsItsMCPServersAndItsGuardRules`
  (`server_test.go`).
- **AC20** `Installer` downloads the pinned version's asset for this OS
  and architecture, checks its SHA-256 and unpacks it into its `Folder`;
  an asset whose checksum differs is deleted and never run. Test:
  `install_test.go`'s `TestInstallDownloadsChecksAndUnpacksThisMachinesAsset`
  and `TestAnAssetWhoseChecksumDiffersIsDeletedAndNeverRun`, against a fake
  release server; checked by hand on Linux and a Mac.

**Tests:** `server_test.go`, `session_test.go`, `continue_test.go` and
`compact_steer_test.go`, against the fake server
in `fake_test.go`, which answers only the password the server was started
with, and the recorded event streams in `testdata/`. The server's tests read
the written configuration back by its raw JSON keys. `make check` needs no
`opencode` binary installed (BotDevTeam's AC11).
