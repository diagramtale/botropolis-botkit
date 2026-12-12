// Reading the person's own messages, in all their 1:1 chats and groups,
// with their consent: the Messages capabilities (freechat's
// docs/read-messages-design.md), called device to device for the
// session's person alone.

package botkit

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// The Messages capabilities, as freechat names them.
const (
	messagesChats    string = "messages_chats"
	messagesRead     string = "messages_read"
	messagesDownload string = "messages_download"
)

// MessagesRefused is a read of the person's messages refused, by its
// code: "denied" (they denied it or revoked the bot, or the bot is not
// their bot contact), "invalid" (a filter breaks a rule of history's),
// "offline" (no device of theirs that answers is connected), "timed_out"
// (no answer within 2 minutes, a prompt left unanswered included),
// "file_missing", "too_large", "not_allowed", "busy", "bad_secret",
// "failed" or "not_listening" (the bot's own listen is not running).
type MessagesRefused = botropolis.MessagesRefused

// MessageQuery filters a read of the person's messages, as the bot's own
// history filters its chats; each left at its zero value filters nothing.
// With no Limit, Last nor MaxTokens, at most 200 messages come; Limit is
// at most 1000.
type MessageQuery struct {
	// Conversation is one chat: a contact's account ID or a group's ID;
	// every chat when empty.
	Conversation string `json:"conversation,omitempty"`
	// Thread is a message's hash: its whole thread.
	Thread string `json:"thread,omitempty"`
	// From is one author's account ID.
	From string `json:"from,omitempty"`
	// Types are message types, such as "text" and "media".
	Types []string `json:"types,omitempty"`
	// MentionsMe keeps the messages mentioning the person.
	MentionsMe bool `json:"mentions_me,omitempty"`
	// Since and Until are times in milliseconds since 1970.
	Since int64 `json:"since,omitempty"`
	Until int64 `json:"until,omitempty"`
	// JSON are a JSON message's fields: each a path and its value.
	JSON [][2]string `json:"json,omitempty"`
	// Search is full-text search words.
	Search string `json:"search,omitempty"`
	// Newest sorts the newest first.
	Newest bool `json:"newest,omitempty"`
	// Limit and Last are how many: the first so many, or the last.
	Limit int `json:"limit,omitempty"`
	Last  int `json:"last,omitempty"`
	// SinceMyReply keeps everything since the person's own last message.
	SinceMyReply bool `json:"since_my_reply,omitempty"`
	// MaxTokens keeps the newest that fit this budget.
	MaxTokens int `json:"max_tokens,omitempty"`
}

// ReadMessage is one of the person's messages, as a read gives it.
type ReadMessage struct {
	// Conversation is its chat: a contact's account ID or a group's ID.
	Conversation string `json:"conversation"`
	// Hash names it.
	Hash string `json:"hash"`
	// From is its author's account ID.
	From string `json:"from"`
	// At is when it was written, in milliseconds since 1970.
	At int64 `json:"at"`
	// Type is its message type.
	Type string `json:"type"`
	// Text is its text, if it has one.
	Text string `json:"text"`
	// Whole is the message as freechat's history prints it, every field
	// of it, its files' SHA-256s among them.
	Whole json.RawMessage `json:"-"`
}

// MessagesRead is what a read found: its messages, and whether more
// matched than came.
type MessagesRead struct {
	Messages []ReadMessage
	More     bool
}

// MessageChat is one of the person's chats.
type MessageChat struct {
	// Conversation is a contact's account ID or a group's ID.
	Conversation string `json:"conversation"`
	// Kind is "direct" or "group".
	Kind string `json:"kind"`
	// Name is the contact's or the group's name.
	Name string `json:"name"`
	// Members are the chat's other members' account IDs.
	Members []string `json:"members"`
	// LastAt is its last message's time, in milliseconds since 1970.
	LastAt int64 `json:"last_at"`
}

// MessageFile is a file of the person's messages, downloaded to the bot's
// machine.
type MessageFile struct {
	// Path is where it is kept.
	Path string `json:"path"`
	// SHA256 is its SHA-256, hex, checked as it came.
	SHA256 string `json:"sha256"`
	// Size is its size in bytes.
	Size int64 `json:"size"`
	// Name is its file name.
	Name string `json:"name"`
	// Type is its MIME type.
	Type string `json:"type"`
}

// ReadMessages reads the person's messages, in every 1:1 and group of
// theirs, filtered by query. The bot must be their bot contact; its
// first read asks them Allow or Deny on each of their devices, and Allow
// keeps it allowed until they revoke it. A refusal is a MessagesRefused.
func (session *Session) ReadMessages(callContext context.Context, query MessageQuery) (MessagesRead, error) {
	var arguments []byte
	var err error
	if arguments, err = json.Marshal(query); err != nil {
		return MessagesRead{}, err
	}
	var result json.RawMessage
	if result, err = session.bot.CallMessages(callContext, session.account, messagesRead, arguments); err != nil {
		return MessagesRead{}, err
	}
	var answer struct {
		Messages []json.RawMessage `json:"messages"`
		More     bool              `json:"more"`
	}
	if err = json.Unmarshal(result, &answer); err != nil {
		return MessagesRead{}, errors.New("botkit: a read's answer is not its JSON")
	}
	var read MessagesRead = MessagesRead{Messages: make([]ReadMessage, 0, len(answer.Messages)), More: answer.More}
	var whole json.RawMessage
	for _, whole = range answer.Messages {
		var message ReadMessage
		if err = json.Unmarshal(whole, &message); err != nil {
			return MessagesRead{}, errors.New("botkit: a message read is not its JSON")
		}
		message.Whole = whole
		read.Messages = append(read.Messages, message)
	}
	return read, nil
}

// MessageChats lists the person's 1:1 chats and groups, to name one in a
// MessageQuery. Asked and refused as ReadMessages is.
func (session *Session) MessageChats(callContext context.Context) ([]MessageChat, error) {
	var result json.RawMessage
	var err error
	if result, err = session.bot.CallMessages(callContext, session.account, messagesChats, json.RawMessage(`{}`)); err != nil {
		return nil, err
	}
	var answer struct {
		Chats []MessageChat `json:"chats"`
	}
	if err = json.Unmarshal(result, &answer); err != nil {
		return nil, errors.New("botkit: a chats' answer is not its JSON")
	}
	return answer.Chats, nil
}

// DownloadMessageFile downloads a file of the person's message, message
// in conversation, to the bot's machine; file, its SHA-256, names one of
// a message holding several, else empty. Asked and refused as
// ReadMessages is.
func (session *Session) DownloadMessageFile(callContext context.Context, conversation string, message string, file string) (MessageFile, error) {
	if conversation == "" || message == "" {
		return MessageFile{}, errors.New("botkit: DownloadMessageFile needs the conversation and the message")
	}
	var asked struct {
		Conversation string `json:"conversation"`
		Message      string `json:"message"`
		File         string `json:"file,omitempty"`
	}
	asked.Conversation, asked.Message, asked.File = conversation, message, file
	var arguments []byte
	var err error
	if arguments, err = json.Marshal(asked); err != nil {
		return MessageFile{}, err
	}
	var result json.RawMessage
	if result, err = session.bot.CallMessages(callContext, session.account, messagesDownload, arguments); err != nil {
		return MessageFile{}, err
	}
	var downloaded MessageFile
	if err = json.Unmarshal(result, &downloaded); err != nil {
		return MessageFile{}, errors.New("botkit: a download's answer is not its JSON")
	}
	return downloaded, nil
}
