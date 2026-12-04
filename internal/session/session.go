// One session per account: its events, one batch at a time, from its own
// queue; unloaded when quiet; dropped when the person goes.

// Package session keeps a session for each person talking with the bot
// (docs/botkit-design.md §3, Account isolation), keyed by their account ID. A
// session starts at the person's first event and runs their events one
// batch at a time from its own queue, what waits while a batch runs taken
// together as the next; different people's run side by side. A session
// quiet for the quiet period is unloaded, losing nothing; past the most
// loaded at once, a new person's event is refused. A person who goes has
// their session stopped and its queue dropped, each event handled. As the
// base context ends, a batch cut short is left unhandled.
package session

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Item is one event queued on a session: what the runner is given, and
// Handled, called once the runner is done with it or it is dropped.
type Item[Event any] struct {
	Event   Event
	Handled func()
}

// Runner runs one batch of a person's events, under runContext, which
// ends when their session is stopped.
type Runner[Event any] func(runContext context.Context, account string, events []Event)

// loaded is one person's session.
type loaded[Event any] struct {
	queue      []Item[Event]
	working    bool
	lastActive time.Time
	runContext context.Context
	stop       context.CancelFunc
}

// Sessions are the people's sessions.
type Sessions[Event any] struct {
	base  context.Context
	run   Runner[Event]
	most  int
	quiet time.Duration
	clock func() time.Time

	lock     sync.Mutex
	sessions map[string]*loaded[Event]
	running  sync.WaitGroup
}

// New returns no sessions, their events run by run under base, at most
// most loaded at once, each unloaded after quiet.
func New[Event any](base context.Context, run Runner[Event], most int, quiet time.Duration) *Sessions[Event] {
	return &Sessions[Event]{base: base, run: run, most: most, quiet: quiet, clock: time.Now, sessions: map[string]*loaded[Event]{}}
}

// Enqueue queues an event on the account's session, loading it if none
// is; false, the event not queued, when theirs is not loaded and the most
// are.
func (sessions *Sessions[Event]) Enqueue(account string, item Item[Event]) bool {
	sessions.lock.Lock()
	defer sessions.lock.Unlock()
	var session *loaded[Event] = sessions.sessions[account]
	if session == nil {
		if len(sessions.sessions) >= sessions.most {
			return false
		}
		session = &loaded[Event]{}
		session.runContext, session.stop = context.WithCancel(sessions.base)
		sessions.sessions[account] = session
	}
	session.queue = append(session.queue, item)
	session.lastActive = sessions.clock()
	if !session.working {
		session.working = true
		sessions.running.Add(1)
		go sessions.work(account, session)
	}
	return true
}

// work runs the session's events, what waits taken together each time,
// until none is left.
func (sessions *Sessions[Event]) work(account string, session *loaded[Event]) {
	defer sessions.running.Done()
	for {
		sessions.lock.Lock()
		var waiting []Item[Event] = session.queue
		session.queue = nil
		if len(waiting) == 0 {
			session.working = false
			session.lastActive = sessions.clock()
			sessions.lock.Unlock()
			return
		}
		sessions.lock.Unlock()
		var events []Event = make([]Event, 0, len(waiting))
		var each Item[Event]
		for _, each = range waiting {
			events = append(events, each.Event)
		}
		if session.runContext.Err() == nil {
			sessions.run(session.runContext, account, events)
		}
		// a batch cut short as the run ends is not handled, so a restart
		// runs it again; one cut short by Forget is
		if sessions.base.Err() != nil {
			return
		}
		handleAll(waiting)
	}
}

// handleAll calls each item's Handled.
func handleAll[Event any](items []Item[Event]) {
	var each Item[Event]
	for _, each = range items {
		if each.Handled != nil {
			each.Handled()
		}
	}
}

// UnloadQuiet unloads the sessions with nothing running or waiting and
// nothing from their person for the quiet period; the accounts whose
// sessions were unloaded.
func (sessions *Sessions[Event]) UnloadQuiet() []string {
	sessions.lock.Lock()
	defer sessions.lock.Unlock()
	var since time.Time = sessions.clock().Add(-sessions.quiet)
	var unloaded []string
	var account string
	var session *loaded[Event]
	for account, session = range sessions.sessions {
		if !session.working && session.lastActive.Before(since) {
			session.stop()
			delete(sessions.sessions, account)
			unloaded = append(unloaded, account)
		}
	}
	return unloaded
}

// Forget stops the account's session, its running batch cut short, and
// drops its waiting events, each handled, as the person went.
func (sessions *Sessions[Event]) Forget(account string) {
	sessions.lock.Lock()
	var session *loaded[Event] = sessions.sessions[account]
	var dropped []Item[Event]
	if session != nil {
		dropped = session.queue
		session.queue = nil
		session.stop()
		delete(sessions.sessions, account)
	}
	sessions.lock.Unlock()
	handleAll(dropped)
}

// ForgetPrefix forgets, as Forget does, every session whose account
// begins with prefix, under one hold of the lock, so none loaded again
// meanwhile is missed.
func (sessions *Sessions[Event]) ForgetPrefix(prefix string) {
	sessions.lock.Lock()
	var dropped []Item[Event]
	var account string
	var session *loaded[Event]
	for account, session = range sessions.sessions {
		if !strings.HasPrefix(account, prefix) {
			continue
		}
		dropped = append(dropped, session.queue...)
		session.queue = nil
		session.stop()
		delete(sessions.sessions, account)
	}
	sessions.lock.Unlock()
	handleAll(dropped)
}

// Loaded is how many sessions are loaded.
func (sessions *Sessions[Event]) Loaded() int {
	sessions.lock.Lock()
	defer sessions.lock.Unlock()
	return len(sessions.sessions)
}

// Wait returns once no session's batch runs.
func (sessions *Sessions[Event]) Wait() {
	sessions.running.Wait()
}
