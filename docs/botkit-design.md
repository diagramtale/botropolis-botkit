# botkit design: an SDK for third-party Botropolis bots

What botkit is for, its decisions, its design and its acceptance
criteria. Its parts and how they talk: [`architecture.md`](architecture.md);
using it: the root [`README.md`](../README.md).

Decisions below are the requester's, quoted where they were given in
their own words. The design under **Approved design** is the
requester's; what is under **Open** is not yet settled.

The requester's ask: *"analyse onboarding bot repo and refactor it. It
needs to access freechat repo as well"*, for third-party bot providers.

---

## Why

The onboarding bot does two things (the requester, 2026-12-03):

1. *"How to receive messages from the Botropolis account"*: the same for
   every bot provider.
2. *"How to process the messages"*: *"the specific part for every bot
   provider: how they define their own domain logic."*

Every provider faces the same scaling problem: *"They have one contact
account, which will hold many users, but they need to isolate each
user's request and sessions"*. *"As a bot provider, they don't need to
worry about how to isolate accounts and how to receive messages. … all
they need is to receive the message from a user by their account ID,
and they can associate it with this user's data in an isolated session
and process it."*

## Decided

All by the requester, 2026-12-03, unless dated otherwise.

- **The template is a Go library (SDK).** Picked *"A Go library (SDK)"*
  over an HTTP runtime calling the provider's webhook.
- **It lives in a repository of its own,
  `github.com/diagramtale/botropolis-botkit`.** Picked *"A new
  repository of its own"*, then the name *"botkit"*; the
  requester created the repository as
  `https://github.com/diagramtale/botropolis-botkit.git` on 2026-12-03, so
  that is its module path, and the SDK is still called botkit. The
  onboarding bot becomes its first user.
- **What botkit is: four generic parts, nothing provider-specific.**
  *"botkit doesn't provide anything for signup. Signup is just an example
  what extra thing a bot provider could need. it could be sign-up, could
  be survey, could be anything. Any of those special requirements and
  functions are provider specific which can't and shouldn't be
  generalised by botkit. Botkit should focus on the generic workflow for
  bot gating, provisioning, account isolation and termination."* Earlier
  the same day: *"message isolation by account (one botropolis account
  can't access the messages for other botropolis accounts)"*.
- **The provider's own pages, from a URL and a first page.** *"all we need
  to provide to the bot provider is the URL and the first page. Then the
  rest is decided by the bot provider themselves. They decide how to
  redirect from the first page and how many pages they need … Once the
  user passes their gating by the bot provider, they call the SDK to say
  the gate passed, and then the SDK can continue the rest. For example,
  it can setup the bot profile, start listening, add a user as a
  contact, and receive a message"*. Where the pages hand over to botkit
  is superseded by the next decision: botkit, not the pages, admits.
  The setting naming that first page is `Config.LandingPage`: asked
  why it was called `Pages` when it holds one address, the requester
  picked *"LandingPage"* (2026-12-04).
- **Gating, as the requester drew it.** The requester redrew the drawing's
  Gating frame (2026-12-03): the provider's pages gather its own
  information while the app fetches botkit's challenge; the app signs
  the proof and the gathered information as one answer; botkit checks it,
  and the person passes only if botkit's gating and the gathered
  information are both valid, or goes back to the pages. *"for the
  onboarding bot, "Provider specific information gathering" is the 3
  questions guide harness collecting. for onboarding case, gating will
  only pass if the proof/challenge is valid and onboarding bot provider's
  3 questions are valid."* Offered that reading, with the provider's
  check as a `Validate` hook and botkit admitting on a pass, the
  requester answered *"update and clean up the architecture diagram based
  on your understanding."*
- **The experience: app-opened pages, no friction.** *"We need to make it
  smooth, idiot-proof, and extremely simple for the user … They just
  don't feel the friction, and everything just magically happens. After
  they pass the gating, sign-up etc, they start talking with the bot."*
  Offered the journey under §The person's journey, picked *"Yes,
  app-opened pages"*: the freechat gate change is in this task.
- **No invitation link in this version.** *"We don't need to worry about
  the invitation link in this version. It's for the future."*
- **Removal is generic, and the provider is told.** *"Whenever the user
  removed the bot from their contacts list, the bot SDK should trigger a
  contact removal from this bot contact to remove the user from the bot
  contact. The SDK should send an event or trigger a registry to the bot
  provider to delete the user's account."*
- **botkit wraps the `botropolis` CLI.** Picked *"The botropolis CLI,
  behind an interface"*: *"botkit is a wrapper on top of the botropolis cli
  to encapsulate it and expose public interfaces which can be used by all
  3rd party bot providers"*. The CLI calls sit in botkit's `internal/`
  package, which a provider's code cannot import; providers use only
  botkit's public API.

- **The app's screen for the page step.** Drawn in freechat's
  `docs/ui-designs/human-gate.html` §7, The provider's own pages (the
  requester picked that page, 2026-12-04, *"freechat's human-gate.html"*).
  At the requester's ask (2026-12-04) the gate's Continue became a round
  send button with a paper-plane icon, as in Slack and Discord, the same
  everywhere in the app something typed is sent; and the little bot, on
  a pass, flies to its 1:1 chat's row in the chat list. Approved by the
  requester, 2026-12-04, *"Approve the screen"*.

- **The bot provider data cache: `Data` carried by the app, sealed.**
  Between botkit's pass and the person's app adding the bot, the chat
  where `Data()` lives does not exist yet, so a restart of the bot then
  would lose it. Offered keeping it in the app with a time limit, the
  person's memory capability, or dropping the restart case, the requester
  answered (2026-12-04): *"let's do it in the app, sealed. Let's add this
  as a proper feature called bot provider data cache. we need a setting
  page to allow the user to list all of those data caches from different
  providers. the user can delete one specific cache or clear all of them
  with one button click"*. What was offered: botkit seals `Data` with its
  seal key, bound to the person's account with an expiry, into the pass;
  the app keeps it hidden and, right after adding the bot, sends it to
  the bot as a hidden message; botkit checks the seal, the account and
  the expiry, and keeps it in the chat as its hidden trace. Then, at the
  requester's ask (2026-12-04): *"Also we need to add a size limit cap to
  the data cache so that no one can store huge amount of data
  maliciously. a new page in freechat for it"*. Its screens and rules are
  freechat's `docs/ui-designs/provider-data-cache.html`, approved by the
  requester (2026-12-04, *"Approve the screens"*): Settings › Provider
  data; at most 8 KB a cache, 64 KB and 16 caches together, the oldest
  deleted first; deleted once handed to the bot, or after 1 hour, the
  seal's expiry.
- **One instance per bot, its state in memory.** The repository's rule
  (`AGENTS.md`, *Scalable and fault tolerant*) keeps state that
  correctness depends on in shared storage. Asked whether botkit may run
  one instance per bot, as a bot is one Botropolis profile with one
  `listen`, keeping its limits, the people let in and not yet arrived,
  removals in progress and loaded sessions in memory (a restart resets
  the limits; a person's data is in their chat or their app's cache, and
  a removal is read again from the inbox), the requester picked *"Yes,
  one instance per bot, state in memory"* (2026-12-04), the rule
  excepted for botkit.
- **A bot's notes: `Session.Note` and `Session.Notes`.** A bot that
  keeps its memory of a person in their chat, as the onboarding bot
  keeps its welcome and compaction records, writes and reads it as
  hidden notes there, never returned with botkit's own record of
  `Data()`. Not the bot provider data cache, which carries the one
  `Data` a pass gives until the chat exists; nor Bot memory
  (`memory_write`), 16 KB a bot behind the person's Allow. Proposed in
  onboarding-bot's `docs/on-botkit-design.md`; after asking what it is
  beside the data cache and where a note is stored, the requester
  answered (2026-12-04) *"Approve it now"*.
- **Event handlers by type: `Config.Events` and `Kit.Handle`.** A
  capability's answers queued behind the `Messages` call that waits for
  them never reach it (the onboarding bot's tour). Asked how the tour
  should wait, the requester answered (2026-12-04) *"Why do those
  communication messages have to go through the message channel? They
  should be a different event handler. For different message types a bot
  provider can register different event handlers"*, then, shown the API,
  *"Build this event system unless you see any problems or concerns"*.
  As `Handler` is an interface, asked where handlers are registered,
  they answered *"Config for the constructor at bootstrapping with `new`
  method to register at runtime dynamically both are saved into the same
  event handling map"*, and picked *"Build it"* for the API below
  (2026-12-04): an event of a registered type goes to its handler as it
  arrives, never behind `Messages`; a type with no handler goes to
  `Messages`. Asked how to go on with four rules beyond that, the
  requester picked *"Approve all four"* (2026-12-04): each person's
  events of one type run one at a time, in order, on their own queue for
  that type, apart from their other types; they are not counted among
  the person's messages a minute; botkit keeps chat messages, contact
  events and the empty type `""` its own, a handler for one refused;
  and, with no room for the queue, the person is told `Words.Busy`, as
  for a message.
- **`Session.Cancel`, `Message.Skipped`, and `History` up to 1000.** The
  onboarding bot cancels a tour's call the person has not allowed in
  time, tells its model an answer skipped its question, and reads up to
  the latest 1000 messages. Shown each, the requester picked *"Add all
  three to botkit"* (2026-12-04). `Cancel` takes only an unanswered call
  made on the session's own person's app, so a session reaches no other
  person. Proposed by onboarding-bot-100, beyond what the requester
  chose: the latest 64 unanswered calls per person are kept for
  `Cancel`, in memory only, so a call made before a restart is refused;
  and `Notes` reads up to 1000 too, as it shares `History`'s cap. Told
  that a result matching no call is kept, up to 64 per person, until
  they remove the bot, the requester picked *"Fix all of Kai's points"*
  (2026-12-04) over dropping such results.
- **`Session.Traces`: the bot's own records kept before botkit.** The
  onboarding bot kept its welcome and compaction records as hidden
  traces before it moved onto botkit, which `Notes` does not read. Told
  that the requester's *"read the old records too"* needs botkit to read
  them, the requester picked *"New botkit call"* (2026-12-04) for the
  call the question put to them: one giving *"the bot's own hidden
  records in its chat with that person, other than botkit's notes and
  its own data record, at most 1000"*. Proposed by onboarding-bot-100,
  beyond what the requester chose: its name, `Session.Traces`, and its
  type `MessageTrace`; that it leaves out a deleted trace, and one with
  no text, as freechat gives a trace before its text has arrived; and
  that `Notes` leaves out a deleted note too. freechat clears a deleted
  trace's text, which already leaves it out; the deleted check keeps it
  out without relying on that. The requester picked keeping it with
  that reason (2026-12-04, *"Fix it, keep the check"*). The question
  quoted is the one put to the requester in their chat, message
  `837482214ab1`; *"read the old records too"* is the requester's own
  answer before it, message `7008eda131b5`.

- **Agent harnesses: Claude Code, OpenCode and Codex behind one
  contract (task 382, 2026-12-15).** The requester's ask: *"run bots on
  OpenCode or Codex, easy to switch"*; in their words, *"we don't change
  any current behaviours but simply make alternative implementations of
  the agent contract with opencode and codex as we did for claude"*. On
  where the contract lives: *"the best is to unify agent harness
  contract so that we use the same agent harness contract everywhere.
  However, unification would only work if the agent harness contract
  makes sense for both botkit and devteam"*. Shown that devteam's
  contract (`internal/agent`) fits a bot as it is, but for its usage
  read and its LockedDown, Lean and BashGuard options, the requester
  picked *"Yes, unify as proposed"*: botkit holds the one contract and
  the three harnesses as public packages, Claude Code and OpenCode moved
  from devteam unchanged, Codex new, and devteam then imports them and
  deletes its own copies. §Agent harnesses is the design.

## Approved design

Its flow is drawn at
<https://diagramtale.com/#d=3cf53eb2-a331-493d-93d5-3681ac5d7bd8>, and its
parts are in [`architecture.md`](architecture.md).

### The person's journey

1. They tap the provider's gate link anywhere (a site, an ad, a message);
   it opens the Botropolis app, which opens the provider's pages.
2. While the pages gather the provider's own information (a sign-up, a
   survey, questions: for the onboarding bot, the Guide's three
   questions), the app quietly fetches botkit's sealed challenge.
3. The app solves the proof of work and App Attest, and signs the
   account, the proof and the gathered information as one answer.
4. botkit checks it, an answer whose gathered information is missing
   or not a JSON object refused, as `gate check` does not require it;
   the provider's `Validate` judges the gathered information. Both
   valid: botkit admits the person, and the app adds the bot by itself
   and opens its chat, where the bot's first message is waiting. Either
   not: back to the pages.

A provider with no pages has nothing gathered and no `Validate`: one tap,
the proof, and the chat opens.

### The four parts

#### 1. Gating

What it is: keeping scripts out and letting in only those the provider
wants, once (freechat `docs/human-gate-design.md`, *"it should only
gate once"*), the provider's information bound to the account by the
account's own signature.

- botkit's part, always on, for every provider: the gate address the app
  calls; the sealed challenge; checking the signed answer with `gate
  check` (the account's signature, proof of work, App Attest, single use,
  expiry); the limits (people let in an hour, challenges a minute). A
  provider writes no code for it.
- The provider's part, optional: its pages, at the `LandingPage` URL it
  configures, gather whatever it needs and hand it to the app to sign
  (freechat's page step, below); botkit never reads or shapes it. Its
  `Validate(ctx, account, gathered)` hook judges it, and returns whether
  to let the person in and the `data` to keep beside them.
- **Both valid, or back to the pages.** botkit asks `Validate` only once
  its own check passed, so the provider never judges a script's answer.
  A refusal tells the app to go back to the pages, never saying why, as
  every refusal of the human gate does.
- No pages configured: nothing gathered, no `Validate`; botkit's check
  alone decides.

#### 2. Provisioning

What it is: everything between "both valid" and the first message.

- botkit admits the person: it puts them on the bot's allowlist, so their
  app adds the bot with no request to accept, and answers the app with
  the pass that tells it to open the chat. The `data` `Validate` returned
  (the provider's own user ID, say) is given back on every session as
  `Data()`. The provider keys its own records by the account ID
  `Validate` was given, the one `Removed` names.
- `kit.Run(ctx)`: makes or finds the bot's account and profile, and keeps
  it online (`listen`). A `listen` or `inbox --follow` that ends is
  started again after 5 seconds, each end logged at Error to
  `Config.Log`, botkit's one way to tell the provider of a failure it
  recovers from itself. Approved by the requester (2026-12-04):
  *"Approve the 5-second restart"*.
- Once the person's app has added the bot, botkit makes their session and
  calls `Admitted`, where the provider greets them.

#### 3. Account isolation

What it is: each person's messages handed to the provider in a session
of their own, which no other account can reach (the requester: *"one
botropolis account can't access the messages for other botropolis
accounts"*).

- `kit.Run` follows the bot's inbox and moves the done position past an
  event only once it, and every one before it, is handled, so a restart
  replays what was not.
- The provider implements a `Handler`:

```go
type Handler interface {
    // Validate: judge what the provider's pages gathered, signed by the account;
    // pass and data to keep, or not. Called only after botkit's own check passed.
    Validate(ctx context.Context, account string, gathered json.RawMessage) (Verdict, error)
    // Admitted: the person added the bot after they were let in; greet them.
    Admitted(ctx context.Context, session *Session) error
    // Messages: what they wrote; what arrived while their last call ran comes together.
    Messages(ctx context.Context, session *Session, messages []Message) error
    // Removed: see Termination. An error has it called again.
    Removed(ctx context.Context, account string) error
}
```

- A `Session` acts for one person only: `Account()`, `Data()`, `Send`,
  `Ask` (a question message), `History` (their chat with the bot, up to
  1000 messages, an answer that skipped its question `Skipped`),
  `CallCapability` (on their app) and `Cancel` (an unanswered call of
  theirs), `Note` and `Notes` (the bot's hidden notes in that chat).
  *Later (2026-12-04, `Session.Traces`): and `Traces` (the bot's own
  hidden traces there, sent without botkit).*
- Bounded: at most `MostLoaded` sessions loaded at once, a quiet one
  unloaded, losing nothing; a person past the cap or writing too fast is
  told so, in words the provider can change. *Later (2026-12-04, event
  handlers by type): the queues of registered types are bounded apart,
  at most `MostLoaded` of them loaded at once, a quiet one unloaded; for
  an event past it, the person is told `Busy` too.*
- Every failure told: a handler's error is logged with the account ID and
  told to the person in plain words; nothing they wrote is logged.
- One session per account ID; its events are handled one at a time, in
  order; different people's run side by side. *Later (2026-12-04, event
  handlers by type): an event of a type with a registered handler runs
  on the person's queue for that type instead, one at a time and in
  order within it, beside their session.*
- The API gives the provider no way across: a `Session` is made by botkit
  for one account, its `History` reads only the direct chat with that
  account, its `Send`, `Ask` and `CallCapability` go only to that
  account, its `Cancel` cancels only a call made on that account's app,
  its `Note` and `Notes` keep and read the bot's notes in that chat
  alone, and there is no call taking another account ID. The
  `botropolis` client, which could, is internal to botkit.
- Direct chats only: botkit ignores group messages, where accounts'
  messages are mixed (groups: a later version).
- Nothing on disk of botkit's own: `Data()` is kept in the person's
  chat as a hidden trace, a record written each time they are let in,
  before `Admitted`, an empty one when `Validate` gave no `Data`, so a
  person let in again while their chat survives never gets their earlier
  data. The newest record is the one read, from the chat's end back, so
  a read costs as many traces as the bot wrote after it: the notes kept
  since. It survives a restart and goes when the chat goes. Each note is
  a hidden trace too, marked as a note, so neither is read as the other.
  Until the chat exists, the app carries the data, sealed: the bot
  provider data cache (§Decided). If the app hands no cache back after a
  restart, no record is written, and an earlier record in a chat that
  survived is read. A write or read of a record that fails is tried
  again, after a growing wait, before the `Handler` is called; never is
  the `Handler` called with the data missing.
- No event is lost: the done position moves past an event only once it
  is handled (a failed move tried again), and an inbox line botkit
  cannot read ends `inbox --follow`, which starts again after the done
  position, rather than being skipped. An event past 16 MiB (a person
  can send one, as Botropolis takes messages up to 64 MB) is the one
  exception, so it cannot hold the inbox: botkit reads it through,
  keeping none of it but its own top-level event number and author,
  never those a sender writes inside its content, logs an Error naming
  the person's account and the event, and moves the done position past
  it; only that event is lost, and the `Handler` never hears of it. One
  that names no event number of its own, or names its number or its
  author twice, ends `inbox --follow` as an unreadable line does.
  Decided by the requester (2026-12-04): *"Skip the unreadable line"*.
- Tested: two people writing at once, each session sees only its own
  messages and history, and model output naming another account cannot
  send to it.

#### 4. Termination

What it is: one path for every provider, started by the person removing
the bot or by the provider calling `kit.Remove(ctx, account)`.

1. botkit stops the person's session and drops its queue and counts.
2. It removes the person from the bot's contacts and allowlist, so coming
   back means the gate again. Botropolis removes contacts mutually
   (freechat `docs/device-sync-design.md`), so after the person's removal
   the bot's side may be gone already: botkit removes what is left, a
   failed removal tried again with a growing wait. The chat, and `Data()`
   with it, is deleted by Botropolis with the contact.
3. It calls `Removed(account)`, the provider's hook for deleting its own
   account for the person, found by the account ID it was given at
   `Validate` (the chat, and `Data()` in it, may be gone already). An error,
   or a crash before it returns, has it called again, after a restart
   too: the done position moves past the removal only once `Removed`
   returns nil. The provider makes its deletion safe to repeat.

### The three repositories

| Repository | What it holds |
|------------|---------------|
| `diagramtale/botropolis-botkit` | gating, provisioning, account isolation and termination, a provider's API, an example bot |
| `diagramtale/freechat` | the gate's page step: the app opening the provider's pages in the gate flow, signing what they gathered with the proof, and finishing on the pass or going back to the pages |
| `diagramtale/onboarding-bot` | its domain only (the Guide's model, prompts, tour, its welcome questions as its gating pages), on botkit |

What moves from onboarding-bot into botkit:

| In onboarding-bot | In botkit |
|-------------------|-----------|
| `internal/botropolis` | its internal Botropolis client, the Guide-only parts left behind |
| `internal/bot` | provisioning, isolation and termination: routes events to the `Handler` |
| `internal/harness` | isolation: sessions of `Event`s, not of `turn.TurnHappening` |
| `internal/limits` | gating's and isolation's limits |
| `internal/gate`'s HTTPS and `gate check` plumbing | gating; its questions stay in onboarding-bot |
| `cmd/onboarding-bot`'s account making and keeping online | `kit.Run` |

What stays in onboarding-bot: `model`, `prompts`, `openrouter`,
`agentloop`, `turn`, `tour`, `welcome`, and a `Handler` joining them to
botkit. Two couplings are cut: `bot` and `harness` import
`turn.TurnHappening`, and `gate` calls `welcome` directly.

### botkit's API, as a provider writes it

```go
kit, err := botkit.New(botkit.Config{
    Profile:     "my-bot",                    // the bot's Botropolis profile
    CLI:         "/usr/local/bin/botropolis",
    Password:    password,                    // opens the profile's keys
    Gate:        "https://example.com/gate",  // where GateHandler is served
    SealKey:     sealKey,                     // 64 hex digits, from the environment
    LandingPage: "https://example.com/start", // "" for no pages of its own
    Sessions:    botkit.SessionConfig{MostLoaded: 500, QuietAfter: 10 * time.Minute},
    Limits:      botkit.LimitConfig{MessagesPerMinute: 20, AdmissionsPerHour: 200},
}, myHandler)

// GateHandler serves /challenge and /answer relative to where it is
// mounted: under Config.Gate, its prefix stripped
http.Handle("/gate/", http.StripPrefix("/gate", kit.GateHandler()))
go kit.Run(ctx)

// When the provider closes a person's account itself:
err = kit.Remove(ctx, account)
```

The `Password` and `Gate` fields, mounting `GateHandler` with
`http.StripPrefix`, and `Remove`'s contract below: approved by the
requester (2026-12-04, *"Approve these API changes"*).

`Profile`, `CLI`, `Password`, `Gate` and `SealKey` are required; the
rest take their defaults when left out. `PassKey` and `PassKeyIdentifier`,
together or neither, sign each pass (§A pass signed by the provider's
key). `Remove` returns nil once the
person is removed and `Removed` has returned nil, or once botkit finds
them let in again during the removal, when they are left in and
`Removed` is not called. It returns `ctx`'s error when `ctx` ends first,
as when the provider's process stops, and the provider calls it again,
as `Removed` is safe to repeat: a contact already gone counts as
removed. The API has no other call taking an account ID.

### Reading the person's messages

Botropolis task 350 (freechat's `docs/read-messages-design.md`): with
the person's consent, a bot reads their own messages in all their 1:1
chats and groups, with the filters of its own history, and downloads
their files. In botkit they are three calls of the person's `Session`,
reaching that person alone, as every `Session` call does: picked by
CobbleStamp (2026-12-12, in task 350's 1:1 chat, *"Session methods, no
account argument"*), over Kit calls taking an account, which would
break account isolation.

```go
read, err := session.ReadMessages(ctx, botkit.MessageQuery{Search: "invoice", Limit: 50})
chats, err := session.MessageChats(ctx)
file, err := session.DownloadMessageFile(ctx, conversation, message, "")
```

Each runs `botropolis capabilities call <person> <person> messages_*`,
its arguments on standard input, within 5 minutes, as the person may
take 2 to answer the first read's prompt. A refusal is a
`MessagesRefused` naming its code alone (`denied`, `offline`,
`timed_out`, …), never the words around it.

### Capabilities and tool definitions

Botropolis task 337 (freechat's `docs/pluggable-capabilities-design.md`
§The bot side, approved by CobbleStamp, freechat #1804) asks for
`Capabilities(account)`, `OnCapabilitiesChanged(handler)` and
`ToolDefinitions(account)`. In botkit the account is the person's
`Session`, as for reading their messages: proposed by botropolis-337,
following CobbleStamp's pick for task 350, *"Session methods, no
account argument"*, so they reach that person alone.

```go
capabilities, err := session.Capabilities(ctx)    // []botkit.Capability, each with its Bundle, nil when built in
tools, err := session.ToolDefinitions(ctx)        // []botkit.ToolDefinition{Name, Description, InputSchema}
err = kit.OnCapabilitiesChanged(func(ctx context.Context, session *botkit.Session, event botkit.Event) error { … })
request, err := session.CallCapability(ctx, tools[0].Name, modelsArguments)
```

- `Capabilities` runs `botropolis capabilities <person>`, as the
  person's devices sent them to the bot's: none when none runs the app.
- `ToolDefinitions` is the listing's capability bundle commands of the
  Computer Use category, each named for it with its own description and
  input schema (an empty object's when it gives none); a built-in
  capability is left out. `ToolDefinitionsOf` does the same with a
  listing already read.
- `OnCapabilitiesChanged` is `Kit.Handle` for `capabilities_changed`,
  which `listen` tells only when the person's list really changed (a
  name, a description, a schema or a bundle's version). It runs in the
  person's Session, on their lane, as every handler by type does.

### Acting as the person in their chats

Botropolis task 350 then adds sending (freechat's
`docs/send-messages-design.md`, approved by CobbleStamp, freechat
#1836): with the person's consent, given apart from reading, a bot
sends, edits and deletes messages and reacts in their 1:1 chats and
groups as them, with nothing showing it was a bot. That design names
botkit's four calls of the person's `Session`, reaching that person
alone, as reading's do:

```go
hash, err := session.SendMessageAs(ctx, botkit.MessageAs{Conversation: group, Text: "On my way"})
err = session.EditMessageAs(ctx, botkit.MessageEditAs{Conversation: group, Message: hash, Text: "On my way, 5 min"})
err = session.DeleteMessageAs(ctx, group, hash)
err = session.ReactAs(ctx, group, message, "👍", false)
```

Each runs `capabilities call <person> <person> messages_*` as reading's
do. `MessageAs` takes every kind `messages_send` takes: a text, a
thread reply, a JSON message, a question, a progress (`Steps`,
`Status`), a customised message (`Template`, `JSON`, `People`,
`Service`), a contact card (`ContactCard`, `Name`, `Note`) and a file;
`MessageEditAs` a new text, a progress's steps or a customised message's
parts. `MessageAs.File`, a path on the bot's machine, is made absolute; the
person's device fetches it from the bot's `listen`. A call missing its
conversation, message or emoji is refused before any call; a refusal is
a `MessagesRefused` by its code, also `not_found`, `not_yours`,
`too_large` and `rate_limited`.

### Taking turns on the bot's own Mac

Botropolis task 21 (freechat's `docs/computer-use-design.md`, *Bots
taking turns on their own Mac*): several bots on one Mac take turns at
its screen, each turn opened with a `wait` and a `lease`, used and
closed. A third-party bot running there takes its turns as devteam's
bots do, through its person's `Session`: botkit's `Session` gaining the
`desktop_*` calls on the bot's own account was approved by CobbleStamp
in freechat #2171, as that design's criterion 8. The calls go to the
bot's own account, never the person's: the Mac is the bot's.

```go
turn, err := session.OpenDesktop(ctx, botkit.DesktopTurn{Wait: 30 * time.Second, Lease: 10 * time.Minute})
shot, err := turn.Call(ctx, "desktop_screenshot", json.RawMessage(`{"display": 1}`))
err = turn.Close(ctx)
```

Each runs `botropolis capabilities call <bot> <bot> desktop_*`, its
arguments on standard input, answered by the bot's own `listen
--computer-use` on that Mac. `Wait` is whole seconds in line before the
open is refused `busy` (0 at once, `WaitForTurn` until its turn, asked
with no `wait`), and the open is given up 2 minutes past it; `Lease` is
the turn's length, 0 until `Close`. Every other call names the session
for the bot and is given 2 minutes. A refusal is a `DesktopRefused`
naming its code alone (`busy`, `session_ended`, `refused`, …), never
the words around it, which may quote typed text.

### Event handlers by type

```go
type EventHandler func(ctx context.Context, session *botkit.Session, event botkit.Event) error

kit, err := botkit.New(botkit.Config{
    // ...
    Events: map[string]botkit.EventHandler{
        botkit.MessageCapabilityResult: tour.Deliver,
    },
}, myHandler)

// at any time, before or during Run, from any goroutine:
err = kit.Handle(botkit.MessageCapabilityProgress, tour.Progress) // registers or replaces
err = kit.Handle(botkit.MessageCapabilityProgress, nil)           // removes: back to Messages
```

`Config.Events` and `Kit.Handle` fill one map. The types botkit owns,
`message`, `contact_accepted`, `contact_removed` and `oversized`, and
`""`, are refused: `New` and `Handle` return an error. An event goes to
the handler the map holds as it arrives; one already queued for a
handler stays with it. Events of one type for one person run one at a
time, in order, on their queue for that type, beside that person's
`Messages` and their other types, not counted among the person's
messages a minute; the `Session` given is theirs, with their `Data`.
These queues are bounded as sessions are, apart from them: at most
`MostLoaded` loaded, one quiet for `QuietAfter` unloaded; an event with
no room for its queue is passed over, the person told `Words.Busy`. The
requester approved these four rules, the queues, not counting, the owned
types and `Busy` (2026-12-04, *"Approve all four"*). A handler's error
is logged and the person told, as `Messages`'s is. Only an event in the
person's direct chat with the bot reaches a handler; one in a group,
naming no chat, or from the bot itself, is left, as a message is. A
removal cuts the person's running handlers short and drops their queued
events.

### Rotating the secrets

The requester asked for *"the rotation mechanism for both secrets"*
(2026-12-04): a provider's admin changes a secret while the bot runs,
for example because it leaked, with no interruption for anyone. They
rejected anything that could lock the admin out, or that asks for the
old password: *"There is no need for them to confirm what their old
password is. Just let them set the new password and the bot should
immediately work with the new password."* They picked *"Approve the
design"* for the design below (2026-12-04). botkit stores neither
secret: the provider keeps both, and passes the new one in.

**The password: `Kit.ChangePassword(ctx, newPassword)`.**

1. botkit stops its own `listen` and `inbox --follow`, and waits for
   them, and for any other command of the bot's, to end, for as long as
   the call's context allows. A running `listen` locks the keys under
   the password it started with whenever it saves them (a new
   encryption key, a device revoked), so it would undo the change. A
   handler that sends meanwhile still sends, with the old password,
   before the change. A `Handler` method may call `ChangePassword`:
   events are handled apart from `inbox --follow`.
2. botkit runs freechat's `botropolis account password` command. It
   opens the profile's keys with the password botkit is running with
   (`BOTROPOLIS_PASSWORD`) and locks them under the new one
   (`BOTROPOLIS_NEW_PASSWORD`), read and written in one transaction. If
   they already open with the new password, it leaves them as they are
   and succeeds, a password the Keychain kept written again. It prints
   no password.
3. botkit uses the new password for every later command, and starts
   `listen` and `inbox --follow` again with it at once. The gate keeps
   answering throughout. Messages that arrive while they are stopped
   wait and are delivered.
4. From then on, only the new password opens the keys. The admin's next
   start uses the new password in `Config.Password`.

A change can fail after the keys were written. When the command's time
runs out, botkit runs it again with the new password as the current
one, which succeeds only if the keys already open with it; if so, the
change is taken as made. When the Keychain refuses the new password,
the command fails on every run, though the keys are already under the
new one, so `ChangePassword` returns the error and the bot goes on with
the old password, which no longer opens them: the admin calls it again
once the Keychain takes the password, or restarts the bot with the new
one, saved in `Config.Password` before the call. Whenever
`ChangePassword` returns an error, whether the keys changed is unknown,
and either of these finishes it.

The write is all or nothing: a crash mid-change leaves the keys under
the old password or the new one, and the admin has both. While the bot
is stopped, nothing holds its keys open, so only the current password
opens them: a stopped bot is started with its current password, then
changed. If the profile's folder leaked together with the old password,
the account's keys must be treated as exposed, and a new password does
not undo that.

**The seal key: `Kit.RotateSealKey(newSealKey)`.**

1. From that moment, botkit seals every new challenge and cache under
   the new key.
2. For an hour (`providerdata.Lifetime`: a challenge lasts 2 minutes, a
   cache at most an hour), it still accepts the old key, then drops it
   by itself. A second `gate check --serve` runs under the old key, and
   an answer the first check refuses as `seal` goes to it. A challenge
   opens under one key only, so each check's record of challenges
   already taken still lets each challenge through once. A cache that
   does not open under the new key is opened under the old one.
3. Optional `Config.PreviousSealKey` covers a restart within that hour:
   botkit accepts that key for an hour after start. It must not be the
   same as `SealKey`.

Neither needs a restart. The seal key needs no freechat change, because
the CLI already names a bad seal as `seal`.

### A pass signed by the provider's key (instant contacts)

Botropolis task 291, freechat's
[`docs/instant-contacts-design.md`](https://github.com/diagramtale/freechat/blob/main/docs/instant-contacts-design.md)
§4 and §8, approved by CobbleStamp (freechat #1659): our onboarding
gate's pass carries the Guide's acceptance of the person and our
signature, so their app adds the Guide at once, with no confirmation.
The pass is built here, so the change is here; CobbleStamp picked
having botkit changed for it (2026-12-08, *"Add botkit to the task"*,
in their 1:1 chat with botropolis-291), as one optional setting that
signs the pass and adds the bot's acceptance. The rest below is
proposed by botropolis-291.

- `Config.PassKey`, the Ed25519 private key's 32-byte seed in base64,
  kept secret, and `Config.PassKeyIdentifier`, its ID in freechat's key file
  (`/.well-known/botropolis-gate-keys.json`). Both or neither: `New`
  refuses one alone, or a key that is not 32 bytes.
- With a key, a pass naming the bot also carries `acceptance`, the bot's
  `contact preaccept <account> --for 86400` as the CLI printed it, and
  `signed`: `{key_id, issued_at, expires_at, signature}`, `expires_at` a
  day after `issued_at`, the signature Ed25519 over `freechat gate pass
  v1`, a zero byte, then the canonical JSON (keys sorted, no spaces) of
  `{acceptance_nonce, contacts, expires_at, issued_at, passed_account}`,
  in hex, as freechat's `gate_pass::sign` makes it.
- **A failure leaves the pass unsigned**, as with no key: an acceptance
  that cannot be made is logged, and the pass goes as today's, which the
  app asks the person about first. The person is still let in.
- With no key, nothing changes.

### The gate's page step (freechat)

The human gate without pages asks free-text questions in the app's own
screens, the provider's context carried sealed in the challenge. The
page step puts the provider's pages in their place:

1. The app opens the gate link and fetches the challenge from the gate
   address. botkit's challenge carries the `LandingPage` URL, or none.
2. With pages, the app opens them full screen inside the gate flow and,
   meanwhile, solves the work. The pages talk to the provider's own
   server as they like; when they are done, they hand the app what they
   gathered (a JSON object, at most 8 KiB, the gate's context limit).
3. The app signs the account, the proof and the gathered information as
   one answer and sends it to the gate address.
4. botkit checks it, then calls `Validate`. Both valid: the pass,
   `{"passed": true, "bot", ...}`, and the app adds the bot and opens its
   chat. Not: the app goes back to the pages, with a fresh challenge.

Its exact protocol (how the pages hand the app what they gathered, and
are told to start again), and the app's screen (the pages in the gate
flow, loading, failure, cancel), are designed in freechat beside
`human-gate-design.md`, the screen drawn in freechat's `docs/ui-designs/`
and approved before it is built.

### The onboarding bot, on botkit

Its experience stays as it is. Its pages are its three questions, moved
from the app's native question screens: the Guide's harness asks them,
the pages hand the app the conversation, and its `Validate` has its
welcome model judge it, returning what the welcome learned as
`data`; its `Admitted` greets the person with it.

### Agent harnesses

*Task 382: approved by the requester with its acceptance criteria, 21
to 26 (2026-12-15, "Approve"), after asking whether devteam then
uses botkit's contract directly, keeping no copy of its own: it does.
The moved code follows botkit's code rules (AGENTS.md Iron Law 8 and
§Code Quality), exported names included: decided by the requester
(2026-12-15, "Apply all of botkit's rules"), when asked whether to
apply them, apply only docstrings and types, or exempt `agent/`.*

A bot whose brain is an AI coding agent runs it through one contract,
the one devteam's bots already run on, so the bot's code never names
the agent: Claude Code, OpenCode or Codex is picked by a name in the
bot's configuration. botkit holds the contract and the three
harnesses; devteam imports them in place of its own
(`internal/agent`, `internal/claude`, `internal/opencode`).

#### The packages

| Package | Holds |
|---------|-------|
| `agent` | the contract, moved from devteam's `internal/agent`: `Starter`, `Session`, `SessionRequest`, `Turn`, `Step`, `Status`, and the optional `Steerer`, `Compactor`, `MCPSignIn`, `UsageReader` and `ConversationChecker`; the standard library only |
| `agent/claudecode` | Claude Code, moved from devteam's `internal/claude`: `claude -p` on stream-json, one process per session |
| `agent/opencode` | OpenCode, moved from devteam's `internal/opencode`: one `opencode serve` per session over its HTTP API, and installing a pinned OpenCode where none is found |
| `agent/codex` | Codex, new: one `codex app-server` per session over its JSON-RPC on standard input and output |
| `agent/harness` | the switch: `harness.New(name, options)` gives the `agent.Starter` of `claude-code`, `opencode` or `codex`, and refuses any other name |

#### The contract

It is devteam's, with three changes, so it holds nothing only devteam
uses:

- `Usage` (the Allowance widget's read) and `HasConversation` leave
  `Session` for the optional interfaces `UsageReader` and
  `ConversationChecker`, as `Steerer` and `Compactor` already are. A
  caller asks a session for them by type assertion.
- `SessionRequest`'s `LockedDown`, `Lean`, `StrictMCP`, `MCPServers`
  and `BashGuard` stay as options. A harness that has no such thing
  ignores it, as a Codex launcher does today, and says so in its
  package's docs. `LockedDown`, no built-in tools and no tool server
  but the request's, is kept by all three, as it is what a bot open to
  the public runs with: Claude Code by `--tools ""` and
  `--strict-mcp-config`; OpenCode by its permissions, all denied but
  the tool server's; Codex by a read-only sandbox, approval never
  asked, and no MCP server but the request's.
- `Launcher` is *the program that starts the agent, by name or path;
  empty runs the harness's own (`claude`, `opencode`, `codex`)*.
  devteam's profile launchers (kept launchers, their environment and
  folders) stay in devteam: a starter takes an optional `Launchers`
  resolver turning a launcher into its command and environment, which
  devteam gives from its `internal/launcher` and botkit leaves out.
- Its names follow botkit's code rules: no initialism nor abbreviation,
  so `SessionID` is `SessionIdentifier`, `ToolCall.ID` is
  `ToolCall.Identifier` and a `ctx` parameter is `callContext`; every
  variable's type is written and every file and exported item has its
  docstring. devteam follows the renamed names when it imports them.

What a session does is unchanged: `Ask` one turn at a time, naming its
origin, with the turn's progress as it changes; `Interrupt`, `Stop`,
`SwitchModel`, `Status`; `Continue` taking up the newest conversation
of the working folder; turns the agent runs by itself to
`OnUnaskedTurn`.

`OnCallUsage` tells a session's caller the tokens of each call the
agent makes to its model, for devteam's Status widget figures. botkit
reports them, rather than devteam reading Claude Code's session logs:
CobbleStamp (BotDevTeam #441). Claude Code tells them; Codex and
OpenCode do not yet.

#### Codex

`codex app-server` runs in the session's working folder with the
request's environment, the tool server and `MCPServers` given as
`-c mcp_servers.<name>…` overrides. The session sends `initialize`,
then `thread/start` (or, on `Continue`, `thread/resume` of the folder's
newest thread from `thread/list`), with the instructions as the
thread's developer instructions and the model when one is named.
A starter can opt into Codex's automatic review for both new and resumed
threads with `CodexStarter.AutoReview`. A bot has no human at the
terminal to answer approval prompts. Codex can review eligible actions
itself, including MCP calls. The default and every `LockedDown` session
keep `never`. Trusted callers that need commands outside the workspace
without prompts can select [unattended sessions](../agent/codex/README.md#unattended-sessions)
on the starter. A message cannot set the policy. Both thread methods
must confirm the requested access before a turn (`TestUnattendedThreads`,
`TestUnattendedRestrictions`, `TestUnattendedConflictAndLockdown`).

Each `Ask` is a `turn/start`. The turn's `item/started` and
`item/completed` notifications become its `Steps` (agent messages as
text, MCP and command calls as tool calls, failed calls as tool
failures), and `turn/completed` ends it with the last agent message as
its `Text`. `Interrupt` is `turn/interrupt`, `Steer` is `turn/steer`,
`Compact` is `thread/compact/start`, `SwitchModel` applies to the next
`turn/start`, `Status` reads `thread/tokenUsage/updated`, `Usage` is
`account/rateLimits/read`, and the MCP sign-in is
`mcpServerStatus/list` and `mcpServer/oauth/login`. An approval the
server asks for is refused, as a bot has no one to ask. A `LockedDown`
or `StrictMCP` session reads Codex's configuration with `config/read`
and turns off, in its thread's configuration, each MCP server it gives
that is not the request's (`mcp_servers.<name>.enabled = false`), as
`-c mcp_servers={}` merges with `config.toml` and removes none. A model is in
Codex's own naming, as `model/list` gives it; `Effort` is the turn's reasoning
effort, fitted to the model the thread runs on (as `thread/start` or
`SwitchModel` names it): the effort asked when `model/list` lists it among
the model's supported efforts, else the model's default effort; the effort
asked, `OnWarning` told, when the models cannot be read. Codex signs in
in `CODEX_HOME`, which a bot sets through `Environment`.

Outside a session, `codex.OpenAccounts` starts a short-lived `codex
app-server` on a launcher's program and whole environment, for a setup
wizard, as `CodexAccounts`:
`Account` is `account/read`; `StartLogin` is `account/login/start` by
device code (an address and a one-time code), browser link or secret key,
`WaitLogin` waits for its `account/login/completed` and `CancelLogin` is
`account/login/cancel`; `Models` is every page of `model/list`; `Usage`
is `account/rateLimits/read`, as a session's; `NewestThread` is the
newest thread `thread/list` gives for the launcher's folder, so a
conversation can be carried to another `CODEX_HOME`. Codex keeps any secret
key without checking it: whether it works shows in `Usage` or a turn. The secret key is passed to
Codex alone, which keeps it in its own store
(BotDevTeam's `docs/codex-harness-design.md`).

#### Switching, as a provider writes it

```go
var starter agent.Starter
starter, err = harness.New(configuration.Harness, harness.Options{}) // "claude-code", "opencode" or "codex"
var session agent.Session
session, err = starter.Start(agent.SessionRequest{
    WorkingFolder: personFolder,        // one per person: their conversation is theirs alone
    Instructions:  "You are …",
    Model:         configuration.Model, // in the harness's own naming
    LockedDown:    true,
    ToolServer:    myTools,             // optional: the bot's own MCP server
})
var turn agent.Turn
turn, err = session.Ask(person, message.Text, nil)
```

Changing `Harness` (and the model's name) in the bot's configuration is
the whole switch. A person's session lives in a folder of their own, so
botkit's account isolation holds for the agent's conversation too.

#### The example and devteam

`examples/agentbot` is a bot answering each person through the harness
its `-harness` flag names, one session per person in a folder of their
own, locked down. devteam's switch onto botkit's packages is
behaviour-neutral: its own tests pass unchanged but for import paths
and the renamed names, and its docs point to botkit's for the contract. Letting devteam's
launchers run Codex is not part of this task.

#### Delivered in three pull requests

1. botkit, `devteam/botropolis-382`: this design, `agent`,
   `agent/claudecode`, `agent/opencode`, `agent/harness` (Codex refused
   as not yet built), the example, with the tests moved from devteam.
2. botkit, `devteam/botropolis-382-pr2`: `agent/codex`, and the switch
   taking `codex`.
3. BotDevTeam, `devteam/botropolis-382-pr3`: devteam imports botkit's
   packages and deletes `internal/agent`, `internal/claude` and
   `internal/opencode`.

## Acceptance criteria

1. botkit is a Go module at `github.com/diagramtale/botropolis-botkit`
   with the API above, each exported item with a docstring, and an
   example echo bot in its repository; it has nothing provider-specific
   (no sign-up, survey or question of its own).
2. Gating: a test shows the gate refusing a missing, forged, reused or
   expired signed answer, or one whose gathered information was changed
   after signing, and enforcing its limits, never calling `Validate` for
   such an answer; a valid answer passing only when `Validate` passes it,
   a refusal sending the app back to the pages; and, with no pages, the
   person let in on botkit's check alone.
3. Provisioning: a test shows a person let in put on the allowlist and
   the pass returned, and `Admitted` called with a session whose `Data()`
   is what `Validate` returned, also across a restart between the two,
   carried by the bot provider data cache: a cache whose seal, account or
   expiry does not hold is refused.
4. Account isolation: a test with two people writing at once shows each
   person's messages reach only their own session, once, in order, those
   waiting together, side by side across people; each session reads and
   sends only its own account's chat, and the `Session` API takes no
   other account; group messages are ignored; a restart replays only
   events past the done position; the session cap, a quiet session
   unloaded, and a person writing too fast told.
   *Later (2026-12-04, event handlers by type): a registered type's
   events reach their handler on the person's queue, not their session;
   criterion 14 tests them.*
5. Termination: a test shows the person removing the bot, and `Remove`,
   each stop the session, drop its queue and counts, remove the contact
   and the allowlist entry (retried on failure), and call `Removed` with
   the account; an error from `Removed`, or a restart before
   it returns, has it called again.
6. freechat: the app opens a challenge's pages in the gate flow, signs
   what they gathered with the proof as one answer, adds the bot and
   opens its chat on the pass, and goes back to the pages on a refusal;
   with no pages, it answers straight away; covered by tests in the app
   and the CLI (`gate challenge --pages`, and `gate check` giving back
   the gathered information the app signed; `gate answer` signs none,
   the requester, 2026-12-04, asked whether bot programs might sign it
   from a file: *"Remove it"*), its screen approved before it is built.
7. onboarding-bot imports botkit and no longer has `internal/bot`,
   `internal/harness`, `internal/limits` or the generic half of
   `internal/gate`; `make check` passes, `structure_test.go` included.
8. The onboarding bot's experience is unchanged but for its questions
   being its own pages: greeting with what the welcome learned, the tour,
   forgetting on removal.
9. freechat: one send button, round, accent, with a paper-plane icon
   (human-gate.html, Screens and parts, *Send button*), everywhere in the
   app something typed is sent: the gate's question card in place of
   Continue, the chat box, and every other box that sends typed text;
   covered by tests in the app; on a pass the little bot flies to its
   1:1 chat's row in the chat list.
10. freechat: the bot provider data cache (`provider-data-cache.html`).
    The app keeps a pass's sealed `Data` hidden, one per bot, and sends it
    to the bot as a hidden message right after adding it, then deletes
    it; one not handed over within 1 hour is deleted; at most 8 KB a
    cache (a larger one not kept, the person still let in), 64 KB and 16
    caches together, the oldest deleted first; Settings › Provider data
    lists every cache (bot, provider, size, when it is deleted), deletes
    one, and clears all, each after a confirmation; removing the bot
    deletes its cache; covered by tests in the app and the CLI.
11. `docs/bot-developer-guide.html` in botkit, approved by the
    requester (2026-12-04), who picked *"Approve the guide"* when asked
    to review the whole guide, a provider's guide to the flow and the
    SDK, asked for by the requester (2026-12-04): *"let's add a
    docs/bot-developer-guide.html to include the questions and google
    sso examples inside. let's example how the flow and sdk work"*. One
    self-contained page, light and dark, fetching nothing: the gate
    flow step by step (link, challenge, pages or question, the signed
    answer, `Validate`, admission, `Admitted`, the session, removal);
    botkit's API as a provider writes it (`Config`, `Handler`,
    `Session`); and two worked examples, with code: the onboarding
    bot's three questions as pages, and Google sign-in as pages, its
    sign-in in the browser, the page waiting on the provider's server
    and `Validate` reading the verified profile there, never trusting
    the page; with what each example cannot do. Linked from the README
    and `CLAUDE.md`; every API name in it exists in the code.
12. Rotating the seal key while the bot runs (§Rotating the secrets),
    approved by the requester (2026-12-04), this wording too, when they
    picked *"Approve the new wording"*: `Kit.RotateSealKey` seals every
    new challenge and cache under the new key, and accepts the old key
    for an hour, then drops it. `Config.PreviousSealKey` does the same
    for an hour after start. Tests show a challenge and a cache sealed
    under the old key let through after a rotation, once only, one let
    through before it not let through again; both refused once the hour
    has passed, and with no previous key; the old key's check stopped
    once the hour has passed, and never started again; and a new or
    previous key that is malformed, or the same as the current one,
    refused. The guide's *Your secrets* gives the steps.
13. Changing the password while the bot runs, without the old password
    (§Rotating the secrets), approved by the requester (2026-12-04), and
    this wording, reworded after it, too, when they picked *"Approve
    criterion 13's wording"* (2026-12-04). freechat:
    `botropolis account password` re-locks the profile's keys from
    `BOTROPOLIS_PASSWORD` to `BOTROPOLIS_NEW_PASSWORD`, read and written
    in one transaction, at the iterations they were locked with. If they
    already open with the new password, it succeeds and leaves them as
    they are. A wrong current password fails and writes nothing. A
    password the Keychain kept is replaced by the new one. It prints no
    password. Covered by tests in core and the CLI. botkit:
    `Kit.ChangePassword` stops `listen` and `inbox --follow` and waits,
    while its context lasts, for them and every other command to end;
    runs it with the password botkit runs with; then runs every later
    command, `listen` and `inbox --follow` with the new password,
    starting those two again at once with nothing reported. A `Handler`
    method may call it. A change whose time ran out after its write is
    taken as made; one the Keychain refuses returns its error. Tests
    show the bot working with the new password after the change, with no
    restart; nothing running beside the change; a handler sending during
    the change, both ending; the change relocking only once the long
    runs have ended, and giving up when its context ends, through
    `Kit.ChangePassword` too; two changes at once made one after the
    other; a change failing after its write taken as made; a Keychain
    refusal returned; a wrong current password and a failed change each
    keeping the old password; and an empty new password refused. The
    guide's *Your secrets* gives the steps.
14. Event handlers by type (§Event handlers by type), approved by the
    requester (2026-12-04, *"Build it"*), its rules on queues, counting,
    owned types and `Busy` too (2026-12-04, *"Approve all four"*).
    `Config.Events` and `Kit.Handle` register into one map; a type
    botkit owns refused by both; `Handle` replaces a handler and with
    nil removes it, its events then going to `Messages`. Tests show a
    registered capability's answer reaching its handler while that
    person's `Messages` call is still running and waiting for it; not
    counted among the person's messages a minute; one type's events for
    one person run in order, one at a time; a handler registered during
    `Run` taking the next event; a handler's error logged and told; an
    event in a group, naming no chat, or the bot's own in its own chat
    left; the person's removal dropping their queued events, also on a
    queue loaded again after being unloaded, and leaving those of a
    person whose account ID begins with theirs; `Run` waiting for a
    running handler; a quiet queue unloaded, keeping none of the
    person's data; the `Session` given the data botkit holds, the chat
    not read, or else read from the chat, a failed read tried again; an
    event queued before `Handle` replaces its handler running on the one
    it arrived with; and an event with no room for its queue handled,
    the person told `Busy`.
15. `Session.Cancel`, `Message.Skipped` and `History` up to 1000, picked
    by the requester (2026-12-04, *"Add all three to botkit"*); the 64
    calls kept, in memory, and `Notes` up to 1000, proposed by
    onboarding-bot-100; results before their call kept, up to 64 per
    person, as the requester chose (2026-12-04, *"Fix all of Kai's
    points"*). Tests show `Cancel` cancelling the person's own
    unanswered call once, leaving it no longer kept, refusing another
    person's, one never made, one already answered or cancelled, and
    every call of a person who removed the bot; a failed cancel left to
    be tried again; a second `Cancel` of a call while one is under way
    refused at once, without reaching the CLI; a call answered or
    forgotten during a cancel that fails not cancellable again; a result
    that came before its call was recorded leaving it answered; only the
    latest 64 calls, and 64 such results, per person kept, a removal
    dropping those results; a call and its `Cancel` made from the
    greeting's session and from a type handler's; the CLI's `cancel`
    given the request, and its failure told; an answer that skipped its
    question read as `Skipped`, one that picked not; and `History` and
    `Notes` asking for at most 1000.
16. `Session.Traces`: the call picked by the requester (2026-12-04,
    *"New botkit call"*), giving the bot's own hidden records other than
    botkit's notes and data record, at most 1000, as the question put
    it; its name, its type, and leaving out deleted traces and those
    with no text, proposed by onboarding-bot-100. Tests show `Traces`
    giving the latest of the bot's own hidden traces in the person's
    chat, oldest first, their text whole, each of type `MessageTrace`;
    never a note, botkit's record of the person's data, a deleted trace,
    nor one whose text has not arrived, reading on past them until it
    has as many as asked or the chat holds no more, and keeping the
    newest of more than it was asked for; `Notes` beside them, leaving
    out a deleted note; both leaving deleted ones out even from a
    service that, unlike freechat (which clears a deleted trace's
    text), gives their text; a count of none refused; at most 1000
    asked for and given; and a failed read told.

17. A pass signed by the provider's key (Botropolis task 291): with
    `PassKey` and `PassKeyIdentifier` set, a pass carries the bot's acceptance
    for the person and a signature freechat's check accepts (tests check
    it against a fixed vector made by freechat's `gate_pass::sign`); an
    acceptance that fails leaves the pass unsigned with the person still
    let in; with no key the pass is as before; `New` refuses a key alone,
    an ID alone or a key of the wrong size.

18. Reading the person's messages (§Reading the person's messages):
    tests show `ReadMessages`, `MessageChats` and `DownloadMessageFile`
    calling the session's person alone, the query's filters set and no
    others as the arguments, on standard input, never in the command
    line; their answers decoded, each message whole too; a download
    naming no message refused before any call; and a refusal kept as a
    `MessagesRefused` by its code, its words in no error.

19. Capabilities and tool definitions (§Capabilities and tool
    definitions; freechat's criterion 17): tests against the fake CLI
    show `Capabilities` reading the person's listing with each bundle,
    `ToolDefinitions` giving the bundles' Computer Use commands alone,
    and `OnCapabilitiesChanged`'s handler told in the person's Session,
    a change naming nobody passed over (`capabilities_test.go`); and
    `capabilities <person>` run and read by the CLI's stand-in
    (`internal/botropolis/command_line_test.go`).

20. Acting as the person (§Acting as the person in their chats): tests
    show `SendMessageAs`, `EditMessageAs`, `DeleteMessageAs` and
    `ReactAs` calling the session's person alone, the fields set and no
    others as the arguments, every kind (a progress, a customised message,
    a contact card) as the capability takes it, a file by its full path, a send's hash
    decoded; a call missing what it needs refused before any call; and a
    refusal kept as a `MessagesRefused` by its code.

21. The agent contract (§Agent harnesses): `agent` imports the standard
    library only, asserted by a test; it holds devteam's contract with
    `Usage` and `HasConversation` moved to the optional `UsageReader`
    and `ConversationChecker`; every exported item has a docstring.

22. Claude Code and OpenCode: `agent/claudecode` and `agent/opencode`
    pass the tests they had in devteam, moved with them, against their
    fakes; a test shows a starter given no `Launchers` running the
    harness's own program, and one given a resolver running the command
    and environment it answers.

23. Codex: tests against a fake `codex app-server` show a session
    starting a thread with the instructions, model and MCP servers,
    resuming the folder's newest thread on `Continue`; an `Ask` giving
    the turn's steps in order and its final text, a failed turn as
    failed; `Interrupt`, `Steer`, `Compact`, `SwitchModel`, `Status`,
    `Usage` and the MCP sign-in each sending its request; an approval
    sent to the bot refused, automatic review requested on start and
    resume only when opted in, a `LockedDown` session read-only with
    approvals disabled and no MCP server but
    the request's; and `Stop` ending the process. A live test, run by
    hand with Codex signed in, asks a real session one question, and
    another shows a `LockedDown` session on a Codex home whose
    `config.toml` has an MCP server of its own starting the tool
    server alone.

24. Switching: a test runs the same bot code on each harness's starter
    from `harness.New`, against their fakes, with the same answer; an
    unknown name is refused; no code outside `agent/harness` names a
    harness.

25. The example: `examples/agentbot` builds, and its test shows two
    people each answered from a session in a folder of their own.

26. devteam on botkit: BotDevTeam imports `agent`, `agent/claudecode`
    and `agent/opencode` from botkit, holds no `internal/agent`,
    `internal/claude` or `internal/opencode`, and its tests pass; its
    docs name botkit's packages for the contract.

27. Codex accounts: tests against the fake `codex app-server` show
    `OpenAccounts` running `app-server` in the environment given, a
    missing program as `agent.ErrLauncherMissing`; `Account` signed out
    and signed in; a device code's address and code, its sign-in ending
    in success and in failure with Codex's reason; a browser link and
    its cancel; a secret key sent, its completion naming no sign-in
    never logged, and a sign-in with no key or another
    method refused before Codex is asked; every page of `model/list`
    with each model's efforts; `Usage`; and a session's turns run at the
    effort its model supports, refitted when it switches model, the
    effort asked when the models cannot be read; a repeated
    completion stalling nothing and two waits on one sign-in getting
    its one outcome; a cancel ending the sign-in as Codex reports it;
    and a refused handshake stopping the server.

28. Turns on the bot's own Mac: tests against the fake account show
    `OpenDesktop` asking `desktop_open` on the bot's own account with
    its wait and lease in seconds, none with `WaitForTurn` and no
    lease, a call naming the session beside its arguments, `Close`
    closing it, and `busy` and `session_ended` kept by their codes; a
    wrong turn or call refused before any call. Tests against the
    stand-in CLI show the call's arguments, typed text among them, on
    standard input alone, a refusal's words in no error, and an open
    given up past its limit; an open answering no session refused, and
    parts of seconds cut from a wait and a lease raised to 1. Tests:
    `desktop_test.go`,
    `internal/botropolis/command_line_test.go`.

## Open

None.
