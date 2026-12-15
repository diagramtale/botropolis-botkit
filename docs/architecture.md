# Architecture — botkit

How botkit is built: its parts, what each owns, and how they talk. Why it
is built so, its decisions and criteria:
[`botkit-design.md`](botkit-design.md); using it: the root
[`README.md`](../README.md).

## The drawing

botkit's flow, one frame per stage, coloured by who acts (the person's
app, botkit, the provider's code, Botropolis):
<https://diagramtale.com/#d=3cf53eb2-a331-493d-93d5-3681ac5d7bd8>

1. **Gating**: the gate link opening the provider's pages while the app
   fetches botkit's challenge; the app signing the proof and what the
   pages gathered as one answer; botkit's check and the provider's
   `Validate`, both valid to pass, else back to the pages.
2. **Provisioning**: botkit admitting the person (the allowlist, the
   provider's data, the pass), the app adding the bot, the session made,
   `Admitted`.
3. **Account isolation**: a message routed by account ID to that
   person's session, one call at a time, `Messages`, a `Session`
   reaching only its account, the done position. *Later (2026-12-04,
   event handlers by type): an event of a registered type goes to its
   handler on the person's queue for that type, beside their session.*
4. **Termination**: the person removing the bot or `Remove`, the session
   stopped, the contact and allowlist entry removed, `Removed` called
   until it returns nil.

Not yet drawn: the parts below, one frame each, and the bot provider
data cache (`providerdata`) in frame 2.

## Parts and how they talk

- **`botkit`, the root package**: the provider's API (`New`, `Run`,
  `GateHandler`, `Remove`, `Handler` with `Validate`, `Admitted`,
  `Messages` and `Removed`, and `Session`); routing each inbox event by
  account ID to its person's session. *Later (2026-12-04, event handlers
  by type): the API also has `Config.Events` and `Kit.Handle`, an
  `EventHandler` per event type; an event of a registered type is routed
  to its handler on the person's queue for that type instead.*
- **`gate`**: the gate address's requests, the sealed challenge carrying
  the pages' URL, `gate check`, calling `Validate` once it passed, the
  pass or the way back to the pages.
- **`inbox`**: the done position, moved past an event only once it and
  every one before it is handled.
- **`session`**: one session per account: its queue, one call at a
  time, unloaded when quiet, the most loaded at once, stopped on
  removal. *Later (2026-12-04, event handlers by type): the same, keyed
  by account and event type, holds those queues too, a person's queues
  all stopped at once on removal.*
- **`limits`**: people let in an hour, challenges a minute, each
  person's messages a minute.
- **`providerdata`**: the bot provider data cache's seal: a person's
  data sealed into the pass, opened when their app hands it back.
- **`botropolis`, internal**: every `botropolis` CLI command, as the
  bot's profile; following the inbox; the only part that can name any
  account.

- **`agent`, `agent/harness` and the harnesses** (task 382,
  [`botkit-design.md`](botkit-design.md) §Agent harnesses): for a bot
  whose mind is an AI coding agent, the contract a bot drives a session
  through (`agent`), the harnesses implementing it (`agent/claudecode`,
  Claude Code's `claude -p` over stream-json; `agent/opencode`, one
  `opencode serve` over its HTTP API; `agent/codex`, one `codex
  app-server` over its JSON-RPC), and the switch picking one by
  name (`agent/harness`). They run the agent's program through
  `internal/subprocess`; the root package does not use them, and devteam
  imports them too.

The provider's code talks only to the root package and, for an agent,
to `agent` and `agent/harness`; `botropolis` is
internal, so a provider cannot reach another account's chat
([`botkit-design.md`](botkit-design.md) §3. Account isolation).

## External services

- **Botropolis**, through the `botropolis` CLI on the same machine: the
  bot's account, `listen`, its inbox, messages, history, its allowlist and
  contacts, `gate challenge` and `gate check`, and `contact preaccept`
  for a pass signed by the provider's key.
- **The person's app**: opens the gate link and the provider's pages,
  solves the challenge, signs it with what the pages gathered, and adds
  the bot on the pass (freechat's gate page step,
  [`botkit-design.md`](botkit-design.md) §The gate's page step).
- **An AI coding agent**, for a bot that runs one: Claude Code,
  OpenCode or Codex, as a program on the same machine, signed in with
  its own account, which the harness starts per session.
- **The provider's pages and server**: whatever they are; botkit sees
  only what they gathered, signed, and asks `Validate` about it.
