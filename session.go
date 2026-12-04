// A session: what a provider may do for one person, and for no other.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// largestHistory is the most messages Session.History reads, and the
// most notes Session.Notes reads.
const largestHistory int = 500

// Session acts for one person only: botkit makes it for one account,
// and no call of it takes another account. Its History reads only the
// bot's direct chat with that account; its Send, Ask and CallCapability
// go only to that account.
type Session struct {
	account string
	data    json.RawMessage
	bot     botAccount
	// self is the bot's own account ID, whose traces are its notes.
	self string
}

// Account is the person's account ID.
func (session *Session) Account() string {
	return session.account
}

// Data is what Validate returned for the person when they were let in,
// or nil.
func (session *Session) Data() json.RawMessage {
	return append(json.RawMessage(nil), session.data...)
}

// Send sends the person a text message.
func (session *Session) Send(callContext context.Context, text string) error {
	return session.bot.Send(callContext, session.account, text)
}

// Ask sends the person a question message with options as its buttons;
// their answer comes as a Message of type MessageAnswer.
func (session *Session) Ask(callContext context.Context, text string, options []string) error {
	return session.bot.Ask(callContext, session.account, text, options)
}

// History is the latest last texts, questions and answers of the bot's
// direct chat with the person, oldest first, at most 500.
func (session *Session) History(callContext context.Context, last int) ([]Message, error) {
	if last <= 0 {
		return nil, errors.New("botkit: History needs a count above 0")
	}
	var read []historyMessage
	var err error
	if read, err = session.bot.Latest(callContext, session.account, min(last, largestHistory)); err != nil {
		return nil, err
	}
	var messages []Message = make([]Message, 0, len(read))
	var each historyMessage
	for _, each = range read {
		if each.Deleted {
			continue
		}
		messages = append(messages, Message{Hash: each.Hash, From: each.From, Type: each.Type, Text: each.Text, Options: each.OptionLabels(), Picked: each.Picked})
	}
	return messages, nil
}

// Note keeps text in the bot's direct chat with the person, hidden from
// them: the bot's own memory, kept on the bot's and the person's devices,
// end to end encrypted, never on a server, drawn in the apps only with
// Show hidden traces on, and deleted with the chat.
func (session *Session) Note(callContext context.Context, text string) error {
	if text == "" {
		return errors.New("botkit: Note needs text")
	}
	return session.bot.SendHiddenTrace(callContext, session.account, noteTracePrefix+text)
}

// Notes are the latest last notes the bot kept with Note in its direct
// chat with the person, oldest first, at most 500, each of type
// MessageNote; botkit's own record of the person's Data is never one.
func (session *Session) Notes(callContext context.Context, last int) ([]Message, error) {
	if last <= 0 {
		return nil, errors.New("botkit: Notes needs a count above 0")
	}
	var wanted int = min(last, largestHistory)
	var noteCount func([]historyMessage) int = func(read []historyMessage) int {
		var count int
		var each historyMessage
		for _, each = range read {
			if isNote(each) {
				count++
			}
		}
		return count
	}
	var enough func([]historyMessage) bool = func(read []historyMessage) bool {
		return noteCount(read) >= wanted
	}
	var read []historyMessage
	var err error
	// botkit's own records of the person's data may be among the latest
	// traces, so as many as are wanted may hold fewer notes: tracesBack
	// reads on until they hold enough
	if read, err = tracesBack(callContext, session.bot, session.account, session.self, wanted, enough); err != nil {
		return nil, err
	}
	var notes []Message = make([]Message, 0, wanted)
	var each historyMessage
	for _, each = range read {
		if isNote(each) {
			notes = append(notes, Message{Hash: each.Hash, From: each.From, Type: MessageNote, Text: strings.TrimPrefix(each.Text, noteTracePrefix)})
		}
	}
	if len(notes) > wanted {
		notes = notes[len(notes)-wanted:]
	}
	return notes, nil
}

// isNote is whether trace is a note kept with Note; a deleted one is not,
// as freechat clears a deleted message's text.
func isNote(trace historyMessage) bool {
	return strings.HasPrefix(trace.Text, noteTracePrefix)
}

// tracesBack reads the bot's traces in its direct chat with person from
// the newest back: count of them, then four times as many each time,
// until enough says what was read is enough or the chat holds no more.
// What it gives is oldest first, deleted ones among them.
func tracesBack(callContext context.Context, bot botAccount, person string, self string, count int, enough func([]historyMessage) bool) ([]historyMessage, error) {
	for {
		var read []historyMessage
		var err error
		if read, err = bot.TracesFrom(callContext, person, self, count); err != nil {
			return nil, err
		}
		if len(read) < count || enough(read) {
			return read, nil
		}
		count *= 4
	}
}

// CallCapability calls one of the person's app's capabilities, with
// arguments, a JSON object, in the bot's direct chat with them; the
// call's request ID, under which its progress and result come as
// Messages.
func (session *Session) CallCapability(callContext context.Context, capability string, arguments json.RawMessage) (string, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	return session.bot.CallCapability(callContext, session.account, capability, arguments)
}
