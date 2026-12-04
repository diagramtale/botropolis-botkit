// The bot's password, changed while botkit runs: the long-running
// commands stopped first, every command after the change run with the
// new one, and the long-running ones started again with it
// (docs/botkit-design.md §Rotating the secrets).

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
// command holds lock for reading while it runs, so none runs with a
// password the keys no longer open; a change holds it for writing only
// once the long-running commands have ended, so an event's handler, still
// sending while `inbox --follow` ends, is never kept waiting on it.
type password struct {
	lock  sync.RWMutex
	value string
	// changing lets one change run at a time.
	changing sync.Mutex
	// state guards the fields below it, and value for the long-running
	// commands, which never hold lock.
	state sync.Mutex
	// paused is open while a change runs: no long-running command starts
	// until it is closed.
	paused chan struct{}
	// running counts the long-running commands started and not yet
	// ended; drained, open while a change waits for them, is closed once
	// none runs.
	running int
	drained chan struct{}
	// generation ends, with errPasswordChanged, when a change starts: the
	// long-running commands started with it end then.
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
// While a change runs, it waits for the change to end first; it fails
// only when runningContext ends meanwhile.
func (held *password) forLongRun(runningContext context.Context) (context.Context, string, func(), error) {
	var value string
	var generation context.Context
	for {
		held.state.Lock()
		var paused chan struct{} = held.paused
		if paused == nil {
			value = held.value
			generation = held.generation
			held.running++
			held.state.Unlock()
			break
		}
		held.state.Unlock()
		select {
		case <-paused:
		case <-runningContext.Done():
			return nil, "", nil, context.Cause(runningContext)
		}
	}
	var runContext context.Context
	var cancel context.CancelCauseFunc
	runContext, cancel = context.WithCancelCause(runningContext)
	var endOnChange func() = func() { cancel(errPasswordChanged) }
	var unhook func() bool = context.AfterFunc(generation, endOnChange)
	var once sync.Once
	var stop func() = func() {
		unhook()
		cancel(context.Canceled)
		once.Do(held.ended)
	}
	return runContext, value, stop, nil
}

// ended counts a long-running command ended, telling a change waiting
// for them once none runs.
func (held *password) ended() {
	held.state.Lock()
	defer held.state.Unlock()
	held.running--
	if held.running == 0 && held.drained != nil {
		close(held.drained)
		held.drained = nil
	}
}

// changedDuring says whether runContext ended because the password
// changed.
func changedDuring(runContext context.Context) bool {
	return errors.Is(context.Cause(runContext), errPasswordChanged)
}

// change ends the long-running commands, keeps new ones from starting,
// and waits for them to end, giving up when changeContext ends first:
// a running `listen` would lock the keys under the old password again
// when it next saves them. Then it runs relock with the password held for
// writing and its value given, so no command runs meanwhile. Once relock
// succeeds, value is the password; either way, the long-running commands
// start again at once, with the password then. An event's handler, run
// while `inbox --follow` runs, must not call it: the change would wait
// for the handler, and the handler for the change.
func (held *password) change(changeContext context.Context, value string, relock func(current string) error) error {
	held.changing.Lock()
	defer held.changing.Unlock()
	var drained chan struct{} = held.pause()
	defer held.resume()
	if drained != nil {
		select {
		case <-drained:
		case <-changeContext.Done():
			return context.Cause(changeContext)
		}
	}
	held.lock.Lock()
	defer held.lock.Unlock()
	var err error
	if err = relock(held.value); err != nil {
		return err
	}
	held.state.Lock()
	held.value = value
	held.state.Unlock()
	return nil
}

// pause keeps long-running commands from starting, ends those running,
// and returns a channel closed once none runs, or nil when none does.
func (held *password) pause() chan struct{} {
	held.state.Lock()
	defer held.state.Unlock()
	held.paused = make(chan struct{})
	held.endIt(errPasswordChanged)
	held.generation, held.endIt = context.WithCancelCause(context.Background())
	if held.running == 0 {
		return nil
	}
	held.drained = make(chan struct{})
	return held.drained
}

// resume lets long-running commands start again.
func (held *password) resume() {
	held.state.Lock()
	defer held.state.Unlock()
	close(held.paused)
	held.paused = nil
	held.drained = nil
}
