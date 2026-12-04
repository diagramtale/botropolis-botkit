# Architecture — botkit

How botkit is built: its parts, what each owns, and how they talk. Why it
is built so, its decisions and criteria:
[`design.md`](design.md). *Proposed by onboarding-bot-100
(task 100), approved by the requester on 2026-12-03.*

## The drawing

The flow, its four parts each a frame, coloured by who acts (the person's
app, botkit, the provider's code, Botropolis):
<https://diagramtale.com/#d=3cf53eb2-a331-493d-93d5-3681ac5d7bd8>

| Frame | What it shows |
|-------|---------------|
| 1. Gating | the gate link opening the provider's pages, which gather its information while the app fetches botkit's challenge; the app signing the proof and the gathered information as one answer; botkit's check and the provider's `Validate`, both valid to pass, else back to the pages |
| 2. Provisioning | botkit admitting the person (the allowlist, the provider's data, the pass), the app adding the bot, the session made, `Admitted` |
| 3. Account isolation | a message routed by account ID to that person's session, one call at a time, `Messages`, a `Session` reaching only its account, the done position |
| 4. Termination | the person removing the bot or `Remove`, the session stopped, the contact and allowlist entry removed, `Removed` called until it returns nil |

## Parts and how they talk

| Part | Owns |
|------|------|
| `botkit` (the root package) | the provider's API: `New`, `Run`, `GateHandler`, `Remove`, `Handler` (`Validate`, `Admitted`, `Messages`, `Removed`), `Session` |
| `gate` | the gate address's requests, the sealed challenge carrying the pages' URL, `gate check`, calling `Validate` once it passed, the pass or the way back to the pages |
| `inbox` | following the bot's inbox, routing each event by account ID, the done position |
| `session` | one session per account: its queue, one call at a time, unloaded when quiet, the most loaded at once, stopped on removal |
| `limits` | people let in an hour, challenges a minute, each person's messages a minute |
| `botropolis` (internal) | every `botropolis` CLI command, as the bot's profile; the only part that can name any account |

The provider's code talks only to the root package; `botropolis` is
internal, so a provider cannot reach another account's chat
([`design.md`](design.md) §3. Account isolation).

## External services

- **Botropolis**, through the `botropolis` CLI on the same machine: the
  bot's account, `listen`, its inbox, messages, history, its allowlist and
  contacts, `gate challenge` and `gate check`.
- **The person's app**: opens the gate link and the provider's pages,
  solves the challenge, signs it with what the pages gathered, and adds
  the bot on the pass (freechat's gate page step,
  [`design.md`](design.md) §The gate's page step).
- **The provider's pages and server**: whatever they are; botkit sees
  only what they gathered, signed, and asks `Validate` about it.
