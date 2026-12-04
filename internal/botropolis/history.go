// Reading the bot's direct chat with one person from its own history.

package botropolis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
)

// errAHistoryLine is a line `history` printed that is not a message; it
// is not quoted, as it holds a person's words.
var errAHistoryLine error = errors.New("botropolis history printed a line that is not a message")

// The message types a chat's history holds that botkit reads; every
// other, such as a call, is passed over. A trace is read only as the
// bot's own: botkit's record of a person's data (FirstTraceFrom) and the
// provider's notes (TracesFrom).
const (
	MessageText     string = "text"
	MessageQuestion string = "question"
	MessageAnswer   string = "answer"
	MessageTrace    string = "trace"
)

// HistoryMessage is one message of a chat's history, with the fields the
// bot reads (freechat crates/core/src/conversations.rs, HistoryItem).
type HistoryMessage struct {
	// Hash names the message.
	Hash string `json:"hash"`
	// From is the author's account ID.
	From string `json:"from"`
	// Type is the message's type.
	Type string `json:"type"`
	// Text is its text, as last edited; empty once deleted.
	Text string `json:"text"`
	// Deleted is whether its author deleted it.
	Deleted bool `json:"deleted"`
	// Options are a question's options, each a label or an object with one.
	Options []json.RawMessage `json:"options"`
	// Picked are the labels of the options an answer picked, read from the
	// question.
	Picked []string `json:"picked"`
}

// OptionLabels are a question's options' labels, in order.
func (message HistoryMessage) OptionLabels() []string {
	var labels []string
	var option json.RawMessage
	for _, option = range message.Options {
		var label string
		if json.Unmarshal(option, &label) == nil {
			labels = append(labels, label)
			continue
		}
		var labelled struct {
			Label string `json:"label"`
		}
		if json.Unmarshal(option, &labelled) == nil && labelled.Label != "" {
			labels = append(labels, labelled.Label)
		}
	}
	return labels
}

// Latest are the latest count texts, questions and answers of the
// profile's direct chat with person, oldest first, with no token budget to
// speak of (the CLI's default budget would leave some out).
func (commandLine BotropolisCommandLine) Latest(callContext context.Context, person string, count int) ([]HistoryMessage, error) {
	return commandLine.history(callContext, "history", person, "--type", chatTypes, "--last", strconv.Itoa(count), "--max-tokens", strconv.Itoa(noTokenBudget))
}

// history runs `history` with arguments, each message decoded in turn
// from the whole output, which run buffers, with no line limit, so a
// message of any length is read.
func (commandLine BotropolisCommandLine) history(callContext context.Context, arguments ...string) ([]HistoryMessage, error) {
	var output []byte
	var err error
	if output, err = commandLine.run(callContext, nil, true, arguments...); err != nil {
		return nil, err
	}
	var messages []HistoryMessage
	var decoder *json.Decoder = json.NewDecoder(bytes.NewReader(output))
	for {
		var message HistoryMessage
		if err = decoder.Decode(&message); err == io.EOF {
			return messages, nil
		}
		if err != nil {
			return nil, errAHistoryLine
		}
		messages = append(messages, message)
	}
}

// chatTypes are the message types a turn reads, as `--type` takes them.
const chatTypes string = MessageText + "," + MessageQuestion + "," + MessageAnswer

// noTokenBudget is a token budget no chat reaches.
const noTokenBudget int = 1 << 40

// FirstTraceFrom is the oldest trace author wrote in the profile's direct
// chat with person, and whether there is one (`--limit 1`, oldest
// first); what `history` gives is checked again to be author's trace,
// not deleted.
func (commandLine BotropolisCommandLine) FirstTraceFrom(callContext context.Context, person string, author string) (HistoryMessage, bool, error) {
	var messages []HistoryMessage
	var err error
	if messages, err = commandLine.history(callContext, "history", person, "--type", MessageTrace, "--from", author, "--limit", "1", "--max-tokens", strconv.Itoa(noTokenBudget)); err != nil {
		return HistoryMessage{}, false, err
	}
	if len(messages) == 0 || messages[0].From != author || messages[0].Type != MessageTrace || messages[0].Deleted {
		return HistoryMessage{}, false, nil
	}
	return messages[0], true, nil
}

// TracesFrom are the latest count traces author wrote in the profile's
// direct chat with person, oldest first; what `history` gives is checked
// again, each one not author's trace, or deleted, left out.
func (commandLine BotropolisCommandLine) TracesFrom(callContext context.Context, person string, author string, count int) ([]HistoryMessage, error) {
	var messages []HistoryMessage
	var err error
	if messages, err = commandLine.history(callContext, "history", person, "--type", MessageTrace, "--from", author, "--last", strconv.Itoa(count), "--max-tokens", strconv.Itoa(noTokenBudget)); err != nil {
		return nil, err
	}
	var traces []HistoryMessage
	var each HistoryMessage
	for _, each = range messages {
		if each.From == author && each.Type == MessageTrace && !each.Deleted {
			traces = append(traces, each)
		}
	}
	return traces, nil
}

// SendHiddenTrace sends person a hidden trace, its text on standard input:
// kept in both copies of the chat and given to bots, drawn in the apps only
// with Settings → Debug → Show hidden traces on.
func (commandLine BotropolisCommandLine) SendHiddenTrace(callContext context.Context, person string, text string) error {
	var err error
	_, err = commandLine.run(callContext, []byte(text), true, "send", person, "--trace", "-", "--hidden")
	return err
}
