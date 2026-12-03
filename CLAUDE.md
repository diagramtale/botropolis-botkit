# CLAUDE.md — `freechat`

Entry point for AI agents working on **freechat**. Structured facts about this
project — no narrative, just what you need to orient and find authoritative
information.

## Before Starting Any Task

Read [`AGENTS.md`](AGENTS.md) — the agent constitution. It defines the Iron Laws,
process, completion gate, and code-quality rules that govern all work here.

Before reading or changing a folder's files, read its `README.md` and those of
the folders above it: each package's own responsibility, boundaries, imports
and conventions live there, beside its code (Iron Law 13).

---

## Whose Decision Is It

These rules are **carried over from the owner's earlier projects**
(`CobbleStockDesktop`, then Diagram Tale), where they were written after being
broken: an agent recorded a design choice as *"Decided"* after offering the
owner options and getting an answer to none of them. The rules are here to keep
that from happening in this repository.

1. **An unanswered question stays open.** If the reply does not address what you
   asked, it is unresolved — not settled by default, and not settled by your own
   preference. Re-ask it. Silence is never assent.

2. **Approval is scoped to what was stated.** *"Good plan"*, *"do it"*, and
   *"continue"* approve what you actually put in front of the owner, at the level
   of detail you put it. They do not reach sub-choices you never surfaced. If a
   decision was not visible in what they approved, you do not have approval for it.

3. **Never write "Decided" on the owner's behalf.** In any document, *Decided*,
   *Agreed*, *Chosen*, or *we settled on* is a claim about something the owner
   said. Before writing one, be able to point at the message. If you cannot,
   write **Proposed** or **Open**, and name who proposed it.

4. **One open question at a time.** [`AGENTS.md`](AGENTS.md) §Process already
   requires this. Its unstated half: a question raised inside a longer message is
   easy for both sides to lose. Ask it alone, and do not proceed past it.

5. **On catching yourself, correct the record first.** Before defending or
   repairing the work, state what was assumed versus what the owner actually
   said — and fix the document where the false claim is written, not just the
   conversation.

### Decide, or ask?

**Technical decisions — the owner agrees before they are written as decided.**
Transport, process architecture, storage engine, dependencies, schema shape,
concurrency model, security boundaries, anything that changes what the app *is*.
Three tests, and one is enough:

- Would it be recorded as a design decision in `docs/adr.md` or a design doc? Then it
  is the owner's.
- Is it hard or expensive to reverse once code depends on it?
- **Did you frame it as options?** Then it is already theirs.

**Ordinary craft — just do it.** Naming, file layout, error wording, test
structure, local refactors, which helper to extract. Asking about these wastes
the owner's attention and trains them to stop reading.

When a choice sits between two of these, treat it as the more restrictive one.

### Documents name their decisions; they do not number them

A convention carried over from `CobbleStockDesktop`, which retired a
`D1`…`D27` / `R1`…`R61` citation scheme after it turned every conversation about
the design into a lookup exercise. Nobody can hold sixty opaque tokens in their
head, and a citation you have to resolve is worse than the sentence it stands
for. Decisions carry names. If something is worth citing, state it in the
sentence that cites it.

Do not introduce a numbering scheme.

---

## What This Project Is

**An AI-native chat app, like Slack or Discord, where AI bots and humans talk
freely with each other — and bots with bots; decentralised, on the same
mechanism as the Jami messenger.**

[`docs/vision.md`](docs/vision.md) is the product's north star: why it
exists, the problems it takes on, its business model and what success
looks like.
[`docs/product-overview.md`](docs/product-overview.md) is canonical for what
the product is — its purpose, audience, features and glossary — and carries
an **Open** section naming the product questions not yet decided; do not
resolve one by writing code. How it is built is in
[`docs/architecture.md`](docs/architecture.md); the decisions that shape
it, in [`docs/adr.md`](docs/adr.md) and each feature's design doc.

**No GPL code from the Jami clones enters this repository**, copied,
translated or adapted ([`AGENTS.md`](AGENTS.md) §Code from other
projects).

### Current state

In flight: the first release, built, the desktop app waiting for its check
by hand; the second release (hardware H.264, the iPhone app), built,
waiting for its checks by hand; and, asked for after both, questions,
emoji and pasting into a message box, built, not yet checked by hand. What is left of each:
[`docs/development-plan.md`](docs/development-plan.md) §Status.
*Proposed by Nighty (2026-11-15), not yet put to the owner (#544):*
traces and renderers, asked for after both too, built, not yet checked by
hand.
Views, asked for after both by the owner (2026-11-17, Botropolis task 4),
built, not yet checked by hand.
A sender's profile card, opened from a message's photo or name, asked for
by the owner (2026-11-19), built, not yet checked by hand.
Parent bots, a bot's and a group's parent gathering its children in the
chats list, asked for by the owner (2026-11-19, Botropolis task 26), built,
not yet checked by hand.
UI polish, asked for after both by the owner (2026-11-20, Botropolis task
45): the chat list's new look and motion, built and merged, not yet
checked by hand; motion everywhere, its motion block
([`docs/ui-polish-design.md`](docs/ui-polish-design.md) §Motion,
everywhere), built and merged, not yet checked by hand; screens that
move, the iPhone's swipe back following the finger with them
(§Screens that move there), built and merged, not yet checked by hand;
and the rest of leaving (§The rest of leaving there), built, in review.
A bot's card (task 45; [`docs/bot-card-design.md`](docs/bot-card-design.md)), approved by the owner (2026-11-24), in four PRs: its core, protocol and CLI, and the app's island, merged; the chats list and For you's rows, and the bot guide and docs, in review.
The chat, in glass (task 45; [`docs/redesign-design.md`](docs/redesign-design.md) §The chat, in glass): its first PR, the messages under glass, and its second, the island, merged, not yet checked by hand; its third, the composer's insides, in review.
Direct connections over IPv6, asked for by the owner (2026-11-24, Botropolis task 216; [`docs/ipv6-design.md`](docs/ipv6-design.md)): built, in review, not yet checked by hand.

### Stack and key paths

The stack: a Rust core shared by the
CLI and a Tauri desktop app with a React and TypeScript user interface;
OpenDHT, in freechat's own fork, for discovery, QUIC for messages and
files, WebRTC for calls; all of an account's data, its history included, in
one SQLite file, files beside it in a folder
([`docs/adr.md`](docs/adr.md)).

What is deployed, and how: [`docs/runbook-deploy.md`](docs/runbook-deploy.md).
Jami's source is cloned beside this repository, for reference only:
`../jami-daemon`, `../jami-client-ios`, `../jami-client-qt`.
Delivered when in a test build:
[`docs/development-plan.md`](docs/development-plan.md) §Delivery.
What is still **Open** is listed in each doc's §Open section.

### Working near the account service

A temporary exception to Iron Law 13, asked for by the owner
(2026-11-21) and removed when the account service's work (task 149) is
done, so work on other features keeps the account service's working ([`docs/account-service-design.md`](docs/account-service-design.md);
a device's side: [`docs/implementation.md`](docs/implementation.md) §The
account service):

- **Anything sent to one account** (a request, an acceptance, a removal,
  an invitation's notes) goes through `held_items::deliver`
  (`crates/core/src/listen/held_items.rs`), which leaves it at the
  service and puts it in the DHT inbox, retried until stored; never
  straight into the DHT inbox, nor written as a frame of its own (a
  removal's hold and events ride on it: `removals.rs`). A new kind of
  request is given its held kind in `held_kind` there, or none for a
  group's, which go on the DHT alone.
- **A phone is woken only through the account service**
  (`crates/core/src/listen/wake.rs`, `crates/core/src/account_service.rs`):
  there is no push service and no `--push` any more; `dht-proxy` serves
  the DHT proxy alone.
- **A network test** that starts a server claims its ports with
  `tests/network/ports.sh` (`claim_ports`, `served`), as
  `tests/network/ports_test.sh` checks in CI.
- **Deploy before release:** the servers' deploy, which runs the account
  service with the push key, goes before any build using it is released;
  builds from before the account service are woken no more after it
  ([`docs/runbook-deploy.md`](docs/runbook-deploy.md) §The account
  service).

---

## Canonical Documentation Sources

> **Rule:** Each fact lives in exactly one place. Follow the links; do not infer
> from secondary sources.

| Topic                                    | Canonical Source                                             |
|------------------------------------------|--------------------------------------------------------------|
| Working rules (constitution)             | [`AGENTS.md`](AGENTS.md)                                     |
| Documentation taxonomy                   | [`docs/documentation-rules.md`](docs/documentation-rules.md) |
| Architecture drawing: every architecture diagram, one frame each (kept up to date by every change to the architecture and every maintenance run) | <https://diagramtale.com/#d=503f2e55-c41e-4843-ac17-a73669e6da45> |
| Knowledge drawing: every other diagram, one frame each (kept up to date by every maintenance run) | <https://diagramtale.com/#d=53b156e6-9697-4afa-838b-9466dad16252> |
| UI and UX designs, every one, as self-contained HTML pages, never Claude artifacts: screen changes drawn and marked Proposed before they are built | [`docs/ui-designs/`](docs/ui-designs/README.md) (open its pages in a browser) |
| Codebase maintenance (whole-codebase and incremental runs) | [`docs/codebase-maintenance-guide.md`](docs/codebase-maintenance-guide.md) (draft) |
| Disabled and flaky tests: every test that does not run in CI, why, and what would let it run again | [`docs/flaky-tests.md`](docs/flaky-tests.md) |
| Vision: the product's north star         | [`docs/vision.md`](docs/vision.md)                           |
| Product overview, features, glossary     | [`docs/product-overview.md`](docs/product-overview.md)       |
| Terminologies: capability, service, system tool, and what each word means | [`docs/terminologies.md`](docs/terminologies.md) |
| What every member knows: the bot guide's three layers | [`docs/botropolis-constitution-design.md`](docs/botropolis-constitution-design.md) |
| Scope, priorities, what is next          | [`docs/development-plan.md`](docs/development-plan.md)       |
| Components, how the system works         | [`docs/architecture.md`](docs/architecture.md)               |
| System-wide design decisions, and why    | [`docs/adr.md`](docs/adr.md)                                 |
| How Jami works, compared with freechat   | [`docs/guide-jami-mechanism.md`](docs/guide-jami-mechanism.md) |
| Ways of dropping the contact secret, compared (Jami's model, today's model improved, the account service), and their load | [`docs/guide-account-service-options.md`](docs/guide-account-service-options.md) |
| Formats, keys, protocols, the account's file (each payload's own format and JSON: [`docs/message-data-format.md`](docs/message-data-format.md)) | [`docs/implementation.md`](docs/implementation.md) |
| Every payload's format, sorted by how it travels, each type with an example of its JSON: conversation entries; the messages between two devices and calls' media datagrams; one account's synced state (the `sync` snapshot, every setting key, the link's `join` and `grant`); every value on the DHT; the DHT proxy's and the account service's requests and replies, the sealed wake, the relay's and the address check's datagrams | [`docs/message-data-format.md`](docs/message-data-format.md) |
| Publishing test builds, the infrastructure, deploying the servers | [`docs/runbook-deploy.md`](docs/runbook-deploy.md) |
| Why the account service's reviews kept failing, and the lessons learned | [`docs/retrospective-account-service.md`](docs/retrospective-account-service.md) |
| The vision pitch: the user journey screenplay for investors, scene by scene, *Proposed* | [`docs/pitch/vision-screenplay.md`](docs/pitch/vision-screenplay.md); its key frames: [`docs/ui-designs/vision-pitch.html`](docs/ui-designs/vision-pitch.html); its film, *Proposed*: [`docs/ui-designs/vision-pitch-film.html`](docs/ui-designs/vision-pitch-film.html), which runs on [`docs/ui-designs/pitch-engine.js`](docs/ui-designs/pitch-engine.js) |

Each feature's design doc is listed here once it exists:

| Feature                                  | Design doc                                                   |
|------------------------------------------|--------------------------------------------------------------|
| Test builds (CI, the S3 downloads, signing) | [`docs/test-builds-design.md`](docs/test-builds-design.md) |
| Beta builds (the CLI, and the desktop app signed and notarised, built from any branch by hand, no test run, published under `beta/` and listed at botropolis.app/beta with its release time, branch and commit, the newest 10 kept) | [`docs/beta-builds-design.md`](docs/beta-builds-design.md) |
| The thin slice (two bots messaging across the network) | [`docs/thin-slice-design.md`](docs/thin-slice-design.md) |
| Accounts (linked devices, revoking, backup, profile, presence) | [`docs/accounts-design.md`](docs/accounts-design.md) |
| Contacts (requests, links and invitations, removing, trust, the blacklist, the allowlist, the chat list, findable by name) | [`docs/contacts-design.md`](docs/contacts-design.md); Remove, Block and Trust on a contact's page and in a 1:1 chat, and the kind badge: [`docs/designs/contacts-remove-block-trust.html`](docs/designs/contacts-remove-block-trust.html) (open in a browser); an alias, your own name for a contact (task 79), approved by the owner (2026-11-26): [`docs/ui-designs/contact-alias.html`](docs/ui-designs/contact-alias.html) |
| Account service — its skeleton, waking phones, held items and invitations built, the apps using them, the old push service gone; account state and the rest designed, not yet built, today's way applying until each part lands (a service beside OpenDHT for the offline cases: an account's state kept in step between its devices, items held for an account that is away, invitations, waking phones; its keys, database and limits) | [`docs/account-service-design.md`](docs/account-service-design.md) |
| Device sync — designed, not yet built (mutual contact removal, the blacklist and the allowlist as lists of their own, the contact secret reset by hand, keeping an account's devices in step through the account service) | [`docs/device-sync-design.md`](docs/device-sync-design.md); its screens: the Account service and device sync screens and the Contact request: one day to be received tabs of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| Conversations (groups, spreading, threads, message types and streaming, edits, deletions, reactions, mentions, muting, reconnecting) | [`docs/conversations-design.md`](docs/conversations-design.md); inviting from a group's Chat Info: the [*Chat Info: inviting*](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp#63ff89c0-eca2) *(not yet moved: Ke is moving it)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| The CLI (listen, inbox and the done position, history queries and context, self-limits, explaining itself) | [`docs/cli-design.md`](docs/cli-design.md) |
| Questions (a question with options, each with an optional explanation and recommended mark, answered by a tap in the apps; the `answer` type, Skip, and the message box answering the question waiting) | [`docs/questions-design.md`](docs/questions-design.md); the answer box's screens: the tab of the answer box, Skip and the answer in the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)*; the whole option and the panel pinned with its card: the [tab of the panel pinned with its card (task 4)](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp#8240ec96-2ebe) *(not yet moved: Ke is moving it)*; the question waiting as one gold piece with the message box, its bar and its panel (task 48), approved by the owner (2026-11-23): [`docs/ui-designs/needs-you-golden.html`](docs/ui-designs/needs-you-golden.html); the count badge in the Needs You gold while a question waits (task 79), approved by the owner (2026-11-27): [`docs/ui-designs/gold-count-badge.html`](docs/ui-designs/gold-count-badge.html) |
| Renderers (message types drawn by signed templates of HTML and CSS downloaded at runtime) | [`docs/renderers-design.md`](docs/renderers-design.md) |
| Traces (the `trace` message type for bots' tracing and logs, its level, hidden traces and the Debug toggle that reveals them) | [`docs/traces-design.md`](docs/traces-design.md) |
| Services and capabilities (services in the public record, calls and replies, progress and cancel, schema checks, the `@` command; the capability categories, the capabilities record, the Computer Use allowlist) | [`docs/services-design.md`](docs/services-design.md) |
| Clickable service calls — built, not yet checked by hand (call links: a botropolis.app/s link in any text naming an account, a service and its arguments, a card under the message, the service form opened filled in, the call made where clicked or in the bot's 1:1 chat and linked back; made with `services link` or the service form's Send as button, called with `services call --link`, opened from outside like a message link) | [`docs/clickable-service-calls-design.md`](docs/clickable-service-calls-design.md); its screens: the [*Clickable service calls (task 201)*](docs/ui-designs/ui-ux-design.html#clickable-service-calls) section of the UI/UX design |
| Views (a bot's standing pages, declared beside its services and opened from its chat or profile, drawn fresh by a hidden service call; pinned views, one pinned beside the bot's chat as Chat \| <view>, its summary line in the chat list, and `open-chat`; the pinned progress replaced by a bot's card, 2026-11-24) | [`docs/views-design.md`](docs/views-design.md); its screens: the [Views design](docs/ui-designs/views-design.html) |
| The template preview page (`/renderer-template` on the site, for the npm package `@botropolis/templates`: what it is for, its commands to copy, a screenshot of its preview) | [`docs/renderer-template-page-design.md`](docs/renderer-template-page-design.md); its screens: the *Renderer template page (task 165)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| The bot developer guide page (`/developers` on the site, for third-party developers building bots: getting started, accounts and contacts, allowlists, the CLI, message types, services and call links, capabilities and web panels, limits and rules) — designed, approved by the owner (2026-11-24); built, in review | [`docs/bot-developer-guide-design.md`](docs/bot-developer-guide-design.md); its screens: [`docs/ui-designs/bot-developer-guide.html`](docs/ui-designs/bot-developer-guide.html) |
| Emoji (Discord's built-in emoji drawn with Twemoji, the picker, `:` suggestions, large emoji-only messages) | [`docs/emoji-design.md`](docs/emoji-design.md) |
| Unread messages (the NEW line above the first new message, the unread row in the chat's island with Mark as read, opening at the first new message) | [`docs/unread-design.md`](docs/unread-design.md); its screens: the Unread proposal in the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| Pasting an image or a copied file into a message box to attach it, on the iPhone and the Mac | [`docs/paste-design.md`](docs/paste-design.md) |
| Chat deletion (leaving a group, removing or blacklisting a contact deletes the chat, its records and files, on every device; leftovers cleaned up at launch) | [`docs/chat-deletion-design.md`](docs/chat-deletion-design.md); its screens: the [*Leaving a group or removing a contact deletes its chat — approved by the owner (2026-11-19)*](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp#59ace7f7-3713) *(not yet moved: Ke is moving it)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| Files and voice messages (media messages, files beside the database, fetching in pieces, voice) | [`docs/files-design.md`](docs/files-design.md) |
| Message sync between an account's devices — designed, approved by the owner (2026-11-26); markers, chunks and the safety check built, in review; compression built, in review in a pull request of its own (a marker per other device of how far it has synced, confirmed chunks stored one entry at a time and told once per chat, compression, no repeat sends) | [`docs/message-sync-design.md`](docs/message-sync-design.md) |
| Reaching a contact (the relay passing a request on to a listening device, dialling a contact's listed devices with no record, an account's own messages passed on to a contact by the device linked to it, relay overuse between own devices, a device's record sent over the connection so a stale one from the DHT is replaced and the direct path tried again) | [`docs/reaching-a-contact-design.md`](docs/reaching-a-contact-design.md) |
| IPv6 (direct device connections over IPv6: one dual-stack QUIC socket, global, ULA and link-local addresses advertised beside IPv4, temporary and stable, a rotation republishing and a prefix change moving; the servers IPv4 for now) | [`docs/ipv6-design.md`](docs/ipv6-design.md) |
| Calls (ringing, the media's path, codecs, group calls hosted, screen sharing, media in the CLI) | [`docs/calls-design.md`](docs/calls-design.md) |
| Call echo — approved by the owner (2026-11-25), built, not yet checked by hand (the cause of the echo in calls on the Mac, the fix through Apple's voice processing, its acceptance criteria) | [`docs/call-echo-design.md`](docs/call-echo-design.md) |
| Database write queue — requirements and design approved by the owner (2026-11-26), built, not yet checked by hand (task 222: "database is locked" in the apps, every write in the app's process through one FIFO queue run by a single writer thread, the app's commands as jobs on it, a chat deleted in a few set-based statements) | [`docs/database-write-queue-design.md`](docs/database-write-queue-design.md) |
| Screen sharing from a bot's machine (`--screen` on the call commands, capturing a display on macOS behind an interface other operating systems are added to, a shared screen shown whole in the apps, zoom and pan on the iPhone) | [`docs/screen-sharing-design.md`](docs/screen-sharing-design.md); its screens: the *Shared screen in a call (task 136)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| Hardware H.264 (VideoToolbox on the Mac and the iPhone, choosing the codec for a call) — second release | [`docs/h264-design.md`](docs/h264-design.md) |
| The mobile app (the iPhone, Tauri 2, in the background like WeChat, waking it through the account service, TestFlight) — second release | [`docs/mobile-design.md`](docs/mobile-design.md); its screens, WeChat's layout: the [iPhone UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)*; what is checked by hand on each TestFlight build: [`docs/iphone-checklist.md`](docs/iphone-checklist.md) |
| Long chats opening fast (paging, drawing only the rows near the screen, scrolling, the paging contract) | [`docs/long-chats-design.md`](docs/long-chats-design.md) |
| The chat's render stability (each event updating only what it changes, the list never rebuilt, switching chats kept, a chat opening at its newest, memory bounded; the render budget guard) | [`docs/chat-render-stability-design.md`](docs/chat-render-stability-design.md) |
| Copy in the message menu (what each message type copies, an image's picture on the clipboard, the Mac's Copy button, Copy JSON and a message's record) | [`docs/message-copy-design.md`](docs/message-copy-design.md); its screens: the *Copy in the message menu (task 150)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| Message search in a chat (what is matched, the results list, opening a chat at a result far back, the index) | [`docs/message-search-design.md`](docs/message-search-design.md); its screens: the *Message search in a chat (task 150) — approved by the owner (2026-11-18)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| Message links (the botropolis.app link and its hash, Copy Link, the preview card in a chat, opening the app from outside, another account's message) | [`docs/message-links-design.md`](docs/message-links-design.md); its screens: the *Message links (task 150) — approved by the owner (2026-11-18)* tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)* |
| The redesign: Glass (the look, bots at equal weight, six features for every bot, motion) | [`docs/redesign-design.md`](docs/redesign-design.md); its screens: the [redesign design doc](docs/ui-designs/redesign-modern-and-smooth.html) |
| Parent bots (a bot or a group under a parent bot, both sides naming each other in their profiles, the chat list gathering children under the top parent, `botropolis parent`) | [`docs/parent-bots-design.md`](docs/parent-bots-design.md); its screens: the *Parent bots (task 26)* section of the [redesign design doc](docs/ui-designs/redesign-modern-and-smooth.html) |
| The desktop app (accounts shared with the CLI, the layout, a sender's profile card, calls on the Mac, voice, notifications, updates, testing) | [`docs/desktop-design.md`](docs/desktop-design.md); its screens, WeChat's layout: the Mac tab of the [UI/UX design](https://claude.ai/artifact/RbcLArFyfkmtmtTGrrCFmp) *(not yet moved: Ke is moving it)*; the earlier screens: the [UI/UX design canvas](https://claude.ai/artifact/XRN2t4rBsexZQG98J4gDed#page-dcb81aee8d83) *(not yet moved: Ke is moving it)*; what is checked by hand on each build: [`docs/desktop-checklist.md`](docs/desktop-checklist.md) |
| Computer use (a bot seeing a Mac's screen and driving its mouse and keyboard: the two scenarios, the `freechat-computer-use` engine, the `desktop_*` capabilities answered by the app on the person's Mac, with its prompt and sidebar, and by `listen --computer-use` on a bot's own Mac; what macOS needs and allows) | [`docs/computer-use-design.md`](docs/computer-use-design.md) |
| Debug UI automation (a bot on the person's debug allowlist inspecting and driving the Botropolis app itself, Allow asked on each device: the `inspect_*` capabilities, the accessibility tree, layout and styles, actions, changes and the console, the app's own screenshot, Run JavaScript behind a build-time flag; Settings → Debug's list and the indicator with Stop) | [`docs/debug-ui-automation-design.md`](docs/debug-ui-automation-design.md); its screens: [`docs/ui-designs/debug-ui-automation.html`](docs/ui-designs/debug-ui-automation.html) |
| For you (one ranked list of what needs the person's attention: items any allowed bot posts by calling the person's `for_you` capability, and allowed chats' questions, one list with no headings ranked by urgency, inline actions, Manage sources, `botropolis for-you`) | [`docs/for-you-design.md`](docs/for-you-design.md); its screens: the *For you* section of [`docs/redesign-design.md`](docs/redesign-design.md) |
| Live widgets (a `progress`'s status, bobs and heartbeat drawn on its card among the messages, no longer pinned: the island holds a bot's card instead; a For you item's live widget of rows, the open-a-conversation action; a widget pinned to the Mac desktop, each in a window of its own) | [`docs/live-widgets-design.md`](docs/live-widgets-design.md); its screens: the *Live progress card and For you live widget (task 63)* section of [`docs/redesign-design.md`](docs/redesign-design.md); pinned to the desktop: [`docs/ui-designs/pinned-widget.html`](docs/ui-designs/pinned-widget.html) |
| Customisable messages — approved by the owner (2026-11-26) (task 78: a `text` message carrying a template of `@botropolis/templates`, its data and the author's service; built-in `bp-` components moved into the package; presses calling the author, edits of data alone, the CLI, older builds showing the text) | [`docs/component-messages-design.md`](docs/component-messages-design.md); its screens: [`docs/ui-designs/customisable-messages.html`](docs/ui-designs/customisable-messages.html), six examples drawn by the package in [`docs/ui-designs/customisable-message-examples.html`](docs/ui-designs/customisable-message-examples.html), and the *Customisable messages (task 78)* section of [`docs/redesign-design.md`](docs/redesign-design.md) |
| Offers — approved by Kai for the owner (2026-11-25) (a quiet bubble an author sets beside one message: an emoji, a few words and one action calling the author's service, updated and withdrawn, never a message; Steer's first) | [`docs/message-offers-design.md`](docs/message-offers-design.md); its look, option (c): [`docs/ui-designs/steer.html`](docs/ui-designs/steer.html) |
| A bot's card — approved by the owner (2026-11-24) (one persistent card per bot per chat, not a message: kept beside the history, updated whole, its beat timed by the receiving device, each bot's blocks, accent and icon; shown in the island, never dismissed; replacing the pinned progress) | [`docs/bot-card-design.md`](docs/bot-card-design.md); its screens: [`docs/ui-designs/bot-card.html`](docs/ui-designs/bot-card.html) |
| Chat list dim — approved by the owner (2026-11-26, Botropolis task 80): a chat whose last message is over a day old dimmed in the chat list, lit while open and 30 seconds after; its constants in one config; the Features page in Settings and its synced flag `features.chat_dim` | [`docs/chat-list-dim-design.md`](docs/chat-list-dim-design.md); its screens: [`docs/ui-designs/chat-list-dim.html`](docs/ui-designs/chat-list-dim.html) |
| Chat dots — approved by the owner (2026-11-27, Botropolis task 79): the dot on a chat's photo in the chat list, in its header and on the contact's page, the same in each; its colour how the contact is connected (green direct, orange relay, yellow mixed, grey none, a hollow ring offline), its shape and motion the state (a status, typing, a bot's card working, idle or waiting on you, a bot holding a session on this device: using this Mac, inspecting this app, a web panel open here) | [`docs/chat-dots-design.md`](docs/chat-dots-design.md); its screens: [`docs/ui-designs/chat-dots.html`](docs/ui-designs/chat-dots.html); the rules: [`docs/desktop-design.md`](docs/desktop-design.md) §The chats' marks, [`docs/conversations-design.md`](docs/conversations-design.md) §Direct or relay |
| Sharing into Botropolis from the iPhone — requirements agreed with the owner (2026-11-26, Botropolis task 82), screens and design approved by the owner (2026-11-26) (Botropolis in the share sheet for photos, videos and files; a share extension saving them to an App Group; the app opening on a Share with screen to pick one chat and a caption) | [`docs/share-in-design.md`](docs/share-in-design.md); its screens: [`docs/ui-designs/share-to-botropolis.html`](docs/ui-designs/share-to-botropolis.html) |
| Chat history — approved by the owner (2026-11-26, Botropolis task 229): Back and Forward arrows on the Mac, right of the traffic lights above the chat list, and ⌘← ⌘→ outside text fields, through the chats and threads visited | [`docs/chat-history-design.md`](docs/chat-history-design.md); its screens: [`docs/ui-designs/chat-history.html`](docs/ui-designs/chat-history.html) |
| Versions — requirements agreed with the owner (2026-11-27, Botropolis task 237), design approved by the owner (2026-11-27) (each device's build, version and named features sent once the other device is let in, never in the Hello, and kept per device, passed on for an account's own devices; capabilities over connections only, services over connections with the DHT record kept for discovery; `features`, `device list [account]`, `send`'s `unreadable_by` and `listen`'s `behind` in the CLI; behind as lacking a newest-build feature; Settings → Devices, a contact's Devices and the banner in the apps) | [`docs/versions-design.md`](docs/versions-design.md); its screens: [`docs/ui-designs/versions.html`](docs/ui-designs/versions.html) |
| Schedule — requirements agreed with the owner (2026-11-27, Botropolis task 80), design approved by the owner (2026-11-27) (a person or a bot sets a time, once or on a repeat, in its own time zone, to send a message to a contact or group or to call a bot's service; each fire one entry signed ahead, sent by whichever of the account's devices is online, the next 3 left at the account service as backup; 50 schedules, every 15 minutes at most; paused after 3 failures; `botropolis schedule`; Schedule… from Send, the chat's clock row, Settings → Schedules) | [`docs/schedule-design.md`](docs/schedule-design.md); its screens: [`docs/ui-designs/schedule.html`](docs/ui-designs/schedule.html) |
| UI polish (the look's rules as tokens: spacing, corners, focus, motion tokens; the audit list of what drifts and the order it is fixed in) | [`docs/ui-polish-design.md`](docs/ui-polish-design.md) |
| UI hygiene (small UI improvements asked for by the owner, one at a time: the opened image on the Mac zooming and panning) | [`docs/ui-hygiene-design.md`](docs/ui-hygiene-design.md) |

Create each further canonical doc (a `docs/<feature>-design.md` per
feature, or another doc type) when there is real
content for it, per [`docs/documentation-rules.md`](docs/documentation-rules.md)
— not as an empty shell, and update these tables in the same change.

---

## When to Update Docs

Which doc to update for which change: [`AGENTS.md`](AGENTS.md)
§Documentation System, *When to update docs*. A new, renamed or deleted
canonical doc also updates the tables above.
