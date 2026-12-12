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
const largestHistory int = 1000

// Session acts for one person only: botkit makes it for one account,
// and no call of it takes another account. Its History reads only the
// bot's direct chat with that account; its Send, Ask and CallCapability
// go only to that account, its ReadMessages, MessageChats and
// DownloadMessageFile read only that account's own messages, with its
// consent, and its Cancel cancels only calls made on that account's app.
type Session struct {
	account string
	data    json.RawMessage
	bot     botAccount
	// self is the bot's own account ID, whose traces are its notes.
	self string
	// calls are the calls made on each person's app not yet answered.
	calls *callBook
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
// direct chat with the person, oldest first, at most 1000; an answer that
// skipped its question is Skipped.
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
		messages = append(messages, Message{Hash: each.Hash, From: each.From, Type: each.Type, Text: each.Text, Options: each.OptionLabels(), Picked: each.Picked, Skipped: each.Skipped})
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
// chat with the person, oldest first, at most 1000, each of type
// MessageNote; botkit's own record of the person's Data is never one,
// nor is a deleted trace.
func (session *Session) Notes(callContext context.Context, last int) ([]Message, error) {
	if last <= 0 {
		return nil, errors.New("botkit: Notes needs a count above 0")
	}
	var read []historyMessage
	var err error
	if read, err = session.latestTraces(callContext, min(last, largestHistory), isNote); err != nil {
		return nil, err
	}
	var notes []Message = make([]Message, 0, len(read))
	var each historyMessage
	for _, each = range read {
		notes = append(notes, Message{Hash: each.Hash, From: each.From, Type: MessageNote, Text: strings.TrimPrefix(each.Text, noteTracePrefix)})
	}
	return notes, nil
}

// Traces are the latest last hidden traces the bot sent in its direct
// chat with the person without botkit, such as those a bot kept there
// before it moved onto botkit, oldest first, at most 1000, each of type
// MessageTrace with its text whole; never a note kept with Note, nor
// botkit's own record of the person's Data, nor a deleted trace, nor one
// with no text, as freechat gives a trace before its text has arrived.
func (session *Session) Traces(callContext context.Context, last int) ([]Message, error) {
	if last <= 0 {
		return nil, errors.New("botkit: Traces needs a count above 0")
	}
	var read []historyMessage
	var err error
	if read, err = session.latestTraces(callContext, min(last, largestHistory), isOwnTrace); err != nil {
		return nil, err
	}
	var traces []Message = make([]Message, 0, len(read))
	var each historyMessage
	for _, each = range read {
		traces = append(traces, Message{Hash: each.Hash, From: each.From, Type: MessageTrace, Text: each.Text})
	}
	return traces, nil
}

// latestTraces are the latest wanted of the bot's traces in its direct
// chat with the person that kept says are wanted, oldest first. Other
// traces may be among the latest, so as many as are wanted may hold
// fewer kept ones: tracesBack reads on until they hold enough.
func (session *Session) latestTraces(callContext context.Context, wanted int, kept func(historyMessage) bool) ([]historyMessage, error) {
	var enough func([]historyMessage) bool = func(read []historyMessage) bool {
		return len(keptOnly(read, kept)) >= wanted
	}
	var read []historyMessage
	var err error
	if read, err = tracesBack(callContext, session.bot, session.account, session.self, wanted, enough); err != nil {
		return nil, err
	}
	var found []historyMessage = keptOnly(read, kept)
	if len(found) > wanted {
		found = found[len(found)-wanted:]
	}
	return found, nil
}

// keptOnly is read's traces that kept says are wanted, in their order.
func keptOnly(read []historyMessage, kept func(historyMessage) bool) []historyMessage {
	var found []historyMessage
	var each historyMessage
	for _, each = range read {
		if kept(each) {
			found = append(found, each)
		}
	}
	return found
}

// isNote is whether trace is a note kept with Note: not deleted, and
// starting with the notes' prefix, which a trace whose text has not
// arrived does not. freechat clears a deleted trace's text, so its
// prefix is gone too; !Deleted keeps a deleted note out without
// relying on that, should the service ever give the text.
func isNote(trace historyMessage) bool {
	return !trace.Deleted && strings.HasPrefix(trace.Text, noteTracePrefix)
}

// isOwnTrace is whether trace is one the bot sent without botkit: not
// deleted; with text, as one whose text has not arrived has none to
// read; and neither a note nor botkit's record of the person's data.
// freechat clears a deleted trace's text, so the text check alone
// leaves it out there; !Deleted leaves it out without relying on that,
// should the service ever give the text. Notes is kept to the same.
func isOwnTrace(trace historyMessage) bool {
	return !trace.Deleted && trace.Text != "" && !isNote(trace) && !strings.HasPrefix(trace.Text, dataTracePrefix)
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
// Messages, or events of a handler registered for their types. Cancel
// takes it until its result has come, among the person's latest 64
// unanswered calls, while the bot is not restarted and the person has
// not removed it.
func (session *Session) CallCapability(callContext context.Context, capability string, arguments json.RawMessage) (string, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	var request string
	var err error
	if request, err = session.bot.CallCapability(callContext, session.account, capability, arguments); err != nil {
		return "", err
	}
	session.calls.made(session.account, request)
	return request, nil
}

// errNotThisPersonsCall is a Cancel of a request that is not an
// unanswered call made on the session's person's app.
var errNotThisPersonsCall error = errors.New("botkit: no unanswered call of this person's has this request")

// Cancel cancels request, a call made with CallCapability on the
// person's app whose result has not yet come, such as one they have not
// allowed in time: the app takes its prompt away. Refused, with nothing
// cancelled: a request never made, or made for another person; one
// already answered or cancelled, or being cancelled; one older than the
// person's latest 64 unanswered calls; any of a person who removed the
// bot; and one made before the bot was restarted, as calls are kept in
// memory only. A cancel that fails may be tried again.
func (session *Session) Cancel(callContext context.Context, request string) error {
	if !session.calls.claim(session.account, request) {
		return errNotThisPersonsCall
	}
	var err error
	if err = session.bot.Cancel(callContext, request); err != nil {
		session.calls.release(session.account, request)
		return err
	}
	session.calls.cancelled(session.account, request)
	return nil
}
