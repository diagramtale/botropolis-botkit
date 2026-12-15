# `agent/harness`

**Holds:** the switch between agent harnesses (docs/botkit-design.md
§Agent harnesses, Switching): `New(name, Options)` is the
`agent.Starter` of `claude-code` (`agent/claudecode`) or `opencode`
(`agent/opencode`); `codex` is refused with `ErrNotBuilt` until
`agent/codex` is built, and any other name with `ErrUnknown`. `Names`
lists the harnesses it starts.

**Imports:** `agent` and each harness's package.

**Used by:** a bot, which names its harness only here, by a name from
its configuration; `examples/agentbot`.

**Its rules:**

- It is the one package outside `agent/<harness>` that imports a
  harness's package, as `harness_test.go` checks for the whole module.
- `Options` may be left out whole: no `Launchers` runs each harness's
  own program, and OpenCode's configuration goes under the system's
  temporary folder.
- `harness_test.go` runs one bot's code on every harness `Names` lists,
  its agent played by `internal/agentfake`, and checks each answers
  alike.
