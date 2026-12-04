// Running one-shot `botropolis` commands as the bot's profile.

// Package botropolis runs the `botropolis` command-line program for
// botkit's bot, a provider's code never reaching it: one-shot commands,
// each within commandTimeout, and the long-running `listen` and `inbox
// --follow`. Every command runs as the bot's profile, with its password in
// BOTROPOLIS_PASSWORD, and every word of a person's and of the bot's
// answers goes on standard input, never in the arguments, where other
// users of the machine could read them.
package botropolis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// commandTimeout bounds every one-shot command, so a hung `botropolis`
// never holds a session or the inbox for ever.
const commandTimeout time.Duration = 30 * time.Second

// largestFailureText is the most of a command's standard error a failure
// quotes.
const largestFailureText int = 300

// BotropolisCommandLine runs `botropolis` commands as one profile.
type BotropolisCommandLine struct {
	program      string
	profile      string
	password     *password
	restartDelay time.Duration
}

// NewBotropolisCommandLine returns the runner of program (the `botropolis`
// binary, by name or path) as profile, whose password is password. Each
// command is given this process's environment, which must hold no other
// secret, and the password; the Botropolis home is BOTROPOLIS_HOME there,
// or the CLI's default.
func NewBotropolisCommandLine(program string, profile string, password string) BotropolisCommandLine {
	return BotropolisCommandLine{program: program, profile: profile, password: newPassword(password), restartDelay: RestartDelay}
}

// command builds the command for arguments, as the profile, its password
// current, ended when commandContext is.
func (commandLine BotropolisCommandLine) command(commandContext context.Context, current string, arguments ...string) *exec.Cmd {
	var all []string = append([]string{}, arguments...)
	all = append(all, "--profile", commandLine.profile)
	var command *exec.Cmd = exec.CommandContext(commandContext, commandLine.program, all...)
	command.Env = append(os.Environ(), "BOTROPOLIS_PASSWORD="+current)
	return command
}

// run runs a one-shot command, within commandTimeout, with input on its
// standard input when not nil, and returns what it printed. A command
// carrying a person's words (private) fails without quoting its
// standard error, so neither can reach a log.
func (commandLine BotropolisCommandLine) run(runContext context.Context, input []byte, private bool, arguments ...string) ([]byte, error) {
	return commandLine.runWith(runContext, nil, input, private, arguments...)
}

// runWith is run, with more of the environment: a secret one command
// alone needs. The password is held while it runs, so it never runs with
// one the keys no longer open.
func (commandLine BotropolisCommandLine) runWith(runContext context.Context, environment []string, input []byte, private bool, arguments ...string) ([]byte, error) {
	commandLine.password.lock.RLock()
	defer commandLine.password.lock.RUnlock()
	return commandLine.runAs(runContext, commandLine.password.value, environment, input, private, arguments...)
}

// runAs is runWith, with the password current, not held.
func (commandLine BotropolisCommandLine) runAs(runContext context.Context, current string, environment []string, input []byte, private bool, arguments ...string) ([]byte, error) {
	var bounded context.Context
	var cancel context.CancelFunc
	bounded, cancel = context.WithTimeout(runContext, commandTimeout)
	defer cancel()
	var command *exec.Cmd = commandLine.command(bounded, current, arguments...)
	command.Env = append(command.Env, environment...)
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	var printed bytes.Buffer
	var complaint bytes.Buffer
	command.Stdout = &printed
	command.Stderr = &complaint
	var err error = command.Run()
	if err != nil {
		if errors.Is(bounded.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("botropolis %s: no answer within %s", arguments[0], commandTimeout)
		}
		var said string = ""
		if !private {
			said = strings.TrimSpace(complaint.String())
			if len(said) > largestFailureText {
				said = said[:largestFailureText]
			}
			said = ": " + said
		}
		return nil, fmt.Errorf("botropolis %s: %w%s", arguments[0], err, said)
	}
	return printed.Bytes(), nil
}

// Send sends text to the person, as a text message, its text on standard
// input.
func (commandLine BotropolisCommandLine) Send(callContext context.Context, person string, text string) error {
	var err error
	_, err = commandLine.run(callContext, []byte(text), true, "send", person, "-")
	return err
}

// question is a question message as `send --question -` reads it.
type question struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
}

// Ask sends the person a question message: text, with options as its
// buttons, both on standard input.
func (commandLine BotropolisCommandLine) Ask(callContext context.Context, person string, text string, options []string) error {
	var encoded []byte
	var err error
	if encoded, err = json.Marshal(question{Text: text, Options: options}); err != nil {
		return err
	}
	_, err = commandLine.run(callContext, encoded, true, "send", person, "--question", "-")
	return err
}

// requestPrinted is what `capabilities call` prints.
type requestPrinted struct {
	Request string `json:"request"`
}

// CallCapability calls the person's capability in the bot's direct chat
// with them, with arguments, one JSON object, on standard input, and
// returns the call's request ID, under which its result arrives in the
// inbox.
func (commandLine BotropolisCommandLine) CallCapability(callContext context.Context, person string, capability string, arguments json.RawMessage) (string, error) {
	var output []byte
	var err error
	output, err = commandLine.run(callContext, arguments, true, "capabilities", "call", person, person, capability, "--args", "-")
	if err != nil {
		return "", err
	}
	var printed requestPrinted
	if err = json.Unmarshal(bytes.TrimSpace(output), &printed); err != nil || printed.Request == "" {
		return "", errors.New("botropolis capabilities call printed no request")
	}
	return printed.Request, nil
}

// Cancel cancels a call the bot made, by its request ID.
func (commandLine BotropolisCommandLine) Cancel(callContext context.Context, request string) error {
	var err error
	_, err = commandLine.run(callContext, nil, false, "cancel", request)
	return err
}

// Done moves the profile's done position forward to eventNumber: after a
// restart, `inbox` starts after it.
func (commandLine BotropolisCommandLine) Done(callContext context.Context, eventNumber int64) error {
	var err error
	_, err = commandLine.run(callContext, nil, false, "done", strconv.FormatInt(eventNumber, 10))
	return err
}

// ChangePassword locks the profile's keys under newPassword with
// `account password`, the new password in BOTROPOLIS_NEW_PASSWORD,
// opened with the current one; then runs every later command with
// newPassword. `listen` and `inbox --follow` are stopped first, as a
// running `listen` would lock the keys under the old password again
// when it next saves them, and started again at once; no other command
// runs meanwhile. It waits for them to end, an event's handler
// included, while callContext lasts, so a handler never calls it. Keys
// already under newPassword are left as they are. A change whose time
// ran out after the keys were written is found by asking again with
// newPassword as the current one, and taken as made. One whose Keychain
// update fails fails on every run, so its error is returned, the keys
// under newPassword.
func (commandLine BotropolisCommandLine) ChangePassword(callContext context.Context, newPassword string) error {
	var environment []string = []string{"BOTROPOLIS_NEW_PASSWORD=" + newPassword}
	var relock func(current string) error = func(current string) error {
		var err error
		if _, err = commandLine.runAs(callContext, current, environment, nil, false, "account", "password"); err == nil {
			return nil
		}
		// the keys written before it failed: they open with newPassword
		var made error
		if _, made = commandLine.runAs(context.WithoutCancel(callContext), newPassword, environment, nil, false, "account", "password"); made == nil {
			return nil
		}
		return err
	}
	return commandLine.password.change(callContext, newPassword, relock)
}
