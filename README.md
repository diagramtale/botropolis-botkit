# botkit

The Go SDK for third-party Botropolis bots. botkit holds the workflow every
bot provider needs, so a provider writes only its own logic:

- **Gating**: a sealed challenge, proof of work and App Attest, checked by
  the `botropolis` CLI. If the provider has pages, it also calls the
  provider's `Validate` on what they gathered. A person passes only if
  both are valid.
- **Provisioning**: botkit keeps the bot's account online and puts a
  person who passed on its allowlist. Once they add the bot, it calls
  `Admitted` with the `Data` that `Validate` returned. The pass also
  carries that `Data`, sealed, as the bot provider data cache: the app
  hands it back right after adding the bot, so a restart in between loses
  nothing.
- **Account isolation**: each person's messages go to `Messages` in a
  `Session` of their own. A session reaches only that person's account.
- **Termination**: when a person removes the bot, or the provider calls
  `Kit.Remove`, botkit stops their session and removes the contact and
  the allowlist entry. Then it calls `Removed`, retrying until it
  succeeds.

The decisions, the design and the acceptance criteria are in
[`docs/botkit-design.md`](docs/botkit-design.md), and the parts are in
[`docs/architecture.md`](docs/architecture.md). How a person reaches a
bot, the API, and two worked examples (questions and Google sign-in as
pages) are in [`docs/bot-developer-guide.html`](docs/bot-developer-guide.html).

## Use

```go
kit, err := botkit.New(botkit.Config{
    Profile:     "my-bot",                    // the bot's Botropolis profile
    CLI:         "/usr/local/bin/botropolis",
    Password:    password,                    // opens the profile's keys
    Gate:        "https://example.com/gate",  // where GateHandler is served
    SealKey:     sealKey,                     // 64 hex digits, secret
    LandingPage: "https://example.com/start", // "" for no pages of its own
}, myHandler)

http.Handle("/gate/", http.StripPrefix("/gate", kit.GateHandler()))
go kit.Run(ctx)

// When the provider closes a person's account itself:
err = kit.Remove(ctx, account)
```

`Kit.ChangePassword` and `Kit.RotateSealKey` change the secrets while the
bot runs, with no interruption, and `Config.PreviousSealKey` keeps a
retired seal key accepted for an hour after a restart
([`docs/bot-developer-guide.html`](docs/bot-developer-guide.html), *Your
secrets*). `Config.PassKey` and `Config.PassKeyIdentifier`, optional, sign each
pass and add the bot's acceptance of the person to it, so their app adds
the bot at once
([`docs/botkit-design.md`](docs/botkit-design.md) §A pass signed by the
provider's key).

`myHandler` implements `botkit.Handler`: `Validate`, `Admitted`,
`Messages` and `Removed`. `Config.Events` and `Kit.Handle` register a
handler by event type, such as a capability's result, run as each
arrives, beside `Messages`
([`docs/bot-developer-guide.html`](docs/bot-developer-guide.html), *Event
handlers by type*). `Session.Capabilities`, `Session.ToolDefinitions` and
`Kit.OnCapabilitiesChanged` read the person's capabilities, their
capability bundles' commands as tools a bot hands its model
([`docs/botkit-design.md`](docs/botkit-design.md) §Capabilities and tool
definitions). [`examples/echo`](examples/echo/main.go) is a
whole bot.

A bot whose mind is an AI coding agent starts its sessions through
`agent/harness`, naming Claude Code, OpenCode or Codex by a name in its
configuration, and drives them through the `agent` contract, so
switching agents changes its configuration, not its code
([`docs/botkit-design.md`](docs/botkit-design.md) §Agent harnesses):

```go
var starter agent.Starter
starter, err = harness.New(configuration.Harness, harness.Options{}) // "claude-code", "opencode" or "codex"
var session agent.Session
session, err = starter.Start(agent.SessionRequest{WorkingFolder: personFolder, Instructions: "You are …", LockedDown: true})
var turn agent.Turn
turn, err = session.Ask(person, text, nil)
```

[`examples/agentbot`](examples/agentbot/main.go) is such a bot, one
session per person in a folder of their own. For a Codex relaunch, see
[resuming a specific thread](agent/codex/README.md#resuming-a-specific-thread).

botkit needs a `botropolis` CLI whose `gate challenge` takes `--pages`
and whose `gate check` prints what the pages gathered (freechat's
`docs/human-gate-design.md` §8, The provider's pages).

## Check

You need Go 1.26.4.

```sh
make check   # build, format check, go vet, every test with -race
```

`make check` also runs `structure_test.go`, which fails on:

- a Go file that doesn't begin with its docstring
- an exported item without a docstring
- a variable without its type
- a name that is a single letter or an abbreviation
- an internal package that imports one not above it in
  [`internal/README.md`](internal/README.md)
- a closure longer than one line used where it is written, not named
