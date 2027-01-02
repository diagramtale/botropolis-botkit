# `agent/codex`

**Holds:** Codex behind the agent contract (`agent`): one `codex
app-server` per session, driven over its JSON-RPC on standard input and
output (docs/botkit-design.md §Agent harnesses, Codex), started as the
request's `Launcher`, a program by name or path, or `codex` when it
names none; a starter given `Launchers` runs the command and environment
they answer instead. `rpc.go` is the connection, `starter.go` the
command and its overrides, `session.go` the thread and its turns,
`items.go` a turn's items as its steps, `controls.go` usage and the MCP
sign-in, `accounts.go` a launcher's account outside a session.

**Imports:** `agent` and `internal/subprocess`.

**Used by:** `agent/harness`, as the `codex` harness.

**Its rules:**

- A session is one thread. Unless [exact resume](../../docs/codex-resume-design.md)
  is requested, `Start` makes the handshake (`initialize`,
  `initialized`), then `thread/start` with the request's working
  folder, `Instructions` as the developer instructions, `Model`,
  the sandbox and approval settings. With `Continue`, `thread/list`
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
  `workspace-write` except for [unattended sessions](#unattended-sessions). `Lean` and `BashGuard` have no Codex counterpart
  and are ignored. `OnCallUsage` is not told yet.
- New and resumed threads use `approvalPolicy = "never"` by default.
  With `CodexStarter.AutoReview`, both use `approvalPolicy = "on-request"`
  and `approvalsReviewer = "auto_review"` so Codex reviews eligible
  actions itself. `LockedDown` always keeps `never`.
- The bot declines any approval the server still sends it and leaves
  questions to a person unanswered (`mcpServer/elicitation/request`
  declined, `item/tool/requestUserInput` no answers); any other request
  of the server's is refused as not supported.
- `Ask` is `turn/start` with the question, the model and `Effort`. A
  turn's steps, in order: each agent message, whole, as it completes;
  each MCP call (`mcp__<server>__<tool>`), dynamic tool call, shell
  command (`shell`, `{"command"}`) and web search (`web_search`) as it
  starts, and as a failure when it completes `failed` or `declined`.
  `turn/completed` ends it: its text is the last agent message;
  `failed` is failed with the turn's error, `interrupted` failed.
  `ThinkingTokens` estimates the turn’s share of the cumulative reasoning
  total confirmed at delivery. Each step records the estimate at that step.
  `thread/tokenUsage/updated` also supplies the context reported by `Status`.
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
- Codex signs in in `CODEX_HOME`, which a bot sets through the
  request's `Environment`. A model is in Codex's naming, as `model/list`
  gives it. See [effort selection](../../docs/codex-resume-design.md#effort-selection)
  for strict choices and exact resume. By default, effort is fitted to the active model
  (`EffortFor`): the effort asked when the model supports it, else the
  model's default. The models are read as the thread starts and at each
  `SwitchModel`, which sets the model and its effort together; a list
  that cannot be read keeps the effort asked, `OnWarning` told.
- `OpenAccounts` is a launcher's account outside a session, for a setup
  wizard: `CodexAccounts`, a short-lived `codex app-server` run in the
  whole environment given (the caller passes the launcher's own, its
  `CODEX_HOME` set), answering `Account` (`account/read`), `StartLogin`
  (`account/login/start`: `LoginDeviceCode`, `LoginBrowser`, or
  `LoginSecretKey` with the key, any other refused before Codex is
  asked), `WaitLogin` (its `account/login/completed`; every wait on one
  sign-in gets the same outcome, and a repeated or unknown completion
  is logged and dropped, never stalling the server's answers),
  `CancelLogin`, `Models` (every page of `model/list`, hidden ones
  marked; a model's id is its name, as on Codex 0.172.0), `Usage` and
  `NewestThread` (the folder's thread a `Continue` resumes, for a
  caller carrying it to another `CODEX_HOME`), until `Stop`. A handshake that fails stops the server and says why.

**Tests:** `session_test.go` and `accounts_test.go` against
`fake_test.go`, a fake app-server in the test's process, its turns
played from a turn recorded from Codex 0.156.1 (`testdata/`);
`live_session_test.go` against real Codex, only when `BOTKIT_LIVE_CODEX`
names a launcher, since it spends the account's usage.

## Resuming a specific thread

Capture one `Status()` from the active session. Set
`request.CodexResumeThreadIdentifier = &status.SessionIdentifier` and
`request.Model = status.Model` on every attempt, including a retry with
different window settings. The identifier must be a nonzero UUID.
This takes precedence over `Continue`. Keep the old session until
`Start` succeeds. Check `*codex.CodexResumeError` with `errors.As` before
considering a window retry. Its `Reason` distinguishes invalid inputs,
missing or mismatched replies and server failures. The cause is wrapped.
An unrecognized server error on resume gives `resume unavailable`.

Pass the original `Effort` and set `CodexRequireSupportedEffort` for an
explicit choice. See the [contract and acceptance criteria](../../docs/codex-resume-design.md)
and the isolated `TestExactResume` cases in `resume_test.go`.

## Unattended sessions

Only set `CodexStarter.Unattended` for trusted workloads. It allows
commands to modify files outside the workspace and access the network
subject to OS and managed policy. The zero value retains the rules above.
Before either thread request the adapter reads the folder's configuration
and active layers. An explicit `sandbox_mode`, `approval_policy`,
`approvals_reviewer` or `default_permissions` incompatible with full access
stops startup, even when a project setting masks it. A server that cannot
supply the layers also stops startup. These checks cover existing profiles
on upgrade (`TestUnattendedPreflight`).

An untrusted project covering the working folder also stops startup.
In any active `sandbox_workspace_write` layer, explicit `network_access = false`,
`exclude_slash_tmp = true` or `exclude_tmpdir_env_var = true` takes precedence
even without a sandbox mode. BotKit reads raw layers to distinguish these
settings from server defaults. Disabled layers and unrelated projects do
not restrict the session.

Both thread methods request `danger-full-access`, `approvalPolicy = "never"`
and `approvalsReviewer = "user"` to prevent inherited automatic review.
The server must confirm all three before a turn can run. An older server
that omits a field or a managed policy that changes one stops startup.
The adapter never grants a pending approval or retries a denial
(`TestEveryApprovalIsRefused` and `TestUnattendedDenialStops`).

`LockedDown` wins. Otherwise combining this with `AutoReview` is an error.
`StrictMCP` continues filtering servers. Account operations do not open
threads. The `TestUnattended` tests exercise both RPCs, conflicting
settings, lockdown, filtering and restricted effective policies.

## Context window reporting

Only the active thread supplies usage. A successful model change, session
loss or a report with missing, null or nonpositive capacity leaves
`Status().ContextWindow` at zero (unknown) until a fresh matching report.
After a switch, capacity stays unknown until Codex answers a turn start
for the selected model and reports usage. Unsolicited turns cannot confirm
a switch. A report naming the latest turn still applies after `Ask`
returns. A newer turn supersedes it, even if the old start is replayed.
A report received before the start reply can supply the new capacity
once the reply confirms its turn ID. A delayed reply cannot displace
a newer turn's measurement. Named reasoning counts belong to their
own turn even when another `Ask` is waiting for its start reply.
`TestWindowDelayedReply` and `TestWindowReasoningIdentity` cover these
orderings. `TestWindowLateUsage` protects missing and measured-zero
counts from a superseded turn's late report while checking that
the turn still receives its reasoning. `TestWindowUnnamedSwitchFill`
checks that an unnamed count received during a switch is published only
if the reply confirms the turn and no newer turn has started.

A report that arrives before both start messages keeps its original
place in the sequence when confirmed. `TestWindowObservationOrder`
compares the background callback's count, validity and capacity with
the snapshot after binding. It covers two early reports with either
start order, replay and unnamed updates. `TestWindowFreshSecond` checks
that the later requested turn restores capacity on the reply alone,
with a start notice on either side of the reply, or with repeated usage.
Both tests also split the two starts across the reply and check reasoning
in the callback and the following turn.
The first observation stays with the session across Ask return. A
background start can confirm an earlier sample even after the reply
and completion, without changing its order (`TestWindowLifetime`).
An unnamed update can replace the pending fill while preserving the named turn's reasoning
and order (`TestWindowUnnamedPending`). `TestWindowUnnamedOrder` checks
that an unnamed report retains positive capacity outside a model switch.
`TestWindowDelayedUnnamed` and `TestWindowPendingReplacement` check
that unrelated IDs cannot hide a thread update and a replacement without
a reasoning total preserves the previous sample. A replacement keeps the
turn’s original order. Its freshness depends on when the replacement
arrived. `TestWindowFreshReplacement` checks reports before and after
Ask returns, including measured zero and missing capacity.
`TestWindowUnnamedPrior` checks that a completed turn cannot consume
a pending turn’s unnamed increment. Completion ends ownership immediately,
even when Ask has yet to return. An unnamed total between turns advances
the thread baseline even if a speculative ID never starts. See
`TestWindowCompletionGap` and `TestWindowUnclaimedTotal`.
A superseded running turn can still receive its own reasoning without
replacing the newer context measurement (`TestWindowLateReasoning`).
The thread's cumulative reasoning total supplies the baseline for each
new turn, including background turns while a switch is pending.
`TestWindowReasoningBaseline` and `TestWindowPriorTotal` check the
background callback and subsequent turns, including a prior total
reported after a model switch. `TestWindowLateBaseline` covers a prior
total received after the next turn starts or binds.

`OnUnaskedTurn` runs at completion, even while the start reply is pending.
The turn and its steps use only confirmed totals available at that time.
If the background total is 57 and an earlier 45 is confirmed, the estimate
is 12. If the 45 is still unconfirmed, the estimate is 57. Later binding
cannot revise the callback or charge the same tokens again. See
`TestWindowImmediateCallback`, `TestWindowCallbackBaseline` and
`TestWindowCallbackFailure`. The same rule applies when Ask returns
before the background start. For overlapping confirmed turns, a report
of 45 on A, 57 on B and 63 on A gives A 51 and B 12. B reaching 69
then raises its estimate to 18. `TestWindowInterleavedTotals` checks
the step estimates, repeated totals and the following Ask.
`TestWindowPendingIncrements` checks the same split when the reports
precede the starts or the reply. The first observation orders the turn
for context reporting. Reasoning increases follow report order, including
the first increase. A named repeat leaves the first reporter’s steps
intact (`TestWindowFirstRepeat`). An unnamed estimate without a callback
can still pass to its confirmed owner (`TestWindowNoReceiver`).
Once settled, adjacent increments share one cumulative boundary.
`TestWindowSettledSamples` checks that a delayed start cannot reclaim
those tokens, even after interleaved reports and late updates.
A named report can confirm an unnamed increase after a different turn
takes over context reporting. The increase keeps its original position
among other reports (`TestWindowConfirmedGap`). A delayed turn retains
its own share while later settled increments merge into a single range
(`TestWindowIdleHistory`).
`TestWindowOverlappingBaseline` checks that a callback delivering the
increment from 45 to 57 leaves the first 45 available to earlier turns.
If the callback instead delivered all 57, a late 45 adds nothing and
the next 63 adds six. `TestWindowImmediateCallback` checks delivery
order with a second background turn before the reply.
`TestWindowProvisional` checks that confirming an unnamed increment
preserves steps taken before the report. `TestWindowSameOwner` checks
that a named repeat by the same owner preserves the estimate already
shown in progress. `TestWindowOverlappingReplay`
checks that a repeated total after Ask returns leaves the other turn’s
steps and estimate intact.

A model change clears both `ContextTokens` and `ContextWindow`. Selecting
the same model preserves both. An old turn can finish reporting reasoning
without restoring its fill. A fresh report for the new model supplies
`ContextTokens` even when capacity is unknown. See `TestWindowSwitchFill`.

Use `status, known := session.StatusWithContextTokens()` to read the count
and its validity together. The boolean is true for a measured zero, even
without capacity. It is false before measurement, after a model change or
session loss, or when the report has neither input nor output counts.
`TestWindowMeasuredZero` covers these distinctions.

- `TestReviewOtherThread`, `TestReviewUsageMissing`, `TestReviewUsageNull`
  and `TestWindowNonpositive` cover thread identity and invalidation.
- `TestWindowSwitchAndLoss`, `TestWindowExitBeforeEOF` and `TestWindowReplay`
  cover model changes, session loss and superseded turns.
- `TestWindowEarlyUsage`, `TestWindowUsageBeforeStart` and
  `TestWindowPendingInvalidation` cover confirmation and later reports
  without a turn ID that supersede pending measurements.
- `TestWindowSwitchBeforeReply` and `TestWindowReasoningTakeover` cover
  old fill suppression and reasoning across a switch before or after confirmation.

`CodexSession.WindowConfig(ctx)` reads the effective settings for the
working folder from `config/read` on demand. `WindowConfig.ModelContextWindow`
and `WindowConfig.ModelAutoCompactTokenLimit` are independent optional
integers. Nil means unknown. A failed read returns an error. Launcher
requests can differ from effective settings, and only usage reports
measure usable capacity. See `TestWindowConfig`.
