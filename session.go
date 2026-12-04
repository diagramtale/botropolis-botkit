// A session: what a provider may do for one person, and for no other.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
)

// largestHistory is the most messages Session.History reads.
const largestHistory int = 500

// Session acts for one person only: botkit makes it for one account,
// and no call of it takes another account. Its History reads only the
// bot's direct chat with that account; its Send, Ask and CallCapability
// go only to that account.
type Session struct {
	account string
	data    json.RawMessage
	bot     botAccount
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
