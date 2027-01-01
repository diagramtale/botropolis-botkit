# Exact Codex resume and effort selection

Approved by the owner for task 82.

## Contract and plan

1. Add optional SessionRequest.CodexResumeThreadIdentifier (*string).
   Nil preserves fresh and Continue behaviour. A supplied pointer takes
   precedence over Continue even on retry. Require a valid captured
   identifier and active Model before launch. Send both on thread/resume.
   Validate the returned thread and model before publishing the session.
   A typed CodexResumeError distinguishes invalid input, unavailable or
   missing thread, missing and mismatched reply fields from one another.
   Keep underlying errors inspectable and startup option errors separate.
   Stop failed candidates. The caller keeps the original until success.
2. Add optional SessionRequest.CodexRequireSupportedEffort and expose
   CodexSession.EffortSelection() with model, requested and selected effort
   and supported, unsupported or unknown capability. Record that snapshot on Turn.CodexEffort and use it
   for turn/start. Strict explicit choices fail on unsupported or unknown
   capability before a prompt, leaving a failed switch unchanged. Inherited
   choices use the model default when unsupported and retain the request
   with a warning when metadata is unavailable. Refit from the original
   request on switches and relaunches. Selection never confirms provider use.
3. Document the adapter contract and verify with focused tests and vet.
   Leave launcher policy, other providers and Setup unchanged.

## Acceptance

Exercise the real adapter against an isolated simulated app-server.
Check the exact request after switching model and on repeated relaunches
with a newer unrelated thread. Assert no list or start on exact paths,
including retries, and no prompt or replacement on invalid input, server
failure, missing thread or absent or wrong reply identity or model.
Check fresh and Continue separately. Compare selection to resumed turn/start
payloads for xhigh, medium-only and unavailable metadata, including explicit
rejection and inherited fallback. Report fixture evidence separately from
live use. Supply Kai the pushed module revision, pin command and results.

## Failure paths

- Invalid input never launches a process (`TestExactResumeInputs`).
  A failed write, lost answer or server exit during resume returns the
  wrapped call error. `TestExactResumeFailures` exercises a dropped reply,
  server errors, invalid replies and retry. It checks that the candidate
  stops without starting a turn. The write failure shares this error path
  and has no separate injection test.
- The caller owns the captured status across process restarts. Each
  relaunch validates its own reply, regardless of other sessions in the
  same folder (`TestExactResumeTurns`). The adapter has no shared writer,
  cross-device lock or server pool. Concurrent callers can each resume
  the same thread. The SDK makes no exclusive ownership guarantee.
- A failed model lookup or switch cannot replace a strict selection
  (`TestExactResumeStrictEffort`). The model and effort used by Ask
  are copied together before the request leaves the session lock.
