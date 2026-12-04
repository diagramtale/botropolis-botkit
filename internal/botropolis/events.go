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
	"time"
)

// The event types botkit acts on; every other is marked done and left.
const (
	EventMessage            string = "message"
	EventContactAccepted    string = "contact_accepted"
	EventContactRemoved     string = "contact_removed"
	EventCapabilityResult   string = "capability_result"
	EventCapabilityProgress string = "capability_progress"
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

// largestLine is the longest inbox line read.
const largestLine int = 16 << 20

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
// it ends; report hears why. A line that is not an event, or one longer
// than largestLine, ends it too, the command stopped and waited for,
// never skipped: `inbox --follow` starts again after the done position,
// which it cannot have passed, so no event is lost to a line misread; a
// line too long is reported each time it is met.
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
		var lines *bufio.Scanner = bufio.NewScanner(output)
		lines.Buffer(make([]byte, 64<<10), largestLine)
		for lines.Scan() {
			var event InboxEvent
			var decodeFailure error
			if event, decodeFailure = DecodeInboxEvent(lines.Bytes()); decodeFailure != nil {
				return stopFor(decodeFailure)
			}
			handle(event)
		}
		if err = lines.Err(); err != nil {
			return stopFor(fmt.Errorf("reading the inbox: %w", err))
		}
		return command.Wait()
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
