# Recorded get_usage answers

The `response` of Claude Code's `get_usage` control request, recorded
from Claude Code 2.1.334 (`claude --print --output-format stream-json
--verbose --input-format stream-json --replay-user-messages
--dangerously-skip-permissions --tools "" --strict-mcp-config
--setting-sources ""`, the flags devteam's `arguments` always adds and
those of a locked-down session, sent only the control request, no user
message). The process wrote only the `control_response`, with
`session.total_cost_usd` 0; recorded first without
`--replay-user-messages` and `--dangerously-skip-permissions`, it
answered the same.
Design: [`docs/subscription-allowance-widget-design.md`](../../../docs/subscription-allowance-widget-design.md).

- `get_usage_subscription.json`: a signed-in Max subscription. Kept:
  `session`, `subscription_type`, `rate_limits_available` and, of
  `rate_limits`, `five_hour`, `seven_day` (their `utilization`,
  `utilization_precise` and `resets_at`), `seven_day_opus`,
  `seven_day_sonnet` and `limits` as answered. Removed: the account's
  spend and extra-usage credits, its usage breakdown and `behaviors`
  (request counts, recommendations), and the other named limits, all
  `null`.
- `get_usage_no_subscription.json`: the whole answer with
  `ANTHROPIC_API_KEY` set, and the same, byte for byte but the duration,
  with an empty `CLAUDE_CONFIG_DIR` (signed out).
