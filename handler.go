// What a provider implements, and what it is given.

package botkit

import (
	"context"
	"encoding/json"
)

// Handler is a provider's own logic: botkit calls it for gating,
// provisioning, each person's messages and termination
// (docs/botkit-design.md §3, Account isolation).
type Handler interface {
	// Validate judges what the provider's pages gathered, signed by the
	// account: whether to let the person in, and the data to keep beside
	// them. It is called only once botkit's own check has passed, and only
	// when Config.LandingPage is set. An error lets no one in: the gate
	// answers 503, which the app shows as an error.
	Validate(callContext context.Context, account string, gathered json.RawMessage) (Verdict, error)
	// Admitted is called once a person let in has added the bot: greet
	// them.
	Admitted(callContext context.Context, session *Session) error
	// Messages is what the person wrote, in order; what arrived while
	// their last call ran comes together.
	Messages(callContext context.Context, session *Session, messages []Message) error
	// Removed is called once the person has removed the bot, or the
	// provider called Kit.Remove: delete the provider's own account for
	// them. An error, or a restart before it returns, has it called
	// again, so it must be safe to repeat.
	Removed(callContext context.Context, account string) error
}

// Verdict is Validate's judgement.
type Verdict struct {
	// Pass lets the person in.
	Pass bool
	// Data is kept beside the person, given back as Session.Data; at most
	// LargestData bytes of JSON, or none.
	Data json.RawMessage
}

// LargestData is the most a Verdict's Data holds, in bytes: sealed, it
// fits the app's 8 KB bot provider data cache, unless much of it is
// quotes and backslashes, which sealing writes twice; Data that would not
// fit once sealed is refused as one over LargestData is.
const LargestData int = 7 * 1024

// The message types a Message may have.
const (
	// MessageText is a text message.
	MessageText string = "text"
	// MessageQuestion is a question message.
	MessageQuestion string = "question"
	// MessageAnswer is an answer to a question message.
	MessageAnswer string = "answer"
	// MessageCapabilityResult is the result of a call made with
	// Session.CallCapability.
	MessageCapabilityResult string = "capability_result"
	// MessageCapabilityProgress is a progress update of such a call.
	MessageCapabilityProgress string = "capability_progress"
	// MessageNote is a note the bot kept with Session.Note, read by
	// Session.Notes.
	MessageNote string = "note"
	// MessageTrace is a hidden trace: one the bot sent without botkit,
	// as Session.Traces reads it, or one the person sent, as Messages
	// gets it, but for the app's provider data, which botkit keeps.
	MessageTrace string = "trace"
)

// Message is one thing in the person's direct chat with the bot: what
// they wrote, a result of a call made on their app, what History reads,
// a note the bot kept, as Notes reads it, or a trace it sent without
// botkit, as Traces reads it.
type Message struct {
	// Hash names the message; empty for a capability's result.
	Hash string
	// From is the author's account ID: the person, or, read from the
	// history, the bot.
	From string
	// Type is one of the Message types above, or another the app sent.
	Type string
	// Text is the message's text.
	Text string
	// Options are a question's options' labels, read from the history.
	Options []string
	// Picked are the labels an answer picked, read from the history.
	Picked []string
	// Skipped is an answer that skipped its question rather than pick or
	// say anything, read from the history.
	Skipped bool
	// Request is the call a capability's result or progress belongs to.
	Request string
	// Output is a capability's result, or its progress.
	Output json.RawMessage
	// Failure is a capability's error, as Botropolis wrote it.
	Failure json.RawMessage
}
