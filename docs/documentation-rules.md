# Documentation Knowledge Organization Rules

This document defines general rules for how documentation is organized — by type (granularity). For project-specific file ownership, paths, and update triggers, see `../AGENTS.md` §Documentation System.

---

## Doc Types

| Type             | Suffix                                          | Question it answers                                                          | Litmus test                                                          | When to create                                            |
|------------------|-------------------------------------------------|------------------------------------------------------------------------------|----------------------------------------------------------------------|-----------------------------------------------------------|
| Vision           | `vision.md`                                     | Where is the product going, and why does it exist?                           | Can anyone tell what the product is for and how success is measured? | Always                                                    |
| Product Overview | `product-overview.md`                           | What is the product and what value does it provide?                          | Can a stakeholder understand the product's value without code?       | Always                                                    |
| Development Plan | `development-plan.md`                           | What are we building next, and in what priority?                             | Can a contributor tell what to build next?                           | When prioritized requirements exist                       |
| Feature Design   | `<feature>-design.md`                           | What does this feature do, why, how, and how do we know it's done?           | Can a contributor build or verify the feature from this alone?       | For every feature                                         |
| Architecture     | `architecture.md`, `<part>-architecture.md`     | What is it? Components, responsibilities, interactions, flows                | Can a new engineer draw it on a whiteboard?                          | When 2+ layers/modules exist                              |
| Decision Records | `adr.md`                                        | Why is the system built this way, and who decided?                           | Can someone tell why a system-wide choice was made, and by whom?     | When a decision shapes the whole system                   |
| Implementation   | `implementation.md`, `<part>-implementation.md` | How does it work internally? Data models, algorithms, config                 | Can a developer modify the system using only this doc?               | When models/algorithms exceed code comments               |
| API              | `-api.md` or `-reference.md`                    | How do I integrate with it? Endpoints, contracts, schemas                    | Can another team build an integration from this alone?               | When consumed by other services / external clients        |
| README           | `README.md` (the repository's, at its root)     | How do I orient and get started?                                             | Can someone install, run, and verify in under 5 minutes?             | Always                                                    |
| Package Guidance | `<package>/README.md`                           | What does this package hold, what may it import, how is its code written?    | Can someone change the package rightly having read only this?        | When a package has rules of its own                       |
| Retrospective    | `retrospective-<topic>.md`                      | Why did a piece of work go wrong, and what was learned?                      | Can someone avoid the same mistakes having read only this?           | When the owner asks for one                               |

> Create a doc only when there is meaningful content for its type — do not create empty shells.

> **Not exhaustive.** Domain-contract docs that don't fit this generic taxonomy
> are owned per-project — see `../AGENTS.md` §Documentation System for what
> each project actually keeps.

---

### Vision

The product's north star, one `vision.md`; every other doc serves it.

**Contains:**
- The vision: the future the product works toward
- The problems it takes on, and what the product is in answer
- Its target audiences
- Why now, the business model, and what success looks like

**Does NOT contain:** features in detail, the glossary (Product Overview); priorities (Development Plan); anything about how the product is built.

### Product Overview

**Contains:**
- Purpose (1 paragraph), pointing at the Vision for the north star
- Feature catalog with descriptions
- Major user journeys with value propositions — how the user finds value in each flow
- Target platform and audience
- Glossary of product and domain terms
- Documentation index linking to all other docs

**Does NOT contain:** priorities and roadmap (those live in the Development Plan); detailed requirements and acceptance criteria (those live in each feature's design doc); technical architecture, database schemas, implementation details, API schemas, code snippets.

### Development Plan

**Contains:**
- Prioritized requirements and scope (what's in, what's out, in what order)
- Roadmap, gaps, and future directions
- Open questions and unresolved decisions (pointing to the decision records or the feature's design doc once resolved)

**Does NOT contain:** product vision (Vision) and value narrative (Product Overview); acceptance criteria (each feature's design doc); design rationale and technology choices (Decision Records, or the feature's design doc); schemas and contracts (Implementation).

### Feature Design

Each feature's canonical spec, one doc per feature, however short.

**Contains:**
- What the feature does, for whom
- Its decisions, and who made them
- How it works, where that exceeds code comments
- Its acceptance criteria
- Its Open questions

**Does NOT contain:** build steps, deploy status, branch or PR references, plan approvals, or resolved Open items — build-time content is removed once the feature is delivered (see [`codebase-maintenance-guide.md`](codebase-maintenance-guide.md)).

### Architecture

**Contains:**
- System/app/service purpose and responsibilities (1 paragraph)
- Component/module map (layers, what each owns) — as C4 Container & Component diagrams (see Diagrams as First-Class Citizens)
- Folder structure overview
- Data flow diagrams (sequence diagrams, state transitions)
- Interactions with external services (protocol, direction) — as a C4 Context diagram
- State management approach
- Design principles
- Non-goals and scope boundaries

**Does NOT contain:** database schemas, field-level models, algorithm pseudocode, code snippets beyond a signature, product requirements, the decision process (options offered, who chose, when: the Decision Records), comparisons with other systems (a guide), anything not built yet or questions about it (the Development Plan, or the feature's design doc). An architecture doc describes the system as it is; the owner (2026-11-08): *"architecture is for what we have now not future"*.

### Decision Records

One `adr.md` for the whole repository, a named section per decision, never numbered.

**Contains:**
- Each decision that shapes the whole system: one that would still hold were any single feature removed
- Its context, the options offered, what was chosen, who chose it and when, in their own words
- Proposed decisions not yet answered, marked **Proposed** with who proposed them

**Does NOT contain:** a decision that shapes one feature only (it lives in that feature's design doc); how the system works now (Architecture).

A record keeps the words it was made in; a later decision that changes it is a new section saying what it refines or replaces.

### Implementation

**Contains:**
- Data models / database schemas (tables, fields, types, indexes) — with an entity-relationship diagram (see Diagrams as First-Class Citizens)
- Algorithms and internal mechanisms — with sequence/state diagrams where flow or lifecycle matters
- Internal code structure (key files, module responsibilities)
- Configuration details (env vars, feature flags, tuning parameters)
- Error handling patterns
- Migration patterns and versioning
- Security implementation details

**Does NOT contain:** why the system exists, high-level component diagrams, product requirements, dev setup instructions.

### API

**Contains:**
- Service/endpoint catalog (method, path/RPC, description)
- Request/response schemas with field-level docs
- Auth requirements
- Error codes and response format
- Rate limits and quotas
- Example request/response pairs

**Does NOT contain:** how endpoints are implemented internally, database schemas, architecture rationale.

**Note:** Create API docs only when an API surface needs documentation for other developers or services.

### README

The repository's `README.md`, at its root. A package's `README.md` is Package Guidance, below.

**Contains:**
- Purpose (1 paragraph — what this is and why it exists)
- Quick start (install, run, verify — under 5 minutes)
- Command reference table
- Links to deeper documentation

**Does NOT contain:** detailed data models, full architecture descriptions, environment variable tables, project structure trees, deployment guides. These belong in the appropriate doc type; README should link to them.

**Size guideline:** A README that exceeds ~100 lines is a sign that content should be extracted to dedicated docs.

---

### Package Guidance

**Contains:**
- The package's responsibility (what it holds) and its boundary (what it must not hold)
- What it may import, and what uses it
- Its own conventions: file naming, layout, the rules its code follows
- The test that checks a rule, where one does

**Does NOT contain:** rules for the whole repository (they live in `AGENTS.md`), why a rule was chosen (a design decision, in `adr.md` or the feature's design doc), the package's internals (the implementation doc).

**Where it lives:** the `README.md` in the package's own folder, where an engineer finds it beside the code and GitHub shows it; an agent reads it before reading or changing the folder's files, as the project's working rules tell it. A folder below inherits the guidance of the folders above it, and states only what it adds. The repository's own `README.md`, at the root, is the README type above, not package guidance.

### Retrospective

Why a piece of work kept going wrong, and the lessons learned from it, written when the owner asks for one.

**Contains:**
- What kept happening, each cause with an example of it
- The lessons, as why each change to the working rules was made

**Does NOT contain:** the working rules themselves (they live in `AGENTS.md`, and the retrospective links to them); history: no task, issue or PR numbers, dates, people's approvals or review rounds, so it stays true as the work it looks back on is merged and changed; links to docs not yet on the main branch.

---

## Diagrams as First-Class Citizens

Documentation here is **visual-first**. When a structure, flow, or set of relationships would read faster as a picture, the picture is mandatory, not optional: **every Architecture and Implementation doc MUST link at least one frame of the project's drawing**, and the diagram leads while prose annotates — never the reverse.

**Format — the project's drawing.** Every diagram lives in botkit's
drawing on Diagram Tale, one frame per diagram (`CLAUDE.md` lists it).
A doc links to the drawing and names the frame; docs carry no Mermaid or
image diagrams. Adapted for botkit by onboarding-bot-100 (2026-12-04),
under the requester's *"Adapt them to botkit"*: freechat keeps two
drawings, one for its architecture and one for the rest; botkit has one
drawing of its own, so both kinds of diagram are its frames. The owner,
of freechat's architecture drawing (2026-11-08): *"all of our
architecture diagram should be maintained in this drawing"*. The owner (2026-11-04): *"with diagramtale drawing, we don't need
mermaid diagrams"*. Reserve image files (in an `assets/` folder beside the
doc) for screenshots.

**Diagram types** (as frames of the drawing):
- **C4 (architecture, by zoom):** *Context* (the system among its users and external systems) → *Container* (deployable/runtime units and how they communicate) → *Component* (a container's internal modules). Include the levels that carry meaning; the *Code* level is generated on demand from the IDE, not hand-kept.
- **Behavioral:** sequence (request/response), state (lifecycles), flowchart (decision logic).
- **Relational:** ERD (data models and their relationships), plus class/type and component-dependency diagrams where they clarify design.

Which diagrams belong in which doc is listed in each type's **Contains** above. Keep each frame to one idea, let prose annotate rather than restate it, and update it in the same change as the thing it depicts.

---

## UI and UX Designs

**Every UI or UX design is an HTML page in
[`docs/ui-designs/`](ui-designs/), never a Claude artifact.** The owner
(2026-11-22): *"let's move all of our UI/UX design to html doc in folder
docs/ui-designs instead of Claude artefacts."* A page there is
self-contained: its styles, scripts, fonts and pictures are inside it, so
it opens from the repository with nothing fetched, in light and in dark.
A design doc links the page, and names the part of it it means; a screen
change is drawn there and marked *Proposed* before it is built.

`scripts/docs_rules_test.py` checks that no doc links a `claude.ai/artifact`
page, but the artifacts not yet moved, each marked so where it is linked
(*not yet moved: Ke is moving it*), which the test names in its list
`ARTIFACTS_NOT_YET_MOVED`; the PR that moves the last of them empties the
list. It also checks that each page in `docs/ui-designs/` fetches nothing
and has a dark look.

---

## Naming Convention

| Pattern                    | Use for                                     | Examples                           |
|----------------------------|---------------------------------------------|------------------------------------|
| `<topic>.md`               | Core docs (vision, product overview, etc.)  | `vision.md`, `product-overview.md` |
| `<dir>/README.md`          | Package guidance within a directory         | `server/README.md`                 |
| `guide-<topic>.md`         | How something works                         | `guide-auth-flow.md`               |
| `howto-<task>.md`          | How to do a specific task                   | `howto-add-migration.md`           |
| `runbook-<area>.md`        | Operate / incident response                 | `runbook-deploy.md`                |
| `<feature>-design.md`      | A feature's spec and acceptance criteria    | `bot-accounts-design.md`           |
| `adr.md`                   | System-wide decisions, one section each     | `adr.md`                           |
| `api-<surface>.md`         | API usage/contracts                         | `api-messaging.md`                 |
| `retrospective-<topic>.md` | Why a piece of work went wrong, its lessons | `retrospective-account-service.md` |

Use `-reference.md` instead of `-api.md` when the name already contains "api" (avoids `foo-api-api.md`).

---

## Cross-Referencing Rules

1. **Link, never copy.** If a fact is owned by another doc, use a relative-path link.
2. **Every doc states its scope in the opening paragraph** with "For X, see [other-doc]" pointers.
3. **Sibling docs cross-reference each other** in their opening paragraph.
4. **README is the entry point.** It links to deeper docs for detail.
5. **Agent context file updated** whenever a doc is created, renamed, split, or deleted.

---

## Table Formatting

1. **Wrap long cell text.** If a table cell's content makes the row hard to read or forces excessive horizontal scrolling, split it across multiple lines within the same cell. Every cell in a Markdown table should remain scannable without side-scrolling.
