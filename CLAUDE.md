# CLAUDE.md — `botropolis-botkit`

Entry point for AI agents working on **botkit**. Structured facts about
this project — no narrative, just what you need to orient and find
authoritative information.

## Before Starting Any Task

Read [`AGENTS.md`](AGENTS.md) — the agent constitution. It defines the Iron Laws,
process, completion gate, and code-quality rules that govern all work here.

Before reading or changing a folder's files, read its `README.md` and those of
the folders above it: each package's own responsibility, boundaries, imports
and conventions live there, beside its code (Iron Law 13).

---

## Whose Decision Is It

These rules are **carried over from the owner's earlier projects**
(`CobbleStockDesktop`, Diagram Tale, freechat, then onboarding-bot),
where they were written after being broken: an agent recorded a design
choice as *"Decided"* after offering the owner options and getting an
answer to none of them.

1. **An unanswered question stays open.** If the reply does not address what you
   asked, it is unresolved — not settled by default, and not settled by your own
   preference. Re-ask it. Silence is never assent.

2. **Approval is scoped to what was stated.** *"Good plan"*, *"do it"*, and
   *"continue"* approve what you actually put in front of the owner, at the level
   of detail you put it. They do not reach sub-choices you never surfaced.

3. **Never write "Decided" on the owner's behalf.** In any document, *Decided*,
   *Agreed*, *Chosen*, or *we settled on* is a claim about something the owner
   said. Before writing one, be able to point at the message. If you cannot,
   write **Proposed** or **Open**, and name who proposed it.

4. **One open question at a time.** Ask it alone, and do not proceed past it.

5. **On catching yourself, correct the record first.** State what was assumed
   versus what the owner actually said, and fix the document where the false
   claim is written, not just the conversation.

### Decide, or ask?

**Technical decisions — the owner agrees before they are written as decided.**
Language, runtime, dependencies, how botkit reaches Botropolis, its public
API, storage, security boundaries, anything that changes what botkit *is*.
Three tests, and one is enough:

- Would it be recorded as a design decision in `docs/adr.md` or a design doc?
- Is it hard or expensive to reverse once code depends on it?
- **Did you frame it as options?** Then it is already theirs.

**Ordinary craft — just do it.** Naming, file layout, error wording, test
structure, local refactors, which helper to extract.

When a choice sits between the two, treat it as the more restrictive one.

### Documents name their decisions; they do not number them

Decisions carry names, never `D1`…`Dn` tokens. If something is worth citing,
state it in the sentence that cites it. Do not introduce a numbering scheme.

---

## What This Project Is

**botkit: the Go SDK for third-party Botropolis bots.** It holds the generic
workflow every bot provider needs (gating, provisioning, account isolation
and termination) so that a provider writes only its own logic, a
`botkit.Handler`. It wraps the `botropolis` CLI, kept in `internal/`, which a
provider's code cannot import. It has nothing provider-specific: no
sign-up, survey or question of its own.

Botropolis itself is built in the separate `freechat` repository; the
onboarding bot (`onboarding-bot`) is botkit's first user.

### Current state

The first version: the module, its API and the echo example, described
in [`docs/botkit-design.md`](docs/botkit-design.md).

---

## Canonical Documentation Sources

> **Rule:** Each fact lives in exactly one place. Follow the links; do not infer
> from secondary sources.

| Topic                                                                       | Canonical Source                                                                   |
|-----------------------------------------------------------------------------|------------------------------------------------------------------------------------|
| Working rules (constitution)                                                | [`AGENTS.md`](AGENTS.md)                                                           |
| Documentation taxonomy                                                      | [`docs/documentation-rules.md`](docs/documentation-rules.md)                       |
| Codebase maintenance                                                        | [`docs/codebase-maintenance-guide.md`](docs/codebase-maintenance-guide.md) (draft) |
| botkit: decisions, design, acceptance criteria                              | [`docs/botkit-design.md`](docs/botkit-design.md)                                   |
| Architecture: parts and how they talk                                       | [`docs/architecture.md`](docs/architecture.md)                                     |
| botkit's drawing: one frame per part, kept up to date with the architecture | <https://diagramtale.com/#d=3cf53eb2-a331-493d-93d5-3681ac5d7bd8>                  |
| Using botkit: a provider's quick start                                      | [`README.md`](README.md)                                                           |

Create each further canonical doc when there is real content for it, per
[`docs/documentation-rules.md`](docs/documentation-rules.md) — not as an empty
shell — and add it to this table in the same change.

---

## When to Update Docs

Which doc to update for which change: [`AGENTS.md`](AGENTS.md)
§Documentation System, *When to update docs*. A new, renamed or deleted
canonical doc also updates the table above.
