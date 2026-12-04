// Reading the bot's direct chat with one person from its own history.

package botropolis

import (
	"bufio"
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

// The message types a chat's history holds that the bot reads; every
// other, such as a call, is passed over. A trace is read only as the
// Guide's own compaction record.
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
	// Skipped is an answer that skipped its question.
	Skipped bool `json:"skipped"`
	// JSON is the JSON sent with it, which the CLI's token budget counts
	// beside its text (Tokens).
	JSON json.RawMessage `json:"json"`
}

// Tokens is what the message counts for in the CLI's token budget
// (freechat crates/core/src/history_queries.rs, tokens): a quarter of the
// bytes of its text and JSON, rounded up, and 8.
func (message HistoryMessage) Tokens() int {
	return (len(message.Text)+len(message.JSON)+3)/4 + 8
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

// History is the latest texts, questions and answers of the profile's
// direct chat with person, oldest first, read from its own copy: at most
// most of them, and only the newest that fit tokens, counted as the CLI
// counts them (`history --type text,question,answer --last --max-tokens`);
// the first that does not fit and every older one are left out. `--last`
// reads from the end, most messages first, then batches twice as large
// while too few match, stopping once it has enough, so what is read and
// printed is bounded, though the CLI still orders the conversation's
// messages to find them.
func (commandLine BotropolisCommandLine) History(callContext context.Context, person string, most int, tokens int) ([]HistoryMessage, error) {
	return commandLine.history(callContext, "history", person, "--type", chatTypes, "--last", strconv.Itoa(most), "--max-tokens", strconv.Itoa(tokens))
}

// Latest are the latest count texts, questions and answers of the
// profile's direct chat with person, oldest first, with no token budget to
// speak of, each decoded in turn from the whole output, which run
// buffers, with no line limit, so a message too long for one line of
// History is read too.
func (commandLine BotropolisCommandLine) Latest(callContext context.Context, person string, count int) ([]HistoryMessage, error) {
	var output []byte
	var err error
	if output, err = commandLine.run(callContext, nil, true, "history", person, "--type", chatTypes, "--last", strconv.Itoa(count), "--max-tokens", strconv.Itoa(noTokenBudget)); err != nil {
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

// RecordTokens is the token budget of reading the latest record: more than
// a record's notes at their largest count (LargestNotes, a quarter of its
// bytes, and 8). Without one, `--last` takes the profile's default budget,
// which a full record exceeds.
const RecordTokens int = 8000

// LatestTraceFrom is the newest trace author wrote in the profile's direct
// chat with person, and whether there is one, read from the chat's end
// (`--last 1`); what `history` gives is checked again to be author's
// trace, not deleted.
func (commandLine BotropolisCommandLine) LatestTraceFrom(callContext context.Context, person string, author string) (HistoryMessage, bool, error) {
	var messages []HistoryMessage
	var err error
	if messages, err = commandLine.history(callContext, "history", person, "--type", MessageTrace, "--from", author, "--last", "1", "--max-tokens", strconv.Itoa(RecordTokens)); err != nil {
		return HistoryMessage{}, false, err
	}
	if len(messages) == 0 || messages[0].From != author || messages[0].Type != MessageTrace || messages[0].Deleted {
		return HistoryMessage{}, false, nil
	}
	return messages[0], true, nil
}

// SendHiddenTrace sends person a hidden trace, its text on standard input:
// kept in both copies of the chat and given to bots, drawn in the apps only
// with Settings → Debug → Show hidden traces on.
func (commandLine BotropolisCommandLine) SendHiddenTrace(callContext context.Context, person string, text string) error {
	var err error
	_, err = commandLine.run(callContext, []byte(text), true, "send", person, "--trace", "-", "--hidden")
	return err
}

// history runs `history` with arguments, its messages a JSON line each.
func (commandLine BotropolisCommandLine) history(callContext context.Context, arguments ...string) ([]HistoryMessage, error) {
	var output []byte
	var err error
	if output, err = commandLine.run(callContext, nil, true, arguments...); err != nil {
		return nil, err
	}
	var messages []HistoryMessage
	var lines *bufio.Scanner = bufio.NewScanner(bytes.NewReader(output))
	lines.Buffer(make([]byte, 64<<10), largestLine)
	for lines.Scan() {
		var line []byte = bytes.TrimSpace(lines.Bytes())
		if len(line) == 0 {
			continue
		}
		var message HistoryMessage
		if err = json.Unmarshal(line, &message); err != nil {
			return nil, errAHistoryLine
		}
		messages = append(messages, message)
	}
	if err = lines.Err(); err != nil {
		return nil, err
	}
	return messages, nil
}
