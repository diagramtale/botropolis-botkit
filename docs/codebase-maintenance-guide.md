# Codebase Maintenance Guide

How the codebase is kept up to date and maintainable: its docs true to the
code, every feature's expectations written down, the code well modularised and
simple, and every feature delivered as specified. For the working rules a run
judges code against, see [`AGENTS.md`](../AGENTS.md); for where each kind of
fact belongs, see [`documentation-rules.md`](documentation-rules.md).

**Status: draft**, carried over from the owner's earlier project, Diagram
Tale, where it was worked out with the owner on 2026-10-17 and revised on
2026-10-26; not yet final. A run's access check (§Before anything
else) fails on whatever is missing, and the run stops and tells the
owner.

---

## Goal

**Keep the codebase up to date, maintainable, free of code smells, and
following best practices.** In the owner's words, 2026-10-17.

A codebase meets the goal when:

- **The docs are the truth.** What is documented is the fact of the vision,
  product, features, functionality, architecture, design, working mechanisms
  and decisions as they are on `origin/main`: nothing stale, each fact in one
  place, no delivered build-time content left behind. This includes the
  [knowledge drawing](https://diagramtale.com/#d=53b156e6-9697-4afa-838b-9466dad16252), the codebase's most important doc.
- **Every feature's expectations are written down.** Each feature has clear
  acceptance criteria, and any that are missing or ambiguous are in front of
  the owner.
- **The code is modular and simple.** It follows the principles of
  [`AGENTS.md`](../AGENTS.md), with no unnecessary coupling or complexity.
- **Every feature is delivered as specified, and verifies itself.** Each
  criterion is implemented and has a test that would fail if it broke, or a
  limitation, agreed with the owner, saying why it cannot be verified.
- **Nothing is kept without a purpose.** No code or artefact stays that
  nothing uses.

What a run cannot settle itself — a doc and the code disagreeing with no clear
answer, an unclear criterion, a design problem, a defect, a functionality
without a test, something that may be unused — goes to the owner as a GitHub
issue. Once the owner has approved an issue, the run delivers it. Each step
below serves one of these outcomes.

---

## Two kinds of run

| Run                            | Covers                                                                  |
|--------------------------------|-------------------------------------------------------------------------|
| **Whole-codebase maintenance** | Every doc, every feature and all our code, in one run.                  |
| **Incremental maintenance**    | Everything a change since the last run affects, seen whole (see below). |

A run happens when the owner asks for one: *"run whole-codebase maintenance"*
or *"run incremental maintenance"*. Nothing schedules it. A Claude Code
session carries it out with the project skill
[`.claude/skills/codebase-maintenance/`](../.claude/skills/codebase-maintenance/SKILL.md):
the order of the work, and a subagent scanning each feature.

*Proposed by Claude (2026-11-14, #531):* the docs no feature owns, which
the whole-codebase run checks, include the project skill's `SKILL.md`,
`vendor/opendht/FORK.md`, `docs/desktop-checklist.md` and
`docs/iphone-checklist.md`.

**The truth is `origin/main`.** Every scan fetches and checks against
`origin/main` at one commit, recorded in its plan doc. Code on a branch,
in an open PR or deployed ahead of merging is not yet true; a doc that says
otherwise is a finding.

**What incremental maintenance covers.** The baseline is the commit recorded
by the newest plan doc in `~/dev-plans/freechat/`, of either kind, whose
scan finished; with no earlier run, the run is a whole-codebase one.
*Proposed by Claude (2026-11-14, #531):* "whose scan finished", as the
project skill has it. From
`git diff <baseline>..origin/main` the run works out:

- the features whose code changed, and covers each **whole**: its design doc,
  all its acceptance criteria, and all the code and modules that implement it;
- every doc that changed;
- the modules the changed code sits in, reviewed whole, not line by line.

A small change to one file of a feature re-verifies all of that feature.

**What is reviewed.** This repository, and in freechat's fork of OpenDHT
only our changes: the diff from the upstream commit the fork is based on
([`adr.md`](adr.md) §OpenDHT forked, its secure layer dropped, its little
crypto on aws-lc). Upstream's code,
and the Jami clones kept beside this repository for reference, are out of
scope.

---

## The flow

```
check access
  → scan (the seven steps), its fixes in one draft PR
  → the plan doc; no tickets to file?  done, but for the scan's PR, if any:
        the owner merges it → "continue the maintenance plan" → deploy it as below
  → file the tickets, listed in the plan doc
  → the owner reviews and approves the tickets, and merges the scan's PR
  → "continue the maintenance plan" → the plan doc
  → the scan's PR merged: deploy it, on the owner's yes
  → pick one approved ticket → implement → test and validate locally → code review
        (bugs found, here or in CI → back to implement; a design issue → back to the owner)
  → create the draft PR → CI passes → mark it ready → merge
  → deploy it, on the owner's yes
  → update the plan doc → the next ticket
  → every approved ticket delivered or skipped?  done
```

A run has two halves. **The scan** finds what is wrong, fixes what it is
confident of, and files the rest as tickets. **Delivering the plan** implements
the tickets the owner has approved, one at a time. Between them the run
stops for the owner's approval, and resumes when the owner asks it to
continue the plan: *"continue the maintenance plan"*. Nothing schedules it.

**A run works in a worktree, never the owner's checkout** (the owner,
2026-11-14, #531: *"Always a worktree"*): a new worktree of `origin/main`
beside the checkout. The scan's worktree is removed when the scan ends,
whatever its last step: its PR opened, or, with no fixes, its tickets
filed. A scan that stopped goes on in its worktree; if that worktree is
gone, the run adds a new one at the branch it pushed (or at `origin/main`
if none was pushed) and goes on there. Nothing in the owner's checkout is
changed.

## Before anything else: check access

A run's first act is to check it has every permission and access it needs,
before it reads, changes or files anything:

| Needs                                   | Checked by                                                                       |
|-----------------------------------------|----------------------------------------------------------------------------------|
| Fetching `origin/main`                  | `git fetch origin`                                                               |
| Pushing a branch and opening a draft PR | `gh auth status`, and push access to this repository's GitHub remote             |
| Filing and labelling issues             | write access to issues in this repository's GitHub remote                        |
| Editing the knowledge drawing           | the Diagram Tale MCP connected, and the drawing open to it as an editor          |
| Editing the architecture drawing        | the Diagram Tale MCP connected, and the drawing open to it as an editor          |
| Running every test suite                | everything each suite needs, as [`README.md`](../README.md) lists it, present, except the suites only a Mac runs, listed in §5 (some of CI's `macos` and `ios` jobs' steps): on another machine the run quotes instead the `macos` and `ios` jobs' conclusions in CI's newest completed `nightly.yml` run on `main`, read with `gh run view <id> --json jobs`; on a Mac, a missing need of the iPhone steps (`README.md` §The iPhone steps) stops those steps only, and the run tells the owner what to install (§5) |
| Writing the plan doc                    | `~/dev-plans/freechat/` writable on this machine                                 |

If any check fails, the run stops there and tells the owner what is missing.
It does not start with part of its access and skip what it cannot do.

Delivering the plan checks, each time the owner asks the run to continue, the
access above, merge access to this repository with its CI able to run, and
the access the deploy commands in [`runbook-deploy.md`](runbook-deploy.md) need.

## The scan: seven steps

### 1. Make the docs true

Compare every doc in scope with the code at `origin/main`, then:

- **Update what is stale** — status, behaviour, names, paths, numbers.
- **Merge duplicates** so each fact lives in one place; the others link to it.
- **Remove build-time content** once delivered: build steps, deploy status
  ("deployed on …"), branch and PR references, plan approvals, and
  Open items that have been resolved. What stays is the truth of the vision,
  product, features, architecture, design, mechanisms and decisions.

**Each feature has one design doc**, `docs/<feature>-design.md`, its canonical
spec: what it does, its decisions, how it works, and its acceptance criteria.
A feature without one gets one, written from what the docs already say,
however short. The core docs (`product-overview`, `architecture`,
`implementation`) link to it rather than repeat it. `development-plan.md`
keeps only scope, priorities and what is next. `CLAUDE.md` §Current state
keeps only what is in flight. The first whole-codebase run moves the
criteria still in `development-plan.md` into the design docs.

**The bot developer guide**, [`bot-developer-guide.html`](bot-developer-guide.html),
is checked against the code at `origin/main` by every run, as the docs
are: each statement it makes true of what is built, nothing planned in
it, every API name in it found in the code, and its examples compiling
(`docs/botkit-design.md`, criterion 11).

**The knowledge drawing** of the codebase, <https://diagramtale.com/#d=53b156e6-9697-4afa-838b-9466dad16252>, is always kept up to
date: what is stale updated, what is missing added, what no longer exists
removed, all against `origin/main`. The run edits it directly through the
Diagram Tale MCP, which a run needs connected; the drawing's history is the
review, and any change can be rewound from it.

**The architecture drawing**,
<https://diagramtale.com/#d=503f2e55-c41e-4843-ac17-a73669e6da45>, holding
the architecture's diagrams, is kept up to date by both: whoever changes
the architecture updates its frame in the same change, and every run
brings it up to date (the owner, 2026-11-14, #531: *"I think both. Whoever
makes an architecture change should update that drawing. Also, the
maintenance bot should keep it up-to-date."*). A run, through the Diagram
Tale MCP, checks each frame against `origin/main`, updates the stale ones,
adds the missing ones, and records the drawing's version before and after
in the plan doc.

A fix is made only when the run is confident of it; otherwise it is a finding
(step 3).

### 2. Check every feature's expectations

For each feature in scope, read its design doc's acceptance criteria. Is each
one clear, checkable, and consistent with the rest of the docs? A criterion
that is missing, ambiguous or contradictory is filed as `unclear-criteria`.
The run does not settle it: what a feature should do is the owner's decision
([`CLAUDE.md`](../CLAUDE.md) §Whose Decision Is It).

### 3. Report what cannot be judged

When a doc and the code disagree and the run cannot tell with confidence which
is right, it changes neither and files a `doc-code-conflict` issue: the doc's
words, the code's behaviour, and why it is unclear.

### 4. Review the code's design

Review the code in scope against the Iron Laws and §Design Principles of
[`AGENTS.md`](../AGENTS.md): single responsibility, small segregated
interfaces, dependence on interfaces, no cyclic dependencies, KISS, no dead
code, explicit types, docstrings that declare responsibility, honest tests.
Modularisation and simplicity come first: look for unnecessary coupling,
cycles in what each unit imports or is given when it is built (a field
assigned after building is one), needless layers and complexity that buys
nothing. Each problem is filed as `design`, citing the rule it breaks.

When a problem breaks no rule in `AGENTS.md`, the rule is missing: the run
adds it to `AGENTS.md`, in its own commit of the scan's PR, and files the
finding.

### 5. Check every feature is delivered

For every acceptance criterion in scope, find the code that implements it and
a test that would fail if it broke, and run every test suite the repository
has.

**The suites only a Mac runs** are these steps of CI's `macos` job: the
desktop app's Rust tests, macOS clippy and `tests/network/h264.sh`; and of
its `ios` job: `tests/ios`, iOS clippy and the simulator smoke test. On a
Mac, the run runs them as every other suite, the `ios` job's as
[`README.md`](../README.md) §The iPhone steps gives them. Before those
steps, it checks each thing they need with the README's check command. If
any is missing, the run installs nothing and does not run those steps: it
tells the owner which are missing and the README's install command for
each (the owner, 2026-11-15, #531: *"let me install it. tell me what is
missing and how to install"*). It records in the plan doc that those steps
were not run for the missing tools, which is no finding. On a
machine that isn't a Mac, the run skips these steps only, runs every other
suite, and says so in the plan doc (the owner, 2026-11-14, #531: *"Skip
them; CI covers them"*). It reads the newest completed `nightly.yml` run
on `main` (`gh run list --workflow nightly.yml --branch main --status
completed`), so a run still going at the time is never taken, names the
commit it ran on, and quotes in the plan doc that run's `macos` and `ios`
jobs' conclusions, read with `gh run view <id> --json jobs`, where they are
named `tests / macos` and `tests / ios`. A job whose conclusion is anything
but `success` is a `defect` finding, as a failing test is, so a failed,
cancelled or skipped job never counts as covered.

| Found                                  | Becomes                       |
|----------------------------------------|-------------------------------|
| A failing test                         | a `defect` issue              |
| A criterion no code implements         | a `defect` issue              |
| A criterion implemented but not tested | a gap for step 7 to close     |

The scan fixes no code; it only removes what step 6 finds unused and adds the
tests step 7 writes for step 5's gaps. Code problems are issues: once the
owner approves one, the run delivers it (§Delivering the plan).

### 6. Find what is unused

Find code and artefacts that nothing uses: source files, functions, types and
exports; scripts; assets and content; configs; test fixtures; generated
output such as test captures and evidence; dependencies. Used means
something loads, imports, runs, deploys or depends on it, or a doc names it as
a tool someone runs. A reverted feature's leftovers, or a capture committed
by mistake, are the typical case.

- **Certainly unused** — nothing in the repository refers to it at all: the
  run removes it, one commit per removal, the commit message giving the
  searches that came back empty.
- **Possibly used from outside the repository** — a script run by hand, a
  file a deployment fetches, a command an agent's own instructions name: the run files an
  `unused` issue with what it searched and why it is unsure.

### 7. Close the verification loop

Every delivered functionality verifies itself — a test, run in the suites,
that would fail if it broke — or its feature's design doc names, beside the
criterion, the limitation that exempts it: why it cannot be verified
automatically and how it is checked instead. For each gap step 5 found:

- **The run adds the test** in the scan's PR when it can write one confidently: the
  criterion is clear, the code plainly meets it, and the test passes on the
  machine. One commit per feature.
- **Otherwise it files an `untested` issue**: the test fails (a `defect`
  too), or the test needs fixtures or infrastructure
  that do not exist. When the run judges the gap cannot be verified
  automatically at all — real devices on separate networks, a real model
  provider, how the macOS app looks — the issue says so. A gap whose criterion is
  unclear is left to step 2's `unclear-criteria` issue.

**Exemptions are the owner's.** The run never writes one. The owner settles
each in conversation, and the limitation is then written into the design doc
through a PR.

---

## The plan doc

Each run keeps one plan doc, a Markdown file on this machine:
`~/dev-plans/freechat/<date>-<kind>-maintenance.md`, such as
`2026-11-04-incremental-maintenance.md`. It is the run's record and its state:
a run that resumes reads the newest one to know where it is. Plan docs live
only on this machine. Each holds:

- the kind of run, its `origin/main` commit and, for incremental runs, its
  baseline;
- the scan's pull request, whether the owner has merged it, and whether it is
  deployed;
- the knowledge drawing's version before and after the run, and what changed
  in it;
- the architecture drawing's version before and after the run, and what
  changed in it;
- on a machine that isn't a Mac, that the suites only a Mac runs were
  skipped and every other suite run, and the newest completed `nightly.yml`
  run on `main`, its commit and its `macos` and `ios` jobs' conclusions (§5);
- on a Mac missing something the iPhone steps need, that those steps were
  not run, and what was missing (§5);
- every ticket it filed or commented on, in the order the run proposes to
  deliver them, each with its status — waiting for the owner, approved, in
  progress, its pull requests, merged, deployed, or skipped and why — and the
  tickets it depends on.

**When the scan has no tickets to file, the run has nothing to deliver.** The
plan doc records the commit it checked, the scan's PR if it made one, and that
it filed no tickets. A scan's PR is still deployed once merged: the owner's
*"continue the maintenance plan"* does it.

## Approving tickets

Every ticket a run files is labelled `under-review`: waiting for the owner to
decide what to do and how. The owner reviews each, writes the decision in it,
and labels it `ready-to-go`. A run implements only `ready-to-go` tickets, and
only what the ticket's decision says; it never approves a ticket itself
([`CLAUDE.md`](../CLAUDE.md) §Whose Decision Is It).

An open issue the scan commented on, instead of filing the same finding
again, is one of the run's tickets too: delivered if it is `ready-to-go`,
otherwise labelled `under-review` and waiting for the owner like the others.

When the owner asks it to continue, the run updates the plan doc from the
tickets' labels and delivers the approved ones. **It waits for the scan's
PR:** while the owner has not merged it, the run says so and stops, so that
every ticket builds on the scan's fixes.

**Once the owner has merged the scan's PR, the run deploys it** from a
temporary worktree of the latest `origin/main` (the owner, 2026-11-14,
#531: *"I don't expect any changes on main branch. Also, the deploy should
happen from the latest main after merge"*, then, offered a temporary
worktree of the latest `main`, *"yes"*):

- it asks the owner first; nothing below happens without the owner's yes
  to this deploy, and if they say no, no worktree is added;
- `git fetch origin`, then `git worktree add --detach <temp> origin/main`;
- it checks that `git -C <temp> rev-parse HEAD` equals the commit
  `git ls-remote origin refs/heads/main` reports right then; if the two
  differ, `main` moved: it runs `git worktree remove --force <temp>` and
  starts again from `git fetch origin`;
- it deploys from `<temp>` at once, with the commands in
  [`runbook-deploy.md`](runbook-deploy.md); if
  `scripts/deploy_servers.sh` stops with *"Deploy only from the latest
  main, clean: check out main and pull it first."*, it checks out and
  pulls nothing. The script gives that one message for two causes, after
  its own `git fetch`: `<temp>`'s `HEAD` is not `origin/main`, or
  `git status --porcelain` in `<temp>` prints something. The run tells
  which with `git -C <temp> status --porcelain`:
  - if it prints something, `<temp>` has changes: the run stops; it keeps
    what it printed, runs `git worktree remove --force <temp>`, and tells
    the owner what changed and which step changed it; it does not start
    again;
  - if it prints nothing, `<temp>`'s `HEAD` was not the latest
    `origin/main`: it runs `git worktree remove --force <temp>` and starts
    again from `git fetch origin`;
- any other refusal or failure stops the run: it runs
  `git worktree remove --force <temp>`, then tells the owner;
- then `git worktree remove --force <temp>`.

Every exit once `<temp>` is added ends with
`git worktree remove --force <temp>`: a stop, a failed check, a failed
deploy, as well as a deploy made. Nothing is committed or pushed to
`main`. *Proposed by Claude (2026-11-14,
#531):* a docs-only PR has nothing to deploy (§Delivering the plan, step 6).

## Delivering the plan

The run picks one approved ticket at a time and takes it through the delivery
flow of [`AGENTS.md`](../AGENTS.md) §Process, with one addition: the PR is
merged, once CI passes, before the deploy, which is then made from
`origin/main`.

1. **Implement** what the ticket's decision says, in a worktree of
   `origin/main` on the ticket's branch, removed once merged (§The flow,
   the owner's *"Always a worktree"*).
2. **Test and validate locally**: the tests of every part the change touches,
   and the ticket's feature's acceptance criteria. A failure goes back to 1.
3. **Code review** by a subagent reviewing the diff. A bug goes back to 1.
4. **Create the draft PR**, referring to the ticket.
5. **Merge once CI passes.** CI runs the tests of every part the change
   touches. A failure goes back to 1. Once it passes, the run marks the PR
   ready and merges it. A merge never goes ahead with CI failing or not yet
   run.
6. **Deploy** from a temporary worktree of the latest `origin/main`, as
   §Approving tickets gives, once the owner has said yes
   ([`AGENTS.md`](../AGENTS.md) §Process). The commands are in
   [`runbook-deploy.md`](runbook-deploy.md). *Proposed by Claude
   (2026-11-14, #531):* a PR that changes nothing outside `docs/` and
   Markdown files has nothing to deploy: the run records "nothing to
   deploy" in the plan doc and asks no deploy.
7. **Update the plan doc**, close the ticket with a comment naming the PR, and
   pick the next.

**A design issue sends the ticket back to the owner.** When implementing or
reviewing a ticket shows that its decision cannot be carried out as written,
the run stops work on it, comments why, labels it `under-review` again, and
marks it skipped in the plan doc. It carries on with the other tickets, except
those that depend on the skipped one, which are skipped too.

Tickets still waiting for the owner stay in the plan doc as waiting; a later
*"continue the maintenance plan"* delivers them once approved, as it does a
skipped ticket the owner has approved again.

**The run is done** when every approved ticket is deployed or
skipped, until the owner asks it to continue again. Its last act is to say so in
the plan doc, listing what was skipped and why.

## What a run produces

**One draft PR from the scan**, for the scan's step 1 fixes, any rule added
to `AGENTS.md`, and the scan's step 6 removals and step 7 tests, with **one commit per
doc, removal or feature's tests**. Each commit message
says what was wrong and the evidence for it, so the owner can review commit by
commit and drop any. It follows the delivery flow in
[`AGENTS.md`](../AGENTS.md) §Process up to the draft PR, and **the owner
merges it**: its fixes were never approved as tickets, so the review is the
owner's one look at them. Once merged, the run deploys it, on the owner's yes
(§Approving tickets).

**One issue per finding** in this repository. Labels: `maintenance`, `under-review`, and one kind —
`unclear-criteria`, `doc-code-conflict`, `design`, `defect`, `untested` or
`unused`.
The body gives the evidence (file and line, the doc's words), and the decision
or fix it asks for. Before filing, search open issues; if the finding is
already there, comment on it instead.

**One PR per approved ticket**, merged once CI passes and deployed on the
owner's yes.

**One plan doc**, in `~/dev-plans/freechat/` (§The plan doc).
