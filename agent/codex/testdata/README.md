# Recorded from Codex

Recorded from `codex app-server` 0.156.1 on 2026-12-15, a turn asked to
run `echo hi` in the shell and then reply OK, on a read-only, ephemeral
thread:

- `command-turn.jsonl`: the turn's notifications, in order (`turn/started`,
  `item/started`, `item/completed`, `thread/tokenUsage/updated`,
  `turn/completed`), its thread and turn ids as recorded.
- `rate-limits.json`: `account/rateLimits/read`'s answer right after.
