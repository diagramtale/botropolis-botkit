// The bot's password, changed while botkit runs: the long-running
// commands stopped first, every command after the change run with the new
// one, and the long-running ones started again with it (docs/botkit-design.md §Rotating the secrets).

package botropolis

import (
	"context"
	"errors"
	"sync"
)

// errPasswordChanged ends a long-running command started with a password
// since changed, so it is started again at once with the new one.
var errPasswordChanged error = errors.New("the password changed")

// password is the password the bot's commands run with. Each one-shot
// command holds it for reading while it runs, so none runs with a
// password the keys no longer open; a change holds it for writing.
type password struct {
	lock  sync.RWMutex
	value string
	// running counts the long-running commands started and not yet
	// ended: a change waits for none to run.
	running sync.WaitGroup
	// generation ends, with errPasswordChanged, when the password changes:
	// the long-running commands started with it end then.
	generation context.Context
	endIt      context.CancelCauseFunc
}

// newPassword returns the password value.
func newPassword(value string) *password {
	var held *password = &password{value: value}
	held.generation, held.endIt = context.WithCancelCause(context.Background())
	return held
}

// forLongRun is the password a long-running command starts with, and its
// context: runningContext's, ended with errPasswordChanged too should the
// password change; stop, called once the command has ended, releases it.
func (held *password) forLongRun(runningContext context.Context) (context.Context, string, func()) {
	held.lock.RLock()
	var value string = held.value
	var generation context.Context = held.generation
	held.running.Add(1)
	held.lock.RUnlock()
	var runContext context.Context
	var cancel context.CancelCauseFunc
	runContext, cancel = context.WithCancelCause(runningContext)
	var endOnChange func() = func() { cancel(errPasswordChanged) }
	var unhook func() bool = context.AfterFunc(generation, endOnChange)
	var once sync.Once
	var stop func() = func() {
		unhook()
		cancel(context.Canceled)
		once.Do(held.running.Done)
	}
	return runContext, value, stop
}

// changedDuring says whether runContext ended because the password
// changed.
func changedDuring(runContext context.Context) bool {
	return errors.Is(context.Cause(runContext), errPasswordChanged)
}

// change ends the long-running commands, waits for them to end, and runs
// relock with the password held for writing and its value given, so no
// command runs meanwhile: a running `listen` would lock the keys under the
// old password again when it next saves them. Once relock succeeds, value
// is the password; either way, the long-running commands start again at
// once, with the password then.
func (held *password) change(value string, relock func(current string) error) error {
	held.lock.Lock()
	defer held.lock.Unlock()
	held.endIt(errPasswordChanged)
	held.running.Wait()
	held.generation, held.endIt = context.WithCancelCause(context.Background())
	var err error
	if err = relock(held.value); err != nil {
		return err
	}
	held.value = value
	return nil
}
