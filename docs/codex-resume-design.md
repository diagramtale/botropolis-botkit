# Exact Codex resume and effort selection

A launcher replacing a session needs to keep its conversation and active
model even when another thread in the folder is newer. The owner's design
makes exact resume optional so ordinary starts and Continue retain their
existing behaviour.

## Exact resume

Capture the session identifier and model together from `Status()`. Pass
the identifier by pointer in `SessionRequest.CodexResumeThreadIdentifier`
and the active model in `Model` on every attempt. Nil leaves the usual
startup path intact. A non-nil pointer takes precedence over Continue,
even when empty, so a missing identifier cannot silently start a thread.

Require a nonzero UUID and a nonempty model without whitespace or control
characters before launch. Send both on `thread/resume`. Check the returned
identifier and model for presence and equality before exposing a session.
A failed write, lost answer, expired startup deadline or known server
exit during exact resume, including model lookup, stops the candidate. `*codex.CodexResumeError`
preserves the cause and distinguishes invalid input, missing thread,
unavailable resume and absent or mismatched reply fields. Startup option
errors remain separate. The caller keeps its previous session until success.

The caller owns the captured status across process restarts. Each relaunch
validates its own reply. Independent callers may resume the same thread.
The adapter has no shared writer, cross-device lock or server pool.

## Effort selection

Retain the original request through switches and relaunches. Use the first
matching model record, even if later pages repeat the identifier.
Exact resume and subsequent switches stop reading pages at that match.
An empty `Effort` omits `effort` from `turn/start`. A supported choice is
sent unchanged.
For an unsupported inherited choice use the model default. Exact resumes
and subsequent switches require that default to appear among supported
efforts. Legacy sessions keep the request when the default is absent.

On a working connection, unavailable metadata leaves support unknown.
Inherited requests keep their value with a warning on lookup failure
or missing metadata during exact resume. `CodexRequireSupportedEffort`
rejects unsupported or unknown explicit choices. A failed selection
returns `*codex.CodexEffortError` before publication or a model change.

`CodexSession.EffortSelection()` describes the next request. Each Ask
copies the model and effort together under the session lock. The completed
`Turn.CodexEffort` records that snapshot even if the model changes meanwhile.
Support describes the requested value. The selected value describes
`turn/start` and gives no confirmation of provider execution.

## Acceptance

The isolated app-server fixture exercises the adapter over pipes.

- `TestExactResumeInputs`, `TestExactResumeFailures` and
  `TestExactResumeTransport` reject bad input, failed writes, lost replies,
  missing threads, wrong or missing fields and exit during model lookup.
  No candidate prompts, lists or starts another thread, including on retry.
- `TestExactResumeLookupDeadline` and `TestExactResumeExitAfterLookup`
  reject an unanswered lookup in both modes and an exit after a reply.
  `TestExactResumeFirstPage` preserves known limits across a switch when
  a later page is unavailable.
- `TestExactResumeTurns` verifies switched models through repeated relaunches
  with a different newest thread. It compares resumed payloads and reports
  for supported xhigh, medium-only fallback and unreadable metadata.
- `TestExactResumeStrictEffort` and `TestExactResumeInvalidDefault` reject
  unsafe choices before a prompt or change of model.
- `TestExactResumeWithoutMetadata` and `TestExactResumeInFlightSwitch`
  check omission, a successful empty list and a switch during Ask.
- `TestContinueFirstMatch`, `TestContinueResumesTheFoldersNewestThread`
  and `TestASessionStartsAThreadWithItsInstructionsModelAndServers` cover
  duplicate model entries, ordinary Continue and fresh starts.
