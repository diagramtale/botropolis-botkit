# Agent Constitution

The working rules for **freechat**. They are carried over from the owner's
earlier project, Diagram Tale; where a rule quotes the owner, the words were
said there, and the examples may still name that project's code.

## Iron Laws

Violation of any Iron Law requires immediate correction before proceeding.

1. **First principles first.** Before making any decision, proposing a solution, or asking the user a question, reason from first principles. Identify the fundamental constraints and goals, discard assumptions inherited from convention, and derive the answer from the ground up. Do not default to "how it's usually done" — justify every choice from root causes.
2. **Evidence before claims.** No completion claims without running verification and reading the full output. "Should work" is not evidence.
3. **No merge without tests.** Key functionality and critical code paths must have tests. Define acceptance criteria before implementing.
4. **Nothing hardcoded.** Secrets, credentials, absolute paths, infrastructure URLs: configuration, never source. Secrets in committed code = immediate revert. 
5. **Don't mock what you don't own.** Mocking code you don't own brings several problems: tests that are harder to maintain, implementation details leaking into them, and test intent obscured.
6. **No dead code.** Remove unused functions, classes, constants, variables, and modules. Code that is not used for any purpose must be deleted, not commented out or left "for later." This includes unused variables — do not leave assigned-but-never-read variables in the code.
7. **No tautological tests.** Every test must exercise real logic, a real function, or a real integration point. Tests that only assert the contents of a static data structure (e.g., verifying a dict literal has the keys you just typed) are not testing behavior — remove them. A test is valid only if a realistic bug could cause it to fail.
8. **Explicit types always.** All variables, function arguments, and return types must have explicit type annotations. No untyped declarations. This applies to function signatures, class attributes, and local variables where the type is not obvious from a literal assignment. The Python in `scripts/` and `tests/` is tooling, not product, and no check enforces types there (the owner, 2026-11-15, #534: *"we don't have any product written in python"* … *"Drop the Python type check"*). For Rust, `scripts/rust_let_types_test.py` checks it (the owner, 2026-11-14, #533); a `let` whose type can't be written ends with `// type inferred: <why>` (the owner, 2026-11-18, #533: *"Allow a reasoned comment"*).
9. **Docstrings declare responsibility.** Every source file must begin with a docstring explaining what the file does, and every exported function, method, and class must have a docstring stating its single responsibility — what it is accountable for, not a restatement of its signature. The purpose is to force articulation of responsibility before writing the code; a unit whose responsibility cannot be stated in one sentence is doing too much and must be split. Private/internal helpers are exempt unless their behavior is non-obvious. Once there is code, a test checks that every source file, tests included, begins with a docstring, and the checks named in the root `README.md` find an exported item without one.
10. **Simplest thing that works (KISS).** Keep code and design simple and stupid; never engineer beyond what is needed right now. Build for the requirement in front of you, not an imagined future. Before adding any abstraction, layer, option, indirection, config knob, or safeguard, justify it against a **concrete, present need** — if the only justification is "might need it later," "more flexible," "defense in depth," or "best practice," cut it. When two designs both satisfy the requirement, choose the one with fewer moving parts; prefer deleting over adding. Over-engineering is a defect, not diligence.
11. **Touch only what the change requires.** Never modify code unrelated to the task at hand — no reformatting, reflowing, or restyling lines you are not functionally changing. Do not run a whole-file formatter that rewrites untouched code; format only the lines you add or edit. A diff must contain the feature/fix and nothing else, so reviewers can see exactly what changed. Pre-existing style, naming, or lint issues outside your change stay as-is unless fixing them is the task.
12. **Views are separate from logic (MVVM).** In every user interface of the apps (not the static website, `site/`), a view (a React component, or its like on the stack chosen) only shows what its view-model offers and calls its actions; it holds no decisions, sends no server messages, and keeps no state but the purely visual (hover, focus, an animation). Every decision a screen makes lives in a view-model, a plain TypeScript class with no React, unit tested with fakes, joined to the view by a binding that holds no logic. A view that decides nothing and talks to no server (a static panel, a dialog that only opens and closes) needs no view-model: there is nothing to separate. The owner (2026-10-24), offered this or lighter ways: *"A. let's add it as a iron rule for every agent to follow"*. The static website was left out by the owner's choice (2026-11-11, option B in #319). How the files are named and laid out: each user interface's own `README.md`.
13. **High-level docs stay generic; a package's rules live beside its code.** `AGENTS.md` and the root `CLAUDE.md` hold only what applies to the whole repository. A rule, responsibility, boundary or convention of one package lives in a `README.md` in that package's folder, where an engineer finds it beside the code and GitHub shows it. **Before reading or changing a folder's files, read its `README.md` and those of the folders above it**: no agent tool loads them by itself, so this rule is what brings them in. Keep it true in the same change; give a new package one when it has rules of its own. A rule a test can check is checked by a test, and its `README.md` names the test rather than restating every case. Why a rule was chosen is a design decision, recorded in `docs/adr.md`, or in the feature's design doc if it shapes one feature, not in the guidance file. The owner (2026-10-25): *"yes. high level docs like CLAUDE.md and AGENTS.md should stay generic. let's make it an iron rule as well"*; and, offered `README.md` in place of `CLAUDE.md` so every agent tool and engineer reads the same file: *"yes, do it as you suggested and agreed"*.
14. **Question a rule that no longer fits.** Every rule this repository sets exists to protect something; reason about what (Iron Law 1). When a rule does not fit the case in front of you, no longer makes sense after circumstances changed, or works against first principles, do not follow it blindly: stop and raise it with the owner before going on, saying what the rule protects, where it fails and what it costs, and offer a rewording that keeps its purpose. Do not change, break or work around it until the owner answers; changing a rule is the owner's decision (`CLAUDE.md` §Whose Decision Is It). The owner (2026-10-25): *"let's add an iron rule in AGENTS.md to always ask agents to think from the first principles. If any of our rules don't fit, doesn't make sense under the new circumstances or violate the first principles, agents should always question our existing rules and raise the problem to users"*.

---

## Process

Every feature and fix follows one delivery flow. **Work is delivered when it
is in a test build** ([`docs/development-plan.md`](docs/development-plan.md)
§Delivery).

```
understand the requirement
  → interview the user → finalise the design
  → prepare the implementation plan
  → implement → test and validate locally → code review → create a draft PR
```

It loops back:

- **Planning meets an unexpected situation or new questions** → back to
  understanding the requirement, and to the user.
- **Local tests find bugs** → back to implementation. Only when all pass does
  the work go to code review.
- **Code review finds bugs** → back to implementation, and through local
  testing again. Only when all is good is the draft PR created.
- **CI fails on the PR** → back to implementation.

How to run each step:

- **Understand and design with the user.** The design is final when the user
  has said so, not when the agent thinks it complete
  ([`CLAUDE.md`](CLAUDE.md) §Whose Decision Is It).
- **Code review**: a subagent reviewing the diff (§Agent Dispatch), before the
  PR, not after.
- **Deploying** anything, anywhere, waits for the user to say yes to that
  deploy, in so many words.

Additional process rules:
- Read existing code and conventions before writing new code
- YAGNI: do not build for requirements that do not exist yet
- One class or module, one responsibility
- If behavior changed, update the nearest relevant doc
- Commit messages describe intent, not mechanics
- **A difference from a design doc found while building stops that part of the work and goes to the owner before code depends on it.** The builder writes it in the design doc as *Proposed by <agent> (date), not yet put to the owner (#<issue>)*, the issue that holds the question, with the reason it was found, and asks. implementation.md records how things work, never a design decision the owner hasn't made. A deviation already built is either put to the owner or reverted.
- **Before asking for verification, list the failure paths.** For every action the work adds or changes, write down what happens when its answer is lost, a write fails, it restarts midway, two devices do it at once, a service it needs is out of reach, or several servers serve it, and which test covers each; check each against the code before the review. The reviewer reviews the diff on its own first, as §Agent Dispatch says, and only then is given the list, to report any failure path missing from it or not covered as it says.
- **A subagent never decides design.** Each brief to a subagent tells it to stop and report any choice the design does not already make. Before work is committed as built, its diff is read for new choices marked as the agent's own or as proposed, and each goes to the owner first.
- **Check a fix yourself; never pass on a subagent's report.** Read the key fixes and run each one's pinning test with the fix taken out and put back.
- **Search for every caller.** For any behaviour a change touches, find every caller and every test of it, and run those tests.
- **Deliver large work as a stack of smaller pull requests,** each built on the one before, verified on its own and merged in order, so that each review covers a part it can check whole.
- **Merge the main branch as soon as it moves,** not at the end; a conflict that is a question of behaviour goes to the owner at once.
- When clarification is needed, ask **one question at a time**. Discuss and resolve it before raising the next. Do not present a list of questions for the user to answer in bulk.
- **Use only the terms the user agreed on.** Do not invent a term, or bring one in from elsewhere, to name a thing, a step or a part of the system, in a message, a document or a criterion, unless the user agreed to it and approved it. When something new needs a name, propose the name to the user and use it only once they approve it; until then, say what it is in plain words. A name that could mean many things is always made specific or given its context, as **AWS Systems Manager**, never "Systems Manager" alone.

---

## Agent Dispatch

Dispatch as subagents for isolated review. Each agent is given the diff or the modules to review, not the author's conclusions, and returns findings.

| Agent                  | When to invoke                                                 |
|------------------------|----------------------------------------------------------------|
| **Code review**        | After local tests pass, before the draft PR (see Process)      |
| **Architecture audit** | After structural changes spanning multiple modules            |

When in doubt, run code-review. It is cheap and catches regressions.

## Completion Gate

Before claiming any work is done, verify:
- It has reached the end of the delivery flow (§Process).
- Ran verification. Output confirms pass — pasted, not paraphrased.
- Behavior matches stated goal and acceptance criteria.
- Tests added or updated. Bug fixes have regression tests.
- No secrets, no hardcoded values, no accidental file additions.
- Changes scoped to the task. No unrelated diffs.
- Docs affected by the change are updated.

---

## Repo-Specific Rules

### Documentation System

This is a **standalone, single-project repository**. Every project document
lives at the repo root or under `docs/`; a package's guidance lives in its
own folder's `README.md` (Iron Law 13); there is no per-project directory layer.

**Single-source rule**: each fact lives in exactly one document. Other documents link, never repeat. Violations create maintenance drift and confuse agents.

**Documentation taxonomy**: See [`docs/documentation-rules.md`](docs/documentation-rules.md) for the general rules on doc types (vision, product overview, development plan, feature design, architecture, decision records, implementation, API, README), naming conventions, and cross-referencing.

**Where things live:**

| Scope                  | Location                      | Owns                                                              | Must not contain                                  |
|------------------------|-------------------------------|-------------------------------------------------------------------|---------------------------------------------------|
| Working rules          | `AGENTS.md`                   | the constitution — Iron Laws, process, gate, code quality         | project facts, paths, or design content           |
| Project entry point    | `CLAUDE.md`                   | canonical doc table, stack, key paths, load-bearing invariants    | the working rules (they live in `AGENTS.md`)      |
| Doc taxonomy           | `docs/documentation-rules.md` | doc-type rules, naming, cross-referencing                         | actual doc content                                |
| Project docs           | `docs/*.md`                   | per-type content (vision, product-overview, development-plan, `<feature>-design`, architecture, adr, implementation) | content owned by another doc type |
| README                 | `README.md`                   | orientation, quick start, setup steps                             | architecture, cross-component concepts            |
| Package guidance       | `<package>/README.md`         | a package's responsibilities, boundaries, imports and conventions | rules for the whole repository; why a rule was chosen |
| Inline docs            | alongside the code            | local detail                                                      | cross-component concepts                          |

The per-doc-type ownership and the file-naming conventions
(`guide-<topic>.md`, `howto-<task>.md`, `runbook-<area>.md`,
`adr.md`, `api-<surface>.md`, `retrospective-<topic>.md`) are defined by
[`docs/documentation-rules.md`](docs/documentation-rules.md);
[`CLAUDE.md`](CLAUDE.md) lists this project's canonical sources.

**When to update docs:**
- New feature/capability → `docs/product-overview.md`, its own `docs/<feature>-design.md` with its acceptance criteria
- Scope, priorities, or what is next → `docs/development-plan.md`
- New component, module, or external service, or a change to how parts interact → `docs/architecture.md`
- A change to the architecture → its frame in the architecture drawing (`CLAUDE.md`'s table), in the same change (the owner, 2026-11-14, #531).
- A design decision → `docs/adr.md` if it shapes the whole system, else the feature's `docs/<feature>-design.md`
- Internal mechanism, algorithm, data model, config, or security detail changed → `docs/implementation.md`
- Command, flag, or output contract changed → `apps/cli/README.md` (the CLI's commands), the feature's design doc (`docs/cli-design.md` for the CLI's own), and `crates/core/README.md` §Events (the events and their fields)
- A change to what a bot can do or how it does it (a command, flag or output a bot uses, a message type, a service, capability or allowlist, a limit or its default, or a rule every member keeps) → `site/developers.html`, the bot developer guide, in the same change, stating only what is built ([`docs/bot-developer-guide-design.md`](docs/bot-developer-guide-design.md))
- Dev setup or run steps changed → `README.md`
- A package's rules, responsibilities or boundaries changed, or a new package → that package's `README.md`, and why in `docs/adr.md` or the feature's design doc
- New canonical doc created/renamed/deleted → update the table in `CLAUDE.md`
- Documentation taxonomy rules changed → `docs/documentation-rules.md`

**Tables and diagrams** must be formatted with consistent column padding for readability.

---

### Code from other projects

**No GPL code from the Jami clones enters this repository**, copied,
translated or adapted; nor any other code whose licence would bind
freechat. Designs, protocols and ideas may be followed; source may not.
Licences of what freechat reuses: [`docs/guide-jami-mechanism.md`](docs/guide-jami-mechanism.md)
§Code and licences; why: [`docs/adr.md`](docs/adr.md) §Only code whose
licence does not bind freechat.

---

### Testing

- Tests verify behavior through the public interface, not mock wiring.
- Bug fixes require a regression test that reproduces the original failure.
- A test, or a check in one, disabled or turned back on updates
  [`docs/flaky-tests.md`](docs/flaky-tests.md) in the same change: every
  test that does not run in CI, why, and what would let it run again.

---

### Unit Testing Philosophy

**"Don't mock what you don't own"** — use fakes/in-memory implementations instead of mocking third-party SDKs.

---

### Design Principles

These govern how code is shaped here. They are not decoration: the point of the
layering in `docs/architecture.md` is that the logic that matters most sits in a
unit that can be tested with nothing behind it.

**SOLID is mandatory.** Its five principles are the first five below: single
responsibility, open to extension, substitutable implementations, small
segregated interfaces, and depending on interfaces.

- **Scalable and fault tolerant, unless the owner approves an exception.**
  Every server and service must be able to run as several instances behind a
  load balancer, any of which may stop at any moment, without losing,
  repeating or mixing up work. So state that correctness depends on lives in
  shared storage, never only in one process's memory: who holds what, what
  is waiting, what has been seen. Work that must happen once is claimed in
  shared storage, with an expiry, not assumed to be the only copy running.
  Scaling infrastructure itself (a load balancer, Redis) may stay off until
  it is needed, as long as switching it on is configuration, not a redesign;
  this is what keeps the principle within Iron Law 10. An exception is the owner's,
  written in the design doc with their words, never assumed.
- **Single responsibility.** One unit, one reason to change. Iron Law 9 is the
  enforcement mechanism: a responsibility that cannot be stated in one sentence
  is two responsibilities, and the unit must be split before it is written.
- **Depend on interfaces, not implementations.** A module states what it needs
  as a small interface it declares itself, and the wiring supplies it. This is
  what makes each boundary — network, subprocess, storage — testable without the
  real thing behind it.
- **Interfaces stay small and are segregated by use.** Prefer several narrow
  interfaces over one fat one: capabilities that fail differently and are used
  by different callers belong apart, and a caller that only reads must not be
  able to write or delete.
- **Open to extension where change is expected.** Points where new cases arrive
  on someone else's schedule — new message kinds, new commands, new providers —
  take new cases, not edits to existing ones.
- **Substitutable implementations.** A fake used in a test must satisfy the same
  contract as the real one, including its failure modes. A fake that cannot fail
  tests nothing worth knowing.
- **DRY, but only for the same fact.** Two pieces of code that look alike but
  answer to different owners are not duplication; extracting them couples things
  that should move independently. Duplication of a *decision* is the thing to
  remove.
- **A fact two languages share comes from one source.** A value that code in
  two languages must agree on, such as a protocol version or a limit, is
  generated from the schema they share, or checked by a test that fails when
  they differ; never written by hand in each.
- **Low coupling, high cohesion.** Everything a module owns should change
  together and for the same reason; what it needs from elsewhere should be
  narrow and named. Coupling is asserted structurally — by a test over the
  module dependency graph — wherever it is load-bearing, not left to
  convention. A rule nothing checks is a rule that has already been broken.
- **No cyclic dependencies.** Dependencies point one way. No unit depends,
  directly or through others, on something that depends on it: not in its
  imports, and not in what it is given when it is built. Each unit is built
  after everything it is given, with all of it, and nothing is assigned to
  it after it is built; a unit that would need something not yet built is
  in a cycle. A cycle is coupling, and is fixed by one of these, whichever
  states each unit's responsibility in one sentence:
  - **Depend on an abstraction.** The unit that needs something declares a
    small interface for it, and the other side implements it, so the
    dependency points the other way. This breaks a cycle of imports. It
    does not break one of building: if the same two objects still need
    each other when they are built, the coupling is only hidden.
  - **Break down and segregate.** A unit that two others need in different
    ways holds two responsibilities, most often a change and a read the
    other side needs to tell of it. Split it, and give each side a small
    interface over only the part it uses.
  - **Aggregate.** What both sides need moves into a unit of its own that
    both depend on and that depends on neither; and two units that always
    change together and cannot be built apart are one responsibility,
    merged into one.

  Between values, the wiring that builds them (such as a server's
  composition root) builds each after all it is given, in one pass from top
  to bottom, which review checks.
- **Code shared between deployables lives in a declared shared module.**
  Deployables do not import each other's files by relative path, except where
  a package's `README.md` allows it for now; what they share sits in one
  module with no dependency on any one runtime.
- **Generated code is owned by the module it lives in.** Each module
  generates and checks its own generated code; a generator in one module
  never writes into another module's tree.
- **Every failure is told to whoever asked.** When a request, message or
  command fails, the human or bot that sent it is told that it failed and,
  as far as is safe, what failed; a failure only logged, or dropped as a case
  that cannot happen, is a defect. The one exception is a reply that would
  help an attacker, such as which accounts exist or why a credential was
  refused: that reply stays generic, but still says it failed. A test that
  pins silence on a failure pins a defect. The owner's rule (2026-10-28):
  *"we should always give the reply to human or agent to let them know what
  failed. communication is essential unless it exposes security risk"*.
- **Orchestration is separated from computation.** Sequencing and I/O in one
  place, pure transforms in another, so the logic worth testing needs no
  fixtures to reach.
- **No build output in git.** Files a build or a tool makes (`dist/`,
  `*.tsbuildinfo`, caches, test results) are ignored, never committed; a
  generated file is committed only when the code reads it and a test checks
  it is current.
- **No logic in the database.** Behaviour lives in the server, never in
  triggers or SQL functions. Migrations hold tables, constraints and indexes;
  a rule that acts on the data is a statement the server runs, in its code, where
  it is read, reviewed and tested with the code that depends on it.

---

### Code Quality

- **Names are spelled out in full.** No abbreviations, no single-letter
  variables, no clipped words: `configuration` not `cfg`, `request` not `req`,
  `listener` not `ln`, `toolRegistry` not `reg`. This includes method receivers
  and `self`-style parameters where the language lets you name them, and
  departs from any language convention that says otherwise, deliberately:
  a name must state what it is when read on its own rather than by scrolling
  to its declaration. File names carry their subject too: `mcp_server.<ext>`,
  not `server.<ext>`.
  **A type's name reveals its intention when read alone**, in every language:
  read without its package, module or file, it says what the type is and what
  it is responsible for. `Store` does not: which store it is depends on its
  package, the code using it does not say, and a search for it finds dozens.
  `DrawingsStore`, `mcp.MCPServer` and `presence.PresenceService` do. When in
  doubt, include the context: a word of context repeated costs less than one
  missing. The owner (2026-10-31), of an exception that said a type is never
  prefixed with its module (`mcp.Server`, never `mcp.MCPServer`):
  *"mcp.MCPServer is the right one and mcp.Server is absolutely wrong. let's
  remove this rule"*; and then: *"the rule is whenever we read a type name
  alone, is the type name intention revealing? can we get a sense of this
  type's responsibilities? … this is a language agnostic rule which should be
  applied everywhere in our codebase"*; and *"we rather have redundant context
  information than missing context info"*.
  *Exception:* an error may be named `err`, in every language. Nothing else:
  never `e`, and no other abbreviation or single letter. The owner
  (2026-11-09): *"our code must be readable and names must be intention
  revealing. err is fine but not e. e could be error or exception"*. This
  replaced an exception for Go alone, `ctx` and `err` (2026-10-27).
- **Readability outranks brevity.** When shorter code and clearer code
  conflict, choose clearer — more lines and longer names are never a cost
  worth counting against being understood on first read. One concrete rule
  falls out of this: **no anonymous function is used where it is written.
  Every function literal is first assigned to a variable whose name states
  its intent, and that variable is what gets returned, stored, or passed.**
  A bare lambda tells the reader nothing; the name is the only place its
  purpose can live.

  ```
  // Not this — the caller receives a mystery function:
  return started, function() {
      registry.running.remove(id)
  }

  // This — the name announces the purpose before the body is read:
  deregister = function() {
      registry.running.remove(id)
  }
  return started, deregister
  ```

  The same applies to callback arguments — the name states the rule the
  closure implements, so the call site reads as a sentence:

  ```
  oldestFirst = function(earlier, later) {
      return earlier.elapsed > later.elapsed
  }
  sort(listing, oldestFirst)
  ```

  *Exception:* a closure may be written inline where it is used when it is
  short and its parameters have intention-revealing names:
  `.map(|contact| contact.id)`, never `.map(|c| c.id)`. A longer one, or one
  whose purpose is not obvious from its use, still gets a named variable. The
  owner (2026-11-09): *".map(|contact| contact.id) is acceptable because its
  semantics is very clear with contact and id"*.
  *Exception:* a call that already names the closure in the same statement,
  such as a test case registered under a descriptive string name, where a named
  body variable would only restate the string beside it. In TypeScript, a
  closure written as an object key's value (`{ onSave: () => … }`) or as a
  default, a parameter's (`save = () => …`) or a destructured name's
  (`{ onSave = () => … }`), is named too: the key or the name says what it
  does, as a method shorthand would.
  *Checked* (#392; the owner, 2026-11-12: *"it's all about intention
  revealing. unnamed closure is hard to readable to reveal its intent"*):
  a function literal whose first and last lines differ is never used where
  it is written; one line is the check's measure of *short*, and a short one
  whose purpose is not obvious is still named, by review. Named means bound
  to a variable by its declaration or an assignment (in Rust, a `let`,
  `static` or `const`, or `place = ...`), or, in TypeScript, the key, class
  field, method, default or JSX attribute (`onClick={...}`) it is the value
  of, or the test case registered under a string name (`test`, `it`,
  `describe` and their members, the string first, the closure last).
  A type assertion or parentheses around it do not change where it is
  written. Anywhere else, passed, returned or stored, it fails the checks:
  ESLint's `freechat/named-closures` for the TypeScript and the site's
  JavaScript (`apps/desktop/eslint-named-closures.mjs`), and
  `scripts/rust_closures_test.py` for the Rust. No exceptions, and no
  comment turns either off.
  *Boundary:* readability outranks brevity, not correctness — a clearer
  shape that changes behavior is not a readability improvement.
- Remove unused imports before committing.
- DRY: if the same logic appears twice, extract it (§Design Principles, *DRY, but only for the same fact*). Near-duplicates differing only in a parameter must be parameterized.
- Separate orchestration (sequencing, coordination) from computation (pure functions, data transforms).
- Iron Laws 6-8 (no dead code, no tautological tests, explicit types) also apply here — see §Iron Laws above.
- Docstrings on files and exported units are mandatory — see Iron Law 9.

---

## References

| Resource                          | Path                                                                  |
|-----------------------------------|-----------------------------------------------------------------------|
| Project entry point / agent router | [`CLAUDE.md`](CLAUDE.md)                                             |
| Working rules (this constitution) | [`AGENTS.md`](AGENTS.md)                                              |
| Documentation taxonomy            | [`docs/documentation-rules.md`](docs/documentation-rules.md)          |
| Project docs                      | `docs/`                                                                |
| A package's rules                 | its `README.md`; the map of packages in [`docs/architecture.md`](docs/architecture.md) §Packages |
