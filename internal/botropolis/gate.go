// Running the `botropolis gate` commands of a provider: a sealed challenge
// for each person asking, and the long-running check of their answers.

package botropolis

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// sealKeyVariable is the environment variable `gate challenge` and `gate
// check` read the provider's seal key from, never their arguments.
const sealKeyVariable string = "BOTROPOLIS_GATE_SEAL_KEY"

// largestCheckLine is the longest line of `gate check --serve` read: an
// answer of at most 2,000 characters, its question and a little more.
const largestCheckLine int = 64 * 1024

// GateChecked is what `gate check` printed of one answer: passed its
// checks, with the account and what the provider's pages gathered, as
// the account signed it; or refused, naming the first check that failed.
type GateChecked struct {
	Passed  bool   `json:"ok"`
	Account string `json:"account"`
	Refused string `json:"refused"`
	// Gathered is what the provider's pages gathered, signed with the
	// answer; absent when the challenge named no pages.
	Gathered json.RawMessage `json:"gathered"`
	// Challenge is the challenge's ID, as `gate check` prints it.
	Challenge string `json:"challenge"`
}

// GateCommandLine runs the gate's commands for the provider at an HTTPS
// address, its seal key in their environment, and keeps one `gate check
// --serve` running, so a challenge is answered once only. Its copies share
// the one check.
type GateCommandLine struct {
	program  string
	provider string
	sealKey  string
	checking *sharedCheck
	// wait is how long one answer's check may take; CheckWait when 0.
	wait time.Duration
}

// CheckWait is the longest one answer's check may take before the check
// is stopped, so one that hangs holds no other answer; less when the
// answer's own deadline comes sooner (gate.AnswerWait).
const CheckWait time.Duration = 10 * time.Second

// WaitingAtMost is the runner whose checks each take at most wait, for a test.
func (gate GateCommandLine) WaitingAtMost(wait time.Duration) GateCommandLine {
	gate.wait = wait
	return gate
}

// checkWait is wait, or CheckWait.
func (gate GateCommandLine) checkWait() time.Duration {
	if gate.wait > 0 {
		return gate.wait
	}
	return CheckWait
}

// sharedCheck is the one `gate check --serve` running, if any, and the
// turn that lets one answer through at a time: held while its one place is
// taken, waited for no longer than the answer's deadline.
type sharedCheck struct {
	turn    chan struct{}
	command *exec.Cmd
	writes  io.WriteCloser
	reads   *bufio.Reader
}

// NewGateCommandLine returns the runner of program for the provider at
// provider, whose seal key is sealKey, 64 hex digits.
func NewGateCommandLine(program string, provider string, sealKey string) GateCommandLine {
	return GateCommandLine{program: program, provider: provider, sealKey: sealKey, checking: &sharedCheck{turn: make(chan struct{}, 1)}}
}

// environment is this process's, with the seal key.
func (gate GateCommandLine) environment() []string {
	return append(os.Environ(), sealKeyVariable+"="+gate.sealKey)
}

// Challenge is a sealed challenge for account, as `gate challenge`
// prints it, to hand to them; within commandTimeout. With pages, the
// challenge names the provider's pages, which the app opens and whose
// gathered information it signs with its answer.
func (gate GateCommandLine) Challenge(callContext context.Context, account string, pages string) (json.RawMessage, error) {
	var bounded context.Context
	var cancel context.CancelFunc
	bounded, cancel = context.WithTimeout(callContext, commandTimeout)
	defer cancel()
	var arguments []string = []string{"gate", "challenge", "--provider", gate.provider, "--account", account}
	if pages != "" {
		arguments = append(arguments, "--pages", pages)
	}
	var command *exec.Cmd = exec.CommandContext(bounded, gate.program, arguments...)
	command.Env = gate.environment()
	var printed bytes.Buffer
	var complaint bytes.Buffer
	command.Stdout = &printed
	command.Stderr = &complaint
	var err error
	if err = command.Run(); err != nil {
		return nil, fmt.Errorf("botropolis gate challenge: %w: %s", err, firstOf(complaint.String()))
	}
	if !json.Valid(printed.Bytes()) {
		return nil, errors.New("botropolis gate challenge: printed no JSON")
	}
	return json.RawMessage(bytes.TrimSpace(printed.Bytes())), nil
}

// Check checks answer, as the app sent it, with the running `gate check
// --serve`, started first when none runs; one that fails is stopped, so
// the next answer starts it afresh, as is one that takes longer than its
// wait or than callContext's deadline leaves. An answer that is no JSON is
// refused without it. Answers are checked one at a time, one waiting its
// turn no longer than callContext allows.
func (gate GateCommandLine) Check(callContext context.Context, answer []byte) (GateChecked, error) {
	var line bytes.Buffer
	var err error
	if err = json.Compact(&line, answer); err != nil {
		return GateChecked{Refused: "unreadable"}, nil
	}
	line.WriteByte('\n')
	var check *sharedCheck = gate.checking
	select {
	case check.turn <- struct{}{}:
	case <-callContext.Done():
		return GateChecked{}, fmt.Errorf("botropolis gate check: waiting for the check: %w", callContext.Err())
	}
	defer func() { <-check.turn }()
	var wait time.Duration = gate.checkWait()
	var deadline time.Time
	var bounded bool
	if deadline, bounded = callContext.Deadline(); bounded {
		wait = min(wait, time.Until(deadline))
	}
	if check.command == nil {
		if err = gate.startCheck(); err != nil {
			return GateChecked{}, err
		}
	}
	var printed []byte
	var answered chan error = make(chan error, 1)
	var writeThenRead func() = func() {
		var failure error
		if _, failure = check.writes.Write(line.Bytes()); failure == nil {
			var read []byte
			read, failure = check.reads.ReadSlice('\n')
			printed = append([]byte{}, read...)
		}
		answered <- failure
	}
	go writeThenRead()
	var timer *time.Timer = time.NewTimer(wait)
	defer timer.Stop()
	select {
	case err = <-answered:
	case <-timer.C:
		// a check that hangs is stopped, ending the read, so no other answer waits behind it
		check.stop()
		<-answered
		err = fmt.Errorf("no answer within %s", wait)
	}
	if err != nil {
		check.stop()
		return GateChecked{}, fmt.Errorf("botropolis gate check: %w", err)
	}
	var checked GateChecked
	if err = json.Unmarshal(printed, &checked); err != nil {
		return GateChecked{}, errors.New("botropolis gate check: printed no answer")
	}
	return checked, nil
}

// Stop stops the running `gate check --serve`, if one runs.
func (gate GateCommandLine) Stop() {
	gate.checking.turn <- struct{}{}
	defer func() { <-gate.checking.turn }()
	gate.checking.stop()
}

// startCheck starts `gate check --serve`; the turn is held.
func (gate GateCommandLine) startCheck() error {
	var command *exec.Cmd = exec.Command(gate.program, "gate", "check", "--serve")
	command.Env = gate.environment()
	var writes io.WriteCloser
	var printed io.ReadCloser
	var err error
	if writes, err = command.StdinPipe(); err != nil {
		return err
	}
	if printed, err = command.StdoutPipe(); err != nil {
		return err
	}
	if err = command.Start(); err != nil {
		return fmt.Errorf("botropolis gate check: %w", err)
	}
	gate.checking.command = command
	gate.checking.writes = writes
	gate.checking.reads = bufio.NewReaderSize(printed, largestCheckLine)
	return nil
}

// stop stops the check, if one runs; the turn is held.
func (check *sharedCheck) stop() {
	if check.command == nil {
		return
	}
	_ = check.writes.Close()
	_ = check.command.Process.Kill()
	_ = check.command.Wait()
	check.command = nil
}

// firstOf is the start of a command's complaint, at most
// largestFailureText bytes of it.
func firstOf(complaint string) string {
	var said string = strings.TrimSpace(complaint)
	if len(said) > largestFailureText {
		said = said[:largestFailureText]
	}
	return said
}
