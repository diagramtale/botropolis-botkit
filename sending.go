// Acting in the person's own chats as them, with their consent: the
// Sending capabilities (freechat's docs/send-messages-design.md), called
// device to device for the session's person alone. What is sent is the
// person's message, with nothing showing a bot sent it.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
)

// The Sending capabilities, as freechat names them.
const (
	messagesSend   string = "messages_send"
	messagesEdit   string = "messages_edit"
	messagesDelete string = "messages_delete"
	messagesReact  string = "messages_react"
)

// MessageAs is a message sent as the person, in one of their chats. With
// File, Text is its caption; with Options, a question; with Steps, a
// progress titled Text; with Template, a customised message drawing JSON
// as its data, Text its fallback; with ContactCard, a contact card.
type MessageAs struct {
	// Conversation is the chat: a contact's account ID or a group's ID,
	// as MessageChats gives it.
	Conversation string `json:"conversation"`
	// Text is its text, mentioning someone as @ and their account ID.
	Text string `json:"text,omitempty"`
	// Thread is the hash of the message it replies to in a thread.
	Thread string `json:"thread,omitempty"`
	// JSON is a JSON message.
	JSON json.RawMessage `json:"json,omitempty"`
	// Options are a question's options' labels; Multiple lets several
	// be picked.
	Options  []string `json:"options,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
	// Steps are a progress's steps; Status its status line.
	Steps  []ProgressStepAs `json:"steps,omitempty"`
	Status string           `json:"status,omitempty"`
	// Template is a customised message's template source; People and
	// Service its people and service.
	Template string          `json:"template,omitempty"`
	People   json.RawMessage `json:"people,omitempty"`
	Service  string          `json:"service,omitempty"`
	// ContactCard is a contact's link, sent as a card with Name and Note.
	ContactCard string `json:"contact_card,omitempty"`
	Name        string `json:"name,omitempty"`
	Note        string `json:"note,omitempty"`
	// File is a file on the bot's machine, made absolute; the person's
	// device fetches it from the bot's listen.
	File string `json:"file,omitempty"`
	// Voice marks File a voice message; Duration is its length in
	// milliseconds.
	Voice    bool  `json:"voice,omitempty"`
	Duration int64 `json:"duration,omitempty"`
	// Width and Height are an image's or video's size.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

// ProgressStepAs is one step of a progress sent or edited as the person.
type ProgressStepAs struct {
	// Label names it.
	Label string `json:"label"`
	// State is "todo", "running", "done" or "failed".
	State string `json:"state"`
}

// MessageEditAs is what an edit of the person's message changes: Text;
// a progress's Steps, with Status; or a customised message's JSON,
// Template, People and Service, or NoCustom to leave it its text.
type MessageEditAs struct {
	// Conversation and Message name the message, as ReadMessages gives
	// them.
	Conversation string `json:"conversation"`
	Message      string `json:"message"`
	// Text is its new text.
	Text   string           `json:"text,omitempty"`
	Steps  []ProgressStepAs `json:"steps,omitempty"`
	Status string           `json:"status,omitempty"`
	// JSON is a customised message's new data.
	JSON     json.RawMessage `json:"json,omitempty"`
	Template string          `json:"template,omitempty"`
	People   json.RawMessage `json:"people,omitempty"`
	Service  string          `json:"service,omitempty"`
	NoCustom bool            `json:"no_custom,omitempty"`
}

// SendMessageAs sends message as the person, from their own account, and
// returns its hash. The bot must be their bot contact; its first send asks
// them Allow or Deny on each of their devices, apart from reading, and
// Allow keeps it allowed until they revoke it. At most 30 a minute and
// 500 an hour. A refusal is a MessagesRefused, also "not_found",
// "too_large" or "rate_limited"; "failed" may have been sent: read before
// sending again.
func (session *Session) SendMessageAs(callContext context.Context, message MessageAs) (string, error) {
	if message.Conversation == "" {
		return "", errors.New("botkit: SendMessageAs needs the conversation")
	}
	if message.File != "" {
		var absolute string
		var err error
		if absolute, err = filepath.Abs(message.File); err != nil {
			return "", err
		}
		message.File = absolute
	}
	var result json.RawMessage
	var err error
	if result, err = session.callSending(callContext, messagesSend, message); err != nil {
		return "", err
	}
	var answer struct {
		Hash string `json:"hash"`
	}
	if err = json.Unmarshal(result, &answer); err != nil || answer.Hash == "" {
		return "", errors.New("botkit: a send's answer is not its JSON")
	}
	return answer.Hash, nil
}

// EditMessageAs edits the person's message as edit says. Asked and
// refused as SendMessageAs is; "not_yours" for a message they cannot
// edit.
func (session *Session) EditMessageAs(callContext context.Context, edit MessageEditAs) error {
	if edit.Conversation == "" || edit.Message == "" {
		return errors.New("botkit: EditMessageAs needs the conversation and the message")
	}
	var err error
	_, err = session.callSending(callContext, messagesEdit, edit)
	return err
}

// DeleteMessageAs deletes the person's message, message in conversation,
// for everyone. Asked and refused as SendMessageAs is; "not_yours" for a
// message they cannot delete.
func (session *Session) DeleteMessageAs(callContext context.Context, conversation string, message string) error {
	if conversation == "" || message == "" {
		return errors.New("botkit: DeleteMessageAs needs the conversation and the message")
	}
	var asked struct {
		Conversation string `json:"conversation"`
		Message      string `json:"message"`
	}
	asked.Conversation, asked.Message = conversation, message
	var err error
	_, err = session.callSending(callContext, messagesDelete, asked)
	return err
}

// ReactAs sets the person's reaction emoji to message in conversation, or
// takes it off when off. Asked and refused as SendMessageAs is.
func (session *Session) ReactAs(callContext context.Context, conversation string, message string, emoji string, off bool) error {
	if conversation == "" || message == "" || emoji == "" {
		return errors.New("botkit: ReactAs needs the conversation, the message and the emoji")
	}
	var asked struct {
		Conversation string `json:"conversation"`
		Message      string `json:"message"`
		Emoji        string `json:"emoji"`
		Off          bool   `json:"off,omitempty"`
	}
	asked.Conversation, asked.Message, asked.Emoji, asked.Off = conversation, message, emoji, off
	var err error
	_, err = session.callSending(callContext, messagesReact, asked)
	return err
}

// callSending calls capability on the session's person, asked its
// arguments, and returns its result.
func (session *Session) callSending(callContext context.Context, capability string, asked any) (json.RawMessage, error) {
	var arguments []byte
	var err error
	if arguments, err = json.Marshal(asked); err != nil {
		return nil, err
	}
	return session.bot.CallMessages(callContext, session.account, capability, arguments)
}
