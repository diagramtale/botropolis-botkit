# internal/

botkit's own packages, which a provider's code cannot import: only the
root package, `botkit`, is botkit's API. Each imports only those above it
in this list, as `structure_test.go` checks.

| Package        | Responsibility                                                                                                                |
|----------------|-------------------------------------------------------------------------------------------------------------------------------|
| `botropolis`   | running the `botropolis` CLI as the bot's profile, and the gate's commands                                                    |
| `limits`       | the caps in memory: people let in an hour, challenges and messages a minute                                                   |
| `providerdata` | the bot provider data cache's seal: a person's data sealed into the pass, opened when their app hands it back                 |
| `inbox`        | the done position: moved past an event only once it and every one before it is handled                                        |
| `session`      | one session per account: its queue, one batch at a time, unloaded when quiet, the most loaded, dropped when the person goes   |
| `gate`         | the gate's HTTPS requests: a challenge naming the pages, an answer checked, then the provider's Validator, then the admission |

Rules:

1. Nothing logs or quotes what a person wrote: only account IDs and
   outcomes.
2. Nothing writes a file of its own. A person's data is kept in their
   chat with the bot, as a hidden trace, by Botropolis.
3. Every word of a person's, and of the bot's answers, goes to the CLI on
   standard input, never in its arguments.
