// The done position: moved past an event only once it, and every event
// before it, is handled.

// Package inbox keeps the bot's done position (docs/botkit-design.md §3, Account
// isolation): Botropolis keeps it, and `inbox --follow` starts after it on
// a restart, so it moves past an event only once that event and every one
// before it is handled, and a restart reads again what was not. An event
// begun already, or behind the done position, is passed over when `inbox
// --follow` gives it again. No lock is held while `done` runs: it only
// moves forward, so two given out of order leave the later.
package inbox

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Marker moves the done position Botropolis keeps
// (botropolis.BotropolisCommandLine).
type Marker interface {
	Done(callContext context.Context, eventNumber int64) error
}

// firstRetry and longestRetry bound the wait before a failed `done` is
// tried again: doubling from the first to the longest.
const (
	firstRetry   time.Duration = time.Second
	longestRetry time.Duration = time.Minute
)

// Ledger is the events begun and not yet behind the done position.
type Ledger struct {
	marker Marker
	log    *slog.Logger
	// retry is the first wait before a failed `done` is tried again.
	retry time.Duration

	lock sync.Mutex
	// pending are the events begun and not yet behind the done position:
	// true once handled.
	pending map[int64]bool
	// done is the done position Botropolis is known to keep.
	done int64
}

// NewLedger returns a ledger moving the done position with marker.
func NewLedger(marker Marker, log *slog.Logger) *Ledger {
	return &Ledger{marker: marker, log: log, retry: firstRetry, pending: map[int64]bool{}}
}

// Begin records an event as begun, unless it was begun already or the
// done position has passed it; whether it is to be handled.
func (ledger *Ledger) Begin(eventNumber int64) bool {
	ledger.lock.Lock()
	defer ledger.lock.Unlock()
	var begun bool
	_, begun = ledger.pending[eventNumber]
	if begun || eventNumber <= ledger.done {
		return false
	}
	ledger.pending[eventNumber] = false
	return true
}

// Finish records an event as handled and moves the done position past
// every handled event no unhandled one comes before. A failed `done` is
// tried again, after a growing wait, until it is done or runContext ends;
// meanwhile the events stay pending, so none is begun twice, and a later
// event's finish may move past them first.
func (ledger *Ledger) Finish(runContext context.Context, eventNumber int64) {
	var position int64 = ledger.handledUpTo(eventNumber)
	var wait time.Duration = ledger.retry
	for {
		ledger.lock.Lock()
		var already bool = position <= ledger.done
		ledger.lock.Unlock()
		if already {
			return
		}
		var err error = ledger.marker.Done(context.WithoutCancel(runContext), position)
		if err == nil {
			ledger.passed(position)
			return
		}
		ledger.log.Error("moving the done position failed; trying again", "event", position, "error", err.Error())
		var timer *time.Timer = time.NewTimer(wait)
		select {
		case <-runContext.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		wait = min(wait*2, longestRetry)
	}
}

// handledUpTo records an event as handled and returns the position every
// handled event before the earliest unhandled one reaches.
func (ledger *Ledger) handledUpTo(eventNumber int64) int64 {
	ledger.lock.Lock()
	defer ledger.lock.Unlock()
	ledger.pending[eventNumber] = true
	var earliestUnhandled int64 = -1
	var pendingNumber int64
	var handled bool
	for pendingNumber, handled = range ledger.pending {
		if !handled && (earliestUnhandled < 0 || pendingNumber < earliestUnhandled) {
			earliestUnhandled = pendingNumber
		}
	}
	var position int64 = ledger.done
	for pendingNumber, handled = range ledger.pending {
		if handled && (earliestUnhandled < 0 || pendingNumber < earliestUnhandled) {
			position = max(position, pendingNumber)
		}
	}
	return position
}

// passed records that Botropolis keeps the done position at position: the
// events up to it are no longer pending.
func (ledger *Ledger) passed(position int64) {
	ledger.lock.Lock()
	defer ledger.lock.Unlock()
	ledger.done = max(ledger.done, position)
	var pendingNumber int64
	for pendingNumber = range ledger.pending {
		if pendingNumber <= ledger.done {
			delete(ledger.pending, pendingNumber)
		}
	}
}
