// The events `botropolis inbox --follow` prints, and keeping `listen` and
// `inbox --follow` running.

package botropolis

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// The event types botkit acts on; every other is marked done and left.
const (
	EventMessage            string = "message"
	EventContactAccepted    string = "contact_accepted"
	EventContactRemoved     string = "contact_removed"
	EventCapabilityResult   string = "capability_result"
	EventCapabilityProgress string = "capability_progress"
	// EventOversized is botkit's own, never the CLI's: an event whose line
	// is past largestLine, read only for its ID and author, so it is
	// passed over rather than holding the inbox (the requester,
	// 2026-12-04: "Skip the unreadable line").
	EventOversized string = "oversized"
)

// InboxEvent is one inbox event, with the fields the bot reads.
type InboxEvent struct {
	// Identifier is the event's place in the profile's record; `done` takes it.
	Identifier int64 `json:"id"`
	// Type names the event.
	Type string `json:"type"`
	// From is the account that sent the message or the result.
	From string `json:"from"`
	// Contact is the account a contact_accepted or contact_removed names.
	Contact string `json:"contact"`
	// Conversation is where a message arrived: the sender's account ID
	// for a direct chat, or a group's ID.
	Conversation string `json:"conversation"`
	// Hash names a message.
	Hash string `json:"hash"`
	// Text is a message's text.
	Text string `json:"text"`
	// MessageType is a message's type, such as text, question or answer.
	MessageType string `json:"message_type"`
	// Request is the call a capability_result answers.
	Request string `json:"request"`
	// Output is a call's result, when it is not an error.
	Output json.RawMessage `json:"output"`
	// Failure is a call's error, as Botropolis wrote it.
	Failure json.RawMessage `json:"error"`
	// Progress is a capability_progress's update.
	Progress json.RawMessage `json:"progress"`
}

// DecodeInboxEvent reads one line `botropolis inbox` printed.
func DecodeInboxEvent(line []byte) (InboxEvent, error) {
	var event InboxEvent
	var err error = json.Unmarshal(line, &event)
	if err != nil {
		return InboxEvent{}, fmt.Errorf("an inbox line that is not an event (%d bytes)", len(line))
	}
	if event.Identifier <= 0 || event.Type == "" {
		return InboxEvent{}, fmt.Errorf("an inbox line with no id or type (%d bytes)", len(line))
	}
	return event, nil
}

// RestartDelay is how long a long-running command that ended waits before
// it is started again, unless RestartingAfter says otherwise.
const RestartDelay time.Duration = 5 * time.Second

// largestLine is the longest inbox line read whole.
const largestLine int = 16 << 20

// oversizedHead is how much of a line past largestLine is kept, to find
// its ID and author: the CLI prints an event's keys in alphabetical
// order, so both come before its text, its JSON or its output.
const oversizedHead int = 64 << 10

// oversizedIdentifier and oversizedAuthor find an oversized line's ID
// and author in its head.
var (
	oversizedIdentifier *regexp.Regexp = regexp.MustCompile(`"id":(\d+)`)
	oversizedAuthor     *regexp.Regexp = regexp.MustCompile(`"from":"([0-9a-f]{40})"`)
)

// readLine reads one line, without its newline: whole when at most
// largestLine, else only its head, the rest read and dropped, oversized
// true. io.EOF once nothing is left.
func readLine(reader *bufio.Reader) ([]byte, bool, error) {
	var line []byte
	var oversized bool
	for {
		var piece []byte
		var err error
		piece, err = reader.ReadSlice('\n')
		if !oversized {
			line = append(line, piece...)
			var length int = len(line)
			if length > 0 && line[length-1] == '\n' {
				length--
			}
			if length > largestLine {
				line = line[:oversizedHead]
				oversized = true
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && (err != io.EOF || (len(line) == 0 && !oversized)) {
			return nil, false, err
		}
		if len(line) > 0 && line[len(line)-1] == '\n' {
			line = line[:len(line)-1]
		}
		return line, oversized, nil
	}
}

// oversizedEvent is the event an oversized line's head names: its ID and
// author; an error when the head names no ID, as nothing can then mark
// it done.
func oversizedEvent(head []byte) (InboxEvent, error) {
	var found [][]byte = oversizedIdentifier.FindSubmatch(head)
	if found == nil {
		return InboxEvent{}, fmt.Errorf("an inbox line past %d bytes, its ID not found", largestLine)
	}
	var identifier int64
	var err error
	if identifier, err = strconv.ParseInt(string(found[1]), 10, 64); err != nil || identifier <= 0 {
		return InboxEvent{}, fmt.Errorf("an inbox line past %d bytes, its ID unreadable", largestLine)
	}
	var event InboxEvent = InboxEvent{Identifier: identifier, Type: EventOversized}
	var author [][]byte = oversizedAuthor.FindSubmatch(head)
	if author != nil {
		event.From = string(author[1])
	}
	return event, nil
}

// KeepOnline runs `listen`, keeping the account online, until
// runningContext ends, starting it again after RestartDelay whenever it
// ends; report hears why.
func (commandLine BotropolisCommandLine) KeepOnline(runningContext context.Context, report func(error)) {
	var runListen func() error = func() error {
		return commandLine.command(runningContext, "listen").Run()
	}
	keepRunning(runningContext, "listen", runListen, commandLine.restartDelay, report)
}

// FollowEvents runs `inbox --follow` until runningContext ends, handing
// each event to handle, and starting it again after RestartDelay whenever
// it ends; report hears why. A line that is not an event ends it too,
// the command stopped and waited for, never skipped: `inbox --follow`
// starts again after the done position, which it cannot have passed, so
// no event is lost to a line misread. A line longer than largestLine is
// handed on as an EventOversized naming its ID and author, so it is
// passed over; one whose head names no ID ends it as a misread line does.
func (commandLine BotropolisCommandLine) FollowEvents(runningContext context.Context, handle func(InboxEvent), report func(error)) {
	var runInbox func() error = func() error {
		var command *exec.Cmd = commandLine.command(runningContext, "inbox", "--follow")
		var output io.ReadCloser
		var err error
		if output, err = command.StdoutPipe(); err != nil {
			return err
		}
		if err = command.Start(); err != nil {
			return err
		}
		var stopFor func(cause error) error = func(cause error) error {
			_ = command.Process.Kill()
			_ = command.Wait()
			return cause
		}
		var reader *bufio.Reader = bufio.NewReaderSize(output, 64<<10)
		for {
			var line []byte
			var oversized bool
			if line, oversized, err = readLine(reader); err == io.EOF {
				return command.Wait()
			} else if err != nil {
				return stopFor(fmt.Errorf("reading the inbox: %w", err))
			}
			var event InboxEvent
			var decodeFailure error
			if oversized {
				event, decodeFailure = oversizedEvent(line)
			} else {
				event, decodeFailure = DecodeInboxEvent(line)
			}
			if decodeFailure != nil {
				return stopFor(decodeFailure)
			}
			handle(event)
		}
	}
	keepRunning(runningContext, "inbox --follow", runInbox, commandLine.restartDelay, report)
}

// keepRunning runs run until runningContext ends, again after delay each
// time it returns.
func keepRunning(runningContext context.Context, name string, run func() error, delay time.Duration, report func(error)) {
	for runningContext.Err() == nil {
		var err error = run()
		if runningContext.Err() != nil {
			return
		}
		report(fmt.Errorf("botropolis %s ended: %v", name, err))
		var timer *time.Timer = time.NewTimer(delay)
		select {
		case <-runningContext.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
