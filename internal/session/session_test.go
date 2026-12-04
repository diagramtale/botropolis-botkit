// Tests of the sessions: events waiting taken together, one batch at a
// time per account and side by side across accounts, the most loaded at
// once, a quiet session unloaded, and a forgotten session cut short with
// its queue handled.

package session

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// batches records each batch run, per account, holding a batch while
// held is open.
type batches struct {
	lock    sync.Mutex
	ran     map[string][][]string
	held    chan struct{}
	started chan string
	running atomic.Int32
	most    atomic.Int32
	cut     atomic.Bool
}

// run records the batch, and waits while held, or until cut short.
func (recorded *batches) run(runContext context.Context, account string, events []string) {
	var now int32 = recorded.running.Add(1)
	defer recorded.running.Add(-1)
	for {
		var most int32 = recorded.most.Load()
		if now <= most || recorded.most.CompareAndSwap(most, now) {
			break
		}
	}
	recorded.lock.Lock()
	recorded.ran[account] = append(recorded.ran[account], slices.Clone(events))
	var held chan struct{} = recorded.held
	recorded.lock.Unlock()
	if recorded.started != nil {
		recorded.started <- account
	}
	if held == nil {
		return
	}
	select {
	case <-held:
	case <-runContext.Done():
		recorded.cut.Store(true)
	}
}

// newBatches returns batches holding each until held is closed, when held.
func newBatches(held bool) *batches {
	var recorded *batches = &batches{ran: map[string][][]string{}, started: make(chan string, 100)}
	if held {
		recorded.held = make(chan struct{})
	}
	return recorded
}

// item is an event counting into handled once handled.
func item(event string, handled *atomic.Int32) Item[string] {
	return Item[string]{Event: event, Handled: func() { handled.Add(1) }}
}

// TestEventsWaitingAreTakenTogetherAndPeopleRunSideBySide holds one
// person's first batch: what they write meanwhile comes as one batch, in
// order, and another person's batch runs at the same time.
func TestEventsWaitingAreTakenTogetherAndPeopleRunSideBySide(test *testing.T) {
	var recorded *batches = newBatches(true)
	var sessions *Sessions[string] = New(context.Background(), recorded.run, 10, time.Minute)
	var handled atomic.Int32
	sessions.Enqueue("alice", item("a1", &handled))
	<-recorded.started
	sessions.Enqueue("alice", item("a2", &handled))
	sessions.Enqueue("alice", item("a3", &handled))
	sessions.Enqueue("bob", item("b1", &handled))
	<-recorded.started
	if recorded.most.Load() != 2 {
		test.Errorf("people's batches ran one at a time: %d at most", recorded.most.Load())
	}
	close(recorded.held)
	<-recorded.started
	sessions.Wait()
	if !slices.Equal(recorded.ran["alice"][0], []string{"a1"}) || !slices.Equal(recorded.ran["alice"][1], []string{"a2", "a3"}) || len(recorded.ran["alice"]) != 2 {
		test.Errorf("alice's batches: %v", recorded.ran["alice"])
	}
	if len(recorded.ran["bob"]) != 1 || !slices.Equal(recorded.ran["bob"][0], []string{"b1"}) {
		test.Errorf("bob's batches: %v", recorded.ran["bob"])
	}
	if handled.Load() != 4 {
		test.Errorf("%d events handled", handled.Load())
	}
}

// TestPastTheMostANewPersonIsRefused loads the most sessions: a new
// person's event is refused, a loaded person's is not.
func TestPastTheMostANewPersonIsRefused(test *testing.T) {
	var recorded *batches = newBatches(true)
	var sessions *Sessions[string] = New(context.Background(), recorded.run, 1, time.Minute)
	var handled atomic.Int32
	if !sessions.Enqueue("alice", item("a1", &handled)) {
		test.Fatal("the first session refused")
	}
	if sessions.Enqueue("bob", item("b1", &handled)) {
		test.Error("a session past the most loaded")
	}
	if !sessions.Enqueue("alice", item("a2", &handled)) {
		test.Error("a loaded person's event refused")
	}
	close(recorded.held)
	sessions.Wait()
}

// TestAQuietSessionIsUnloadedAndLoadedAgain lets a session go quiet: it
// is unloaded, and the person's next event loads it again.
func TestAQuietSessionIsUnloadedAndLoadedAgain(test *testing.T) {
	var now time.Time = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	var clockLock sync.Mutex
	var clock func() time.Time = func() time.Time {
		clockLock.Lock()
		defer clockLock.Unlock()
		return now
	}
	var recorded *batches = newBatches(false)
	var sessions *Sessions[string] = New(context.Background(), recorded.run, 10, time.Minute)
	sessions.clock = clock
	var handled atomic.Int32
	sessions.Enqueue("alice", item("a1", &handled))
	sessions.Wait()
	var unloaded []string = sessions.UnloadQuiet()
	if len(unloaded) != 0 {
		test.Fatalf("a session unloaded before its quiet period: %v", unloaded)
	}
	clockLock.Lock()
	now = now.Add(2 * time.Minute)
	clockLock.Unlock()
	unloaded = sessions.UnloadQuiet()
	if !slices.Equal(unloaded, []string{"alice"}) || len(sessions.sessions) != 0 {
		test.Fatalf("unloaded: %v, %d loaded", unloaded, len(sessions.sessions))
	}
	sessions.Enqueue("alice", item("a2", &handled))
	sessions.Wait()
	if len(recorded.ran["alice"]) != 2 || handled.Load() != 2 {
		test.Errorf("alice's batches after loading again: %v", recorded.ran["alice"])
	}
}

// TestAForgottenSessionIsCutShortAndItsQueueHandled forgets a person
// while their batch runs and more waits: the batch is cut short, the
// waiting events are handled and never run.
func TestAForgottenSessionIsCutShortAndItsQueueHandled(test *testing.T) {
	var recorded *batches = newBatches(true)
	var sessions *Sessions[string] = New(context.Background(), recorded.run, 10, time.Minute)
	var handled atomic.Int32
	sessions.Enqueue("alice", item("a1", &handled))
	<-recorded.started
	sessions.Enqueue("alice", item("a2", &handled))
	sessions.Forget("alice")
	sessions.Wait()
	if !recorded.cut.Load() {
		test.Error("the running batch was not cut short")
	}
	if len(recorded.ran["alice"]) != 1 || handled.Load() != 2 || len(sessions.sessions) != 0 {
		test.Errorf("after forgetting: %v, %d handled, %d loaded", recorded.ran["alice"], handled.Load(), len(sessions.sessions))
	}
}

// TestABatchCutShortAsTheRunEndsIsNotHandled ends the base context while
// a batch runs and another waits: neither is handled, so a restart runs
// them again.
func TestABatchCutShortAsTheRunEndsIsNotHandled(test *testing.T) {
	var recorded *batches = newBatches(true)
	var base context.Context
	var end context.CancelFunc
	base, end = context.WithCancel(context.Background())
	var sessions *Sessions[string] = New(base, recorded.run, 10, time.Minute)
	var handled atomic.Int32
	sessions.Enqueue("alice", item("a1", &handled))
	<-recorded.started
	sessions.Enqueue("alice", item("a2", &handled))
	end()
	sessions.Wait()
	if handled.Load() != 0 || len(recorded.ran["alice"]) != 1 {
		test.Errorf("%d handled, batches %v", handled.Load(), recorded.ran["alice"])
	}
}

// loadedCount is how many sessions are loaded.
func loadedCount(sessions *Sessions[string]) int {
	sessions.lock.Lock()
	defer sessions.lock.Unlock()
	return len(sessions.sessions)
}

// TestForgetPrefixForgetsEverySessionItBegins loads two of alice's
// sessions and bob's: ForgetPrefix of alice's cuts hers short and handles
// their queues, leaving bob's loaded.
func TestForgetPrefixForgetsEverySessionItBegins(test *testing.T) {
	var recorded *batches = newBatches(true)
	var sessions *Sessions[string] = New(context.Background(), recorded.run, 10, time.Minute)
	var handled atomic.Int32
	sessions.Enqueue("alice\x00one", item("a1", &handled))
	sessions.Enqueue("alice\x00two", item("a2", &handled))
	sessions.Enqueue("bob\x00one", item("b1", &handled))
	<-recorded.started
	<-recorded.started
	<-recorded.started
	sessions.Enqueue("alice\x00one", item("a3", &handled))
	if loadedCount(sessions) != 3 {
		test.Fatalf("%d loaded", loadedCount(sessions))
	}
	sessions.ForgetPrefix("alice\x00")
	if loadedCount(sessions) != 1 || sessions.sessions["bob\x00one"] == nil {
		test.Errorf("%d loaded after forgetting alice's", loadedCount(sessions))
	}
	close(recorded.held)
	sessions.Wait()
	if handled.Load() != 4 {
		test.Errorf("%d handled", handled.Load())
	}
}
