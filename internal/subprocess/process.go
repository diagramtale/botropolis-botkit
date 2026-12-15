// A spawned program owned to the end: started in its own process group,
// stopped with its children, its standard error's tail kept.

// Package subprocess owns a spawned program to the end: it starts the
// program in a process group of its own, ends the whole group — gracefully
// first, forcefully after a grace period — and keeps the tail of what the
// program wrote to standard error, so a failure can be quoted to whoever
// asked (AGENTS.md §Design Principles: a spawned program is owned to the end).
package subprocess

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// stderrTailBytes is how much of a program's standard error is kept for
// quoting: enough for a few lines of error, small enough to send in a message.
const stderrTailBytes int = 2048

// OwnedProcess is one spawned program and every process it started.
type OwnedProcess struct {
	command       *exec.Cmd
	exited        chan struct{}
	waitError     error
	standardError *tailBuffer
	stopOnce      sync.Once
}

// Start runs command in a process group of its own, with standard error
// captured for quoting. The caller sets up standard input and output on
// command before calling, and must call Stop or Wait.
func Start(command *exec.Cmd) (*OwnedProcess, error) {
	var standardError *tailBuffer = &tailBuffer{limit: stderrTailBytes}
	if command.Stderr == nil {
		command.Stderr = standardError
	} else {
		command.Stderr = io.MultiWriter(command.Stderr, standardError)
	}
	return startInGroup(command, standardError)
}

// StartWithOutputAsSet runs command in a process group of its own, leaving
// its standard output and error exactly as the caller set them: one file
// given as both stays one, so what the program writes to each arrives in
// the order it was written. Nothing is captured for quoting. The caller must
// call Stop or Wait.
func StartWithOutputAsSet(command *exec.Cmd) (*OwnedProcess, error) {
	return startInGroup(command, &tailBuffer{limit: 0})
}

// startInGroup starts command as the leader of a process group of its own,
// and reaps it in the background.
func startInGroup(command *exec.Cmd, standardError *tailBuffer) (*OwnedProcess, error) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var err error = command.Start()
	if err != nil {
		return nil, fmt.Errorf("starting %s: %w", command.Path, err)
	}
	var process *OwnedProcess = &OwnedProcess{command: command, exited: make(chan struct{}), standardError: standardError}
	var reap func() = func() {
		process.waitError = command.Wait()
		close(process.exited)
	}
	go reap()
	return process, nil
}

// Exited is closed once the program has exited and been reaped.
func (process *OwnedProcess) Exited() <-chan struct{} {
	return process.exited
}

// ExitCode is the program's exit status once it has exited: -1 when a
// signal ended it.
func (process *OwnedProcess) ExitCode() int {
	<-process.exited
	return process.command.ProcessState.ExitCode()
}

// Wait blocks until the program exits, and returns its failure, quoting what
// it wrote to standard error, or nil when it exited with status 0.
func (process *OwnedProcess) Wait() error {
	<-process.exited
	return process.failure()
}

// Stop ends the program's whole process group: SIGTERM, then SIGKILL if the
// group has not exited within grace. It returns once the program is reaped.
func (process *OwnedProcess) Stop(grace time.Duration) {
	var stopGroup func() = func() {
		var groupIdentifier int = process.command.Process.Pid
		_ = syscall.Kill(-groupIdentifier, syscall.SIGTERM)
		var timer *time.Timer = time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-process.exited:
		case <-timer.C:
			_ = syscall.Kill(-groupIdentifier, syscall.SIGKILL)
			<-process.exited
		}
		// The leader exiting does not end the rest of its group.
		_ = syscall.Kill(-groupIdentifier, syscall.SIGKILL)
	}
	process.stopOnce.Do(stopGroup)
	<-process.exited
}

// Kill sends SIGKILL to the program's whole process group at once, and
// returns without waiting for it to be reaped.
func (process *OwnedProcess) Kill() {
	_ = syscall.Kill(-process.command.Process.Pid, syscall.SIGKILL)
}

// failure is the program's exit error with its standard error quoted, or nil.
func (process *OwnedProcess) failure() error {
	if process.waitError == nil {
		return nil
	}
	return QuotedFailure(process.command.Path, process.waitError, process.standardError.String())
}

// QuotedFailure describes a program's failure with what it wrote to standard
// error, so the person or agent who asked is told what failed.
func QuotedFailure(program string, err error, standardError string) error {
	var said string = strings.TrimSpace(standardError)
	if said == "" {
		return fmt.Errorf("%s: %w", program, err)
	}
	return fmt.Errorf("%s: %w: %s", program, err, said)
}

// tailBuffer keeps the last limit bytes written to it. Safe for concurrent
// use, since the program writes while a failure may be read.
type tailBuffer struct {
	mutex sync.Mutex
	limit int
	data  []byte
}

// Write keeps the newest bytes, dropping the oldest past the limit.
func (buffer *tailBuffer) Write(written []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	buffer.data = append(buffer.data, written...)
	if len(buffer.data) > buffer.limit {
		buffer.data = buffer.data[len(buffer.data)-buffer.limit:]
	}
	return len(written), nil
}

// String returns what is kept.
func (buffer *tailBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return string(buffer.data)
}

// Output runs command to its end, or until its context ends, and returns what it
// printed on standard output, also when it failed. When its context ends first,
// the command's whole process group is ended, so a child it started cannot
// outlive the bound by holding its output open.
func Output(callContext context.Context, command *exec.Cmd) ([]byte, error) {
	var standardOutput bytes.Buffer
	command.Stdout = &standardOutput
	var process *OwnedProcess
	var err error
	process, err = Start(command)
	if err != nil {
		return nil, err
	}
	select {
	case <-callContext.Done():
		process.Stop(0)
		return standardOutput.Bytes(), callContext.Err()
	case <-process.Exited():
	}
	return standardOutput.Bytes(), process.Wait()
}
