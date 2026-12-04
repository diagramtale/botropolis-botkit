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
)

// marks records each done position given, failing while failing is set.
type marks struct {
	lock    sync.Mutex
	given   []int64
	failing bool
}

// Done records eventNumber.
func (recorded *marks) Done(_ context.Context, eventNumber int64) error {
	recorded.lock.Lock()
	defer recorded.lock.Unlock()
	if recorded.failing {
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
	if len(recorded.given) != 1 || recorded.given[0] != 3 || ledger.Done() != 3 {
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

// TestAFailedDoneIsMovedPastLater has `done` fail: the events stay
// pending, and the next event's finish moves past them all.
func TestAFailedDoneIsMovedPastLater(test *testing.T) {
	var recorded *marks = &marks{failing: true}
	var ledger *Ledger = NewLedger(recorded, quiet())
	ledger.Begin(1)
	ledger.Finish(context.Background(), 1)
	if ledger.Done() != 0 {
		test.Fatal("a failed done moved the position")
	}
	recorded.failing = false
	ledger.Begin(2)
	ledger.Finish(context.Background(), 2)
	if ledger.Done() != 2 || len(recorded.given) != 1 || recorded.given[0] != 2 {
		test.Errorf("the done position: %d %v", ledger.Done(), recorded.given)
	}
}
