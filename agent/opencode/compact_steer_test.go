// Compacting and steering an OpenCode session: the agent contract's optional
// Compactor and Steerer over the fake server (AC9's compact and steer rows;
// BotDevTeam's docs/opencode-harness-design.md §Contract mapping).

package opencode

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestAnOpenCodeSessionCompactsAndSteers checks the session offers the
// contract's optional Compactor and Steerer, so the runner uses them.
func TestAnOpenCodeSessionCompactsAndSteers(test *testing.T) {
	var session agent.Session = &OpenCodeSession{}
	var compacts bool
	if _, compacts = session.(agent.Compactor); !compacts {
		test.Error("an OpenCode session is no agent.Compactor")
	}
	var steers bool
	if _, steers = session.(agent.Steerer); !steers {
		test.Error("an OpenCode session is no agent.Steerer")
	}
}

// TestAMalformedDeliveredMessageLeavesTheTurnAlone answers a question with a
// stream whose delivery notification cannot be read, and checks the turn
// still ends succeeded: nothing waits on a delivery, so it costs only itself.
func TestAMalformedDeliveredMessageLeavesTheTurnAlone(test *testing.T) {
	var script []byte = []byte(fmt.Sprintf(
		`data: {"id":"evt_bad_delivery","created":1,"type":"session.inbox.delivered","data":"not an object"}`+"\n\n"+
			`data: {"id":"evt_succeeded","created":1,"type":"session.execution.succeeded","data":{"sessionID":%q}}`+"\n\n",
		"ses_bad_delivery"))
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_bad_delivery", script)
	var session agent.Session = startFakeSession(test, fake)
	defer session.Stop()
	var turn agent.Turn
	var err error
	turn, err = session.Ask("", "Hello.", nil)
	if err != nil {
		test.Fatalf("asking: %v", err)
	}
	if turn.Failed {
		test.Errorf("a malformed delivery failed the turn: %+v", turn)
	}
}

// TestCompactWaitsForTheCompactionsOutcome asks the session to compact, with
// instructions of what to keep, and checks the server received a compaction
// named for this request, and that Compact returns once the compaction ends.
// The fake refuses a body with fields OpenCode's compact does not take, as
// the server does, so instructions sent along would fail it.
func TestCompactWaitsForTheCompactionsOutcome(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact")
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var err error = session.Compact(context.Background(), "Keep the task's state.")
	if err != nil {
		test.Fatalf("compacting: %v", err)
	}
	var compacted []fakeCompaction = fake.compactedRequests()
	if len(compacted) != 1 {
		test.Fatalf("the session was compacted %d times, want once", len(compacted))
	}
	if compacted[0].SessionIdentifier != "ses_compact" {
		test.Errorf("the compaction was asked of %q, want ses_compact", compacted[0].SessionIdentifier)
	}
	if !strings.HasPrefix(compacted[0].Identifier, "msg_devteam_compact_") {
		test.Errorf("the compaction's id is %q, want a devteam compaction id", compacted[0].Identifier)
	}
}

// TestAFailedCompactionReturnsItsError asks the session to compact and has
// the server report a failure: Compact returns the server's message.
func TestAFailedCompactionReturnsItsError(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_failed")
	fake.failCompaction("Nothing to compact yet")
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var err error = session.Compact(context.Background(), "")
	if err == nil {
		test.Fatal("a failing compaction succeeded, want its error")
	}
	if !strings.Contains(err.Error(), "Nothing to compact yet") {
		test.Errorf("the compaction's error is %q, want the server's message", err)
	}
}

// TestACompactionIgnoresAnotherCompactionsOutcome has the server start and
// end a different compaction while this one waits to start, and checks the
// waiting Compact keeps waiting until its own compaction runs. A start that
// names another compaction after its own still does not end the wait.
func TestACompactionIgnoresAnotherCompactionsOutcome(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_mismatch")
	fake.holdCompaction()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var outcomes chan error = make(chan error, 1)
	var compact func() = func() {
		outcomes <- session.Compact(context.Background(), "")
	}
	go compact()
	waitForCompaction(test, fake)
	fake.broadcast(compactionStartedScript("ses_compact_mismatch", "msg_devteam_compact_other"))
	fake.broadcast(compactionEndedScript("ses_compact_mismatch"))
	fake.broadcast(compactionFailedScript("ses_compact_mismatch", "msg_devteam_compact_other", "another compaction failed"))
	var outcome error
	select {
	case outcome = <-outcomes:
		test.Fatalf("the compaction ended on another compaction's outcome: %v", outcome)
	case <-time.After(200 * time.Millisecond):
	}
	fake.startHeldCompaction()
	fake.broadcast(compactionStartedScript("ses_compact_mismatch", "msg_devteam_compact_other"))
	fake.endHeldCompaction(true, "")
	select {
	case outcome = <-outcomes:
		if outcome != nil {
			test.Fatalf("compacting: %v", outcome)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the compaction did not end")
	}
}

// TestAnUnreadableCompactionEventFailsTheCompaction holds a compaction open
// and has the server send a compaction event that cannot be read: Compact
// returns failed rather than waiting for an end it may never see.
func TestAnUnreadableCompactionEventFailsTheCompaction(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_unreadable")
	fake.holdCompaction()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var outcomes chan error = make(chan error, 1)
	var compact func() = func() {
		outcomes <- session.Compact(context.Background(), "")
	}
	go compact()
	waitForCompaction(test, fake)
	fake.broadcast([]byte(`data: {"id":"evt_bad_compaction","created":1,"type":"session.compaction.started","data":"not an object"}` + "\n\n"))
	var outcome error
	select {
	case outcome = <-outcomes:
		if outcome == nil || !strings.Contains(outcome.Error(), "could not read") {
			test.Errorf("compacting returned %v, want the unreadable event's failure", outcome)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the compaction did not end")
	}
}

// TestACompactionEndsWhenTheSessionStops holds a compaction open, stops the
// session while Compact waits, and checks Compact returns the session's end.
func TestACompactionEndsWhenTheSessionStops(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_stopping")
	fake.holdCompaction()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	var outcomes chan error = make(chan error, 1)
	var compact func() = func() {
		outcomes <- session.Compact(context.Background(), "")
	}
	go compact()
	waitForCompaction(test, fake)
	session.Stop()
	var outcome error
	select {
	case outcome = <-outcomes:
		if !errors.Is(outcome, ErrSessionEnded) {
			test.Errorf("compacting returned %v, want ErrSessionEnded", outcome)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the compaction did not end")
	}
}

// TestACompactionAlreadyRunningIsRefused holds one compaction open and asks
// for a second: it is refused, and the first still ends.
func TestACompactionAlreadyRunningIsRefused(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_running")
	fake.holdCompaction()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var outcomes chan error = make(chan error, 1)
	var compact func() = func() {
		outcomes <- session.Compact(context.Background(), "")
	}
	go compact()
	waitForCompaction(test, fake)
	fake.startHeldCompaction()
	var err error = session.Compact(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "already running") {
		test.Errorf("a second compaction returned %v, want a refusal", err)
	}
	fake.endHeldCompaction(true, "")
	var outcome error
	select {
	case outcome = <-outcomes:
		if outcome != nil {
			test.Fatalf("compacting: %v", outcome)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the compaction did not end")
	}
}

// TestACompactionReturnsWhenItsContextEnds holds a compaction open and gives
// Compact a context that ends: Compact returns the context's end.
func TestACompactionReturnsWhenItsContextEnds(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_context")
	fake.holdCompaction()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var err error = session.Compact(callContext, "")
	if !errors.Is(err, context.DeadlineExceeded) {
		test.Errorf("compacting returned %v, want the context's end", err)
	}
	fake.startHeldCompaction()
	fake.endHeldCompaction(true, "")
}

// TestCompactingAnEndedSessionFails stops the session and checks a compaction
// is told the session has ended.
func TestCompactingAnEndedSessionFails(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_compact_ended")
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	session.Stop()
	select {
	case <-session.streamEnded:
	case <-time.After(10 * time.Second):
		test.Fatal("the event stream did not end")
	}
	var err error = session.Compact(context.Background(), "")
	if !errors.Is(err, ErrSessionEnded) {
		test.Errorf("compacting an ended session returned %v, want ErrSessionEnded", err)
	}
}

// TestSteerAddsTheMessageToTheRunningTurn asks a question the fake holds
// open, steers a message in, and checks the turn that ends names it.
func TestSteerAddsTheMessageToTheRunningTurn(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer", []byte{})
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var answers chan answer = make(chan answer, 1)
	var ask func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "build it", nil)
		answers <- answer{turn: turn, err: err}
	}
	go ask()
	waitForQuestion(test, fake)
	var err error = session.Steer("origin", "steer-1", "also test it")
	if err != nil {
		test.Fatalf("steering: %v", err)
	}
	waitForSteered(test, session, "steer-1")
	fake.finishExecution()
	var got answer
	select {
	case got = <-answers:
		if got.err != nil {
			test.Fatalf("asking: %v", got.err)
		}
		var want []string = []string{"steer-1"}
		if !slices.Equal(got.turn.Steered, want) {
			test.Errorf("the turn answered %v, want %v", got.turn.Steered, want)
		}
		if len(got.turn.Unanswered) != 0 {
			test.Errorf("the turn gave up on %v, want none", got.turn.Unanswered)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the turn did not end")
	}
	var steered []fakeSteer = fake.steeredRequests()
	var wantSteer fakeSteer = fakeSteer{
		SessionIdentifier: "ses_steer", Identifier: "msg_steer-1", Text: "also test it", Delivery: "steer",
	}
	if !reflect.DeepEqual(steered, []fakeSteer{wantSteer}) {
		test.Errorf("the server was told %+v, want %+v", steered, wantSteer)
	}
	var cancelled []string
	if cancelled = fake.cancelledInbox(); len(cancelled) != 0 {
		test.Errorf("the fake's inbox was cancelled %v, want none", cancelled)
	}
}

// TestASteeredMessageTheTurnEndsWithoutIsCancelledAndUnanswered holds a
// steered message undelivered, ends the turn, and checks the turn gives up on
// it and the server's inbox no longer holds it.
func TestASteeredMessageTheTurnEndsWithoutIsCancelledAndUnanswered(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_held", []byte{})
	fake.holdSteers()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var answers chan answer = make(chan answer, 1)
	var ask func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "build it", nil)
		answers <- answer{turn: turn, err: err}
	}
	go ask()
	waitForQuestion(test, fake)
	var err error = session.Steer("origin", "steer-2", "also test it")
	if err != nil {
		test.Fatalf("steering: %v", err)
	}
	fake.finishExecution()
	var got answer
	select {
	case got = <-answers:
		if got.err != nil {
			test.Fatalf("asking: %v", got.err)
		}
		if len(got.turn.Steered) != 0 {
			test.Errorf("the turn answered %v, want none", got.turn.Steered)
		}
		var want []string = []string{"steer-2"}
		if !slices.Equal(got.turn.Unanswered, want) {
			test.Errorf("the turn gave up on %v, want %v", got.turn.Unanswered, want)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the turn did not end")
	}
	waitForCancel(test, fake, "msg_steer-2")
}

// TestASteerWhoseTurnEndedIsTakenBackOutOfTheInbox moves the turn past the
// point a message was written into before the post answers, and checks the
// post takes the message back out of the inbox rather than leaving it for the
// next turn. The turn that ended removed it once; the post must remove it
// again, because the server may have queued it after that removal.
func TestASteerWhoseTurnEndedIsTakenBackOutOfTheInbox(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_boundary", []byte{}, []byte{})
	fake.holdSteerResponses()
	defer fake.releaseSteerResponses()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var first chan answer = make(chan answer, 1)
	var askFirst func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "build it", nil)
		first <- answer{turn: turn, err: err}
	}
	go askFirst()
	waitForQuestion(test, fake)
	var steered chan error = make(chan error, 1)
	var steer func() = func() {
		steered <- session.Steer("origin", "steer-6", "also test it")
	}
	go steer()
	waitForSteerRequest(test, fake)
	fake.finishExecution()
	var finished answer
	select {
	case finished = <-first:
	case <-time.After(10 * time.Second):
		test.Fatal("the first turn did not end")
	}
	if finished.err != nil {
		test.Fatalf("asking: %v", finished.err)
	}
	var want []string = []string{"steer-6"}
	if !slices.Equal(finished.turn.Unanswered, want) {
		test.Errorf("the first turn gave up on %v, want %v", finished.turn.Unanswered, want)
	}
	waitForCancel(test, fake, "msg_steer-6")
	var cancelledBefore int = len(fake.cancelledInbox())
	var second chan answer = make(chan answer, 1)
	var askSecond func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "next", nil)
		second <- answer{turn: turn, err: err}
	}
	go askSecond()
	waitForQuestions(test, fake, 2)
	fake.releaseSteerResponses()
	var err error
	select {
	case err = <-steered:
	case <-time.After(10 * time.Second):
		test.Fatal("steering did not return")
	}
	if err != nil {
		test.Fatalf("steering: %v", err)
	}
	waitForCancelledCount(test, fake, cancelledBefore+1)
	fake.finishExecution()
	var next answer
	select {
	case next = <-second:
	case <-time.After(10 * time.Second):
		test.Fatal("the second turn did not end")
	}
	if next.err != nil {
		test.Fatalf("asking: %v", next.err)
	}
	if len(next.turn.Steered) != 0 {
		test.Errorf("the next turn named %v, want none", next.turn.Steered)
	}
}

// TestAnUnreadableDeliveryLeavesTheSteeredMessageUnanswered steers a message
// whose delivery notification cannot be read, and checks the turn ends with
// the message in Unanswered: unread, the delivery is not taken for one, so
// the runner answers the message itself rather than lose it.
func TestAnUnreadableDeliveryLeavesTheSteeredMessageUnanswered(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_unread", []byte{})
	fake.holdSteers()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var answers chan answer = make(chan answer, 1)
	var ask func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "build it", nil)
		answers <- answer{turn: turn, err: err}
	}
	go ask()
	waitForQuestion(test, fake)
	var err error = session.Steer("origin", "steer-8", "also test it")
	if err != nil {
		test.Fatalf("steering: %v", err)
	}
	fake.broadcast([]byte(`data: {"id":"evt_bad_delivery","created":1,"type":"session.inbox.delivered","data":"not an object"}` + "\n\n"))
	fake.finishExecution()
	var got answer
	select {
	case got = <-answers:
		if got.err != nil {
			test.Fatalf("asking: %v", got.err)
		}
		if len(got.turn.Steered) != 0 {
			test.Errorf("the turn answered %v, want none", got.turn.Steered)
		}
		if !slices.Equal(got.turn.Unanswered, []string{"steer-8"}) {
			test.Errorf("the turn gave up on %v, want [steer-8]", got.turn.Unanswered)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("the turn did not end")
	}
}

// TestALateSteerLeavesALaterTurnsSteerOfTheSameMessage answers a steer of
// an ended turn only once the next turn has steered the same message, and
// checks the late answer neither forgets nor takes out of the inbox the
// next turn's steer, which the next turn then takes up.
func TestALateSteerLeavesALaterTurnsSteerOfTheSameMessage(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_reused", []byte{}, []byte{})
	fake.holdSteerResponses()
	defer fake.releaseSteerResponses()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var first chan answer = make(chan answer, 1)
	var askFirst func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "build it", nil)
		first <- answer{turn: turn, err: err}
	}
	go askFirst()
	waitForQuestion(test, fake)
	var steered chan error = make(chan error, 2)
	var steer func() = func() {
		steered <- session.Steer("origin", "steer-9", "also test it")
	}
	go steer()
	waitForSteerRequest(test, fake)
	fake.finishExecution()
	select {
	case <-first:
	case <-time.After(10 * time.Second):
		test.Fatal("the first turn did not end")
	}
	waitForCancel(test, fake, "msg_steer-9")
	var cancelledBefore int = len(fake.cancelledInbox())
	var second chan answer = make(chan answer, 1)
	var askSecond func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "next", nil)
		second <- answer{turn: turn, err: err}
	}
	go askSecond()
	waitForQuestions(test, fake, 2)
	go steer()
	waitForSteerRequests(test, fake, 2)
	fake.releaseSteerResponses()
	for range 2 {
		var err error
		select {
		case err = <-steered:
			if err != nil {
				test.Fatalf("steering: %v", err)
			}
		case <-time.After(10 * time.Second):
			test.Fatal("steering did not return")
		}
	}
	waitForSteered(test, session, "steer-9")
	fake.finishExecution()
	var next answer
	select {
	case next = <-second:
	case <-time.After(10 * time.Second):
		test.Fatal("the second turn did not end")
	}
	if next.err != nil {
		test.Fatalf("asking: %v", next.err)
	}
	if !slices.Equal(next.turn.Steered, []string{"steer-9"}) || len(next.turn.Unanswered) != 0 {
		test.Errorf("the next turn took up %v and gave up on %v, want steer-9 taken up", next.turn.Steered, next.turn.Unanswered)
	}
	var cancelled []string
	if cancelled = fake.cancelledInbox(); len(cancelled) != cancelledBefore {
		test.Errorf("the inbox was cleared of %v after the first turn, want the next turn's steer left", cancelled[cancelledBefore:])
	}
}

// TestSteerRefusesWithNoRunningTurn checks a message is not written into a
// session with no turn to take it up.
func TestSteerRefusesWithNoRunningTurn(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_idle")
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var err error = session.Steer("origin", "steer-3", "also test it")
	if err == nil {
		test.Fatal("steering with no running turn succeeded, want a refusal")
	}
	var steered []fakeSteer
	if steered = fake.steeredRequests(); len(steered) != 0 {
		test.Errorf("the server was told %+v, want nothing", steered)
	}
}

// TestSteeringTheSameMessageTwiceIsRefused holds one steered message
// undelivered and steers the same id again: the second is refused.
func TestSteeringTheSameMessageTwiceIsRefused(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_twice", []byte{})
	fake.holdSteers()
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	defer session.Stop()
	var answers chan answer = make(chan answer, 1)
	var ask func() = func() {
		var turn agent.Turn
		var err error
		turn, err = session.Ask("origin", "build it", nil)
		answers <- answer{turn: turn, err: err}
	}
	go ask()
	waitForQuestion(test, fake)
	var err error = session.Steer("origin", "steer-5", "first")
	if err != nil {
		test.Fatalf("steering: %v", err)
	}
	err = session.Steer("origin", "steer-5", "second")
	if err == nil || !strings.Contains(err.Error(), "already steered") {
		test.Errorf("steering the same message twice returned %v, want a refusal", err)
	}
	fake.finishExecution()
	select {
	case <-answers:
	case <-time.After(10 * time.Second):
		test.Fatal("the turn did not end")
	}
	waitForCancel(test, fake, "msg_steer-5")
}

// TestSteerAfterTheSessionStopsIsRefused stops the session and checks a
// message is told the session has ended.
func TestSteerAfterTheSessionStopsIsRefused(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_steer_stopped")
	var session *OpenCodeSession = startFakeOpenCodeSession(test, fake)
	session.Stop()
	var err error = session.Steer("origin", "steer-4", "also test it")
	if !errors.Is(err, ErrSessionEnded) {
		test.Errorf("steering a stopped session returned %v, want ErrSessionEnded", err)
	}
}

// waitForQuestions waits until the fake server has received want prompts.
func waitForQuestions(test *testing.T, fake *fakeOpenCode, want int) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for len(fake.askedQuestions()) < want {
		if time.Now().After(deadline) {
			test.Fatalf("the session was asked %d questions, want %d", len(fake.askedQuestions()), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForSteered waits until the running turn names id among the messages
// steered into it.
func waitForSteered(test *testing.T, session *OpenCodeSession, identifier string) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for {
		session.stateMutex.Lock()
		var steered bool = slices.Contains(session.current.Steered, identifier)
		session.stateMutex.Unlock()
		if steered {
			return
		}
		if time.Now().After(deadline) {
			test.Fatalf("the message %s was never steered into the turn", identifier)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForSteerRequest waits until the fake server has received a steered
// message.
func waitForSteerRequest(test *testing.T, fake *fakeOpenCode) {
	test.Helper()
	waitForSteerRequests(test, fake, 1)
}

// waitForSteerRequests waits until the fake server has received want steer
// requests.
func waitForSteerRequests(test *testing.T, fake *fakeOpenCode, want int) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for len(fake.steeredRequests()) < want {
		if time.Now().After(deadline) {
			test.Fatal("the session was never steered")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForCompaction waits until the fake server has received a compaction.
func waitForCompaction(test *testing.T, fake *fakeOpenCode) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for len(fake.compactedRequests()) == 0 {
		if time.Now().After(deadline) {
			test.Fatal("the session was never compacted")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForCancel waits until the fake server has been asked to remove inboxIdentifier
// from its inbox.
func waitForCancel(test *testing.T, fake *fakeOpenCode, inboxIdentifier string) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for !slices.Contains(fake.cancelledInbox(), inboxIdentifier) {
		if time.Now().After(deadline) {
			test.Fatalf("the message %s was never removed from the inbox", inboxIdentifier)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForCancelledCount waits until the fake server has been asked to remove
// want messages from its inbox.
func waitForCancelledCount(test *testing.T, fake *fakeOpenCode, want int) {
	test.Helper()
	var deadline time.Time = time.Now().Add(10 * time.Second)
	for len(fake.cancelledInbox()) < want {
		if time.Now().After(deadline) {
			test.Fatalf("the post's inbox removal was never sent: the inbox was cleared %d times, want %d", len(fake.cancelledInbox()), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startFakeOpenCodeSession starts a session against fake and returns it as
// the concrete session, so a test can call the optional controls it offers.
func startFakeOpenCodeSession(test *testing.T, fake *fakeOpenCode) *OpenCodeSession {
	test.Helper()
	return startFakeSession(test, fake).(*OpenCodeSession)
}
