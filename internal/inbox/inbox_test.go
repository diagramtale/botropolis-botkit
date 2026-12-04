// Tests of the done position: moved only past handled events with none
// unhandled before them, never twice for one event.

package inbox

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// marks records each done position given, failing while failing is set.
type marks struct {
	lock  sync.Mutex
	given []int64
	// failures is how many of the next tries fail.
	failures int
	tries    int
}

// Done records eventNumber, unless the try is to fail, or its context has
// ended, as the CLI's command would be stopped.
func (recorded *marks) Done(callContext context.Context, eventNumber int64) error {
	recorded.lock.Lock()
	defer recorded.lock.Unlock()
	recorded.tries++
	if callContext.Err() != nil {
		return callContext.Err()
	}
	if recorded.failures > 0 {
		recorded.failures--
		return errors.New("done failed")
	}
	recorded.given = append(recorded.given, eventNumber)
	return nil
}

// quiet is a logger writing nowhere.
func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestTheDonePositionWaitsForEveryEarlierEvent finishes events out of
// order: the position moves only past those with none unhandled before.
func TestTheDonePositionWaitsForEveryEarlierEvent(test *testing.T) {
	var recorded *marks = &marks{}
	var ledger *Ledger = NewLedger(recorded, quiet())
	var number int64
	for number = 1; number <= 3; number++ {
		if !ledger.Begin(number) {
			test.Fatalf("event %d not begun", number)
		}
	}
	ledger.Finish(context.Background(), 3)
	ledger.Finish(context.Background(), 2)
	if len(recorded.given) != 0 {
		test.Fatalf("moved past an unhandled event: %v", recorded.given)
	}
	ledger.Finish(context.Background(), 1)
	if len(recorded.given) != 1 || recorded.given[0] != 3 || ledger.done != 3 {
		test.Errorf("the done position: %v", recorded.given)
	}
}

// TestAnEventIsBegunOnce has an event given again, and one behind the
// done position: neither is begun.
func TestAnEventIsBegunOnce(test *testing.T) {
	var ledger *Ledger = NewLedger(&marks{}, quiet())
	if !ledger.Begin(5) || ledger.Begin(5) {
		test.Error("an event begun twice")
	}
	ledger.Finish(context.Background(), 5)
	if ledger.Begin(4) || ledger.Begin(5) {
		test.Error("an event behind the done position begun")
	}
	if !ledger.Begin(6) {
		test.Error("a new event not begun")
	}
}

// TestAFailedDoneIsTriedAgainUntilItIsDone has `done` fail twice: it is
// tried again until it moves the position; with the run ending first, it
// stops trying, the event left pending and the position where it was, so
// a restart reads it again.
func TestAFailedDoneIsTriedAgainUntilItIsDone(test *testing.T) {
	var recorded *marks = &marks{failures: 2}
	var ledger *Ledger = NewLedger(recorded, quiet())
	ledger.retry = time.Millisecond
	ledger.Begin(1)
	ledger.Finish(context.Background(), 1)
	if ledger.done != 1 || recorded.tries != 3 || len(recorded.given) != 1 || recorded.given[0] != 1 {
		test.Errorf("the done position %d after %d tries: %v", ledger.done, recorded.tries, recorded.given)
	}
	recorded.failures = 1000
	var ending context.Context
	var end context.CancelFunc
	ending, end = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer end()
	ledger.Begin(2)
	ledger.Finish(ending, 2)
	if ledger.done != 1 || ledger.Begin(2) {
		test.Errorf("the run ended: the done position %d, event 2 begun again", ledger.done)
	}
}

// TestAnEventHandledAsTheRunEndsIsStillMarkedDone finishes an event
// with the run's context ended, as a session stopped mid-batch does: its
// done position is still written, so a restart does not give it again.
func TestAnEventHandledAsTheRunEndsIsStillMarkedDone(test *testing.T) {
	var recorded *marks = &marks{}
	var ledger *Ledger = NewLedger(recorded, quiet())
	ledger.Begin(1)
	var ended context.Context
	var end context.CancelFunc
	ended, end = context.WithCancel(context.Background())
	end()
	ledger.Finish(ended, 1)
	if len(recorded.given) != 1 || recorded.given[0] != 1 {
		test.Errorf("the done position: %v", recorded.given)
	}
}
