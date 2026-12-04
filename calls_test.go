// Tests of Session.Cancel and History's skipped answers and cap
// (docs/botkit-design.md, acceptance criterion 15), on the bot's account
// in memory.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// TestCancelCancelsOnlyThePersonsOwnUnansweredCall has alice's and bob's
// sessions each call their app: alice's Cancel refuses bob's request and
// one never made, cancels her own once, and refuses it again; a failed
// cancel leaves the call to be cancelled again.
func TestCancelCancelsOnlyThePersonsOwnUnansweredCall(test *testing.T) {
	var bot *account = newAccount()
	var book *callBook = newCallBook()
	var hers *Session = &Session{account: alice, bot: bot, calls: book}
	var his *Session = &Session{account: bob, bot: bot, calls: book}
	var callContext context.Context = context.Background()
	var herRequest, hisRequest string
	var err error
	if herRequest, err = hers.CallCapability(callContext, "editor_open", nil); err != nil {
		test.Fatal(err)
	}
	if hisRequest, err = his.CallCapability(callContext, "editor_open", nil); err != nil {
		test.Fatal(err)
	}
	if err = hers.Cancel(callContext, hisRequest); !errors.Is(err, errNotThisPersonsCall) {
		test.Errorf("bob's request: %v", err)
	}
	if err = hers.Cancel(callContext, "request-never"); !errors.Is(err, errNotThisPersonsCall) {
		test.Errorf("a request never made: %v", err)
	}
	bot.fail("cancel", 1)
	if err = hers.Cancel(callContext, herRequest); err == nil {
		test.Fatal("a failed cancel told no error")
	}
	if err = hers.Cancel(callContext, herRequest); err != nil {
		test.Fatalf("her own request, again after a failure: %v", err)
	}
	if err = hers.Cancel(callContext, herRequest); !errors.Is(err, errNotThisPersonsCall) {
		test.Errorf("cancelled twice: %v", err)
	}
	if !slices.Equal(bot.cancelled, []string{herRequest}) {
		test.Errorf("cancelled %v", bot.cancelled)
	}
	if err = his.Cancel(callContext, hisRequest); err != nil || !slices.Equal(bot.cancelled, []string{herRequest, hisRequest}) {
		test.Errorf("bob's own: %v, cancelled %v", err, bot.cancelled)
	}
}

// TestAnAnsweredCallOrARemovedPersonsIsNotCancelled makes three calls on
// alice's app during Run: the first's result comes, bob's result for the
// second's request comes, and a result in a group for the third's; then
// alice removes the bot. Only the second and third were cancellable
// before the removal, and none after it.
func TestAnAnsweredCallOrARemovedPersonsIsNotCancelled(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	var run running = start(test, bot, newProvider(), passing(alice), Config{})
	var hers *Session = &Session{account: alice, bot: bot, calls: run.kit.calls}
	var callContext context.Context = context.Background()
	var requests []string
	var round int
	for round = 0; round < 3; round++ {
		var request string
		var err error
		if request, err = hers.CallCapability(callContext, "inspect_open", nil); err != nil {
			test.Fatal(err)
		}
		requests = append(requests, request)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: alice, Conversation: alice, Request: requests[0], Output: json.RawMessage(`{}`)})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: bob, Conversation: bob, Request: requests[1], Output: json.RawMessage(`{}`)})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: alice, Conversation: "group-1", Request: requests[2], Output: json.RawMessage(`{}`)})
	eventually(test, "the results done", func() bool { return bot.donePosition() == 3 })
	if run.kit.calls.holds(alice, requests[0]) || !run.kit.calls.holds(alice, requests[1]) || !run.kit.calls.holds(alice, requests[2]) {
		test.Errorf("held after the results: %v", run.kit.calls.open[alice])
	}
	var err error
	if err = hers.Cancel(callContext, requests[0]); !errors.Is(err, errNotThisPersonsCall) {
		test.Errorf("an answered call: %v", err)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "the removal done", func() bool { return bot.donePosition() == 4 })
	var request string
	for _, request = range requests[1:] {
		if err = hers.Cancel(callContext, request); !errors.Is(err, errNotThisPersonsCall) {
			test.Errorf("a removed person's call %s: %v", request, err)
		}
	}
	if len(bot.cancelled) != 0 {
		test.Errorf("cancelled %v", bot.cancelled)
	}
}

// TestOnlyTheLatestCallsAreKept makes 65 calls: only the latest 64 are
// kept, so the oldest can no longer be cancelled, the newest can.
func TestOnlyTheLatestCallsAreKept(test *testing.T) {
	var book *callBook = newCallBook()
	var round int
	for round = 0; round < 65; round++ {
		book.made(alice, fmt.Sprintf("request-%d", round))
	}
	if len(book.open[alice]) != 64 || book.holds(alice, "request-0") || !book.holds(alice, "request-1") || !book.holds(alice, "request-64") {
		test.Errorf("kept %d: %v", len(book.open[alice]), book.open[alice])
	}
}

// TestACancelUnderWayIsTheOnlyOne holds alice's Cancel of a call at the
// CLI: a second Cancel of it is refused without reaching the CLI. Then a
// cancel that fails while the call's result comes, or while alice
// removes the bot, leaves nothing to cancel again.
func TestACancelUnderWayIsTheOnlyOne(test *testing.T) {
	var bot *account = newAccount()
	var book *callBook = newCallBook()
	var hers *Session = &Session{account: alice, bot: bot, calls: book}
	var callContext context.Context = context.Background()
	var cancelHeld func(request string, meanwhile func()) error = func(request string, meanwhile func()) error {
		bot.cancelHold = make(chan struct{})
		var tried int = bot.cancelTries()
		var outcome chan error = make(chan error, 1)
		go func() { outcome <- hers.Cancel(callContext, request) }()
		eventually(test, "the cancel at the CLI", func() bool { return bot.cancelTries() == tried+1 })
		meanwhile()
		close(bot.cancelHold)
		return <-outcome
	}
	var requests []string
	var round int
	for round = 0; round < 3; round++ {
		var request string
		var err error
		if request, err = hers.CallCapability(callContext, "inspect_open", nil); err != nil {
			test.Fatal(err)
		}
		requests = append(requests, request)
	}
	var cancelAgain func() = func() {
		var second error = hers.Cancel(callContext, requests[0])
		if !errors.Is(second, errNotThisPersonsCall) {
			test.Errorf("a second cancel while one is under way: %v", second)
		}
	}
	var err error = cancelHeld(requests[0], cancelAgain)
	if err != nil || bot.cancelTries() != 1 || !slices.Equal(bot.cancelled, []string{requests[0]}) {
		test.Errorf("the first cancel: %v, tried %d, cancelled %v", err, bot.cancelTries(), bot.cancelled)
	}
	bot.fail("cancel", 2)
	if err = cancelHeld(requests[1], func() { book.ended(alice, requests[1]) }); err == nil {
		test.Error("a failed cancel told no error")
	}
	if err = cancelHeld(requests[2], func() { book.forget(alice) }); err == nil {
		test.Error("a failed cancel told no error")
	}
	bot.cancelHold = nil
	var request string
	for _, request = range requests[1:] {
		if err = hers.Cancel(callContext, request); !errors.Is(err, errNotThisPersonsCall) {
			test.Errorf("%s, answered or forgotten during a failed cancel: %v", request, err)
		}
	}
	if bot.cancelTries() != 3 {
		test.Errorf("tried %d", bot.cancelTries())
	}
}

// TestAResultBeforeTheCallIsRecordedLeavesItAnswered has the result of
// alice's call come before CallCapability returns: the call is not
// recorded as unanswered, and Cancel refuses it.
func TestAResultBeforeTheCallIsRecordedLeavesItAnswered(test *testing.T) {
	var bot *account = newAccount()
	var book *callBook = newCallBook()
	var hers *Session = &Session{account: alice, bot: bot, calls: book}
	bot.beforeReturning = func(request string) { book.ended(alice, request) }
	var request string
	var err error
	if request, err = hers.CallCapability(context.Background(), "inspect_open", nil); err != nil {
		test.Fatal(err)
	}
	if book.holds(alice, request) || len(book.early[alice]) != 0 {
		test.Errorf("open %v, early %v", book.open[alice], book.early[alice])
	}
	if err = hers.Cancel(context.Background(), request); !errors.Is(err, errNotThisPersonsCall) || len(bot.cancelled) != 0 {
		test.Errorf("an answered call: %v, cancelled %v", err, bot.cancelled)
	}
}

// TestHistoryMarksASkippedAnswerAndReadsAtMostAThousand reads alice's
// chat holding an answer that skipped its question and one that picked:
// only the first is Skipped; a count past 1000 reads 1000.
func TestHistoryMarksASkippedAnswerAndReadsAtMostAThousand(test *testing.T) {
	var bot *account = newAccount()
	bot.history[alice] = []botropolis.HistoryMessage{
		{Hash: "q", From: botAccountIdentifier, Type: MessageQuestion, Text: "Which?", Options: []json.RawMessage{json.RawMessage(`"Mac"`)}},
		{Hash: "skip", From: alice, Type: MessageAnswer, Skipped: true},
		{Hash: "pick", From: alice, Type: MessageAnswer, Picked: []string{"Mac"}},
	}
	var personal *Session = &Session{account: alice, bot: bot, calls: newCallBook()}
	var read []Message
	var err error
	if read, err = personal.History(context.Background(), 100000); err != nil {
		test.Fatal(err)
	}
	if len(read) != 3 || read[0].Skipped || !read[1].Skipped || read[2].Skipped || !slices.Equal(read[2].Picked, []string{"Mac"}) {
		test.Errorf("read %+v", read)
	}
	if !slices.Equal(bot.latestRead, []int{1000}) || largestHistory != 1000 {
		test.Errorf("asked for %v", bot.latestRead)
	}
}

// TestATypeHandlersSessionCallsAndCancels has a handler for alice's
// progress events call her app and cancel that call from its own
// Session: both work, and the cancel reaches the CLI.
func TestATypeHandlersSessionCallsAndCancels(test *testing.T) {
	var bot *account = newAccount()
	var outcome chan error = make(chan error, 1)
	var callAndCancel EventHandler = func(callContext context.Context, personal *Session, _ Event) error {
		var request string
		var err error
		if request, err = personal.CallCapability(callContext, "inspect_open", nil); err == nil {
			err = personal.Cancel(callContext, request)
		}
		outcome <- err
		return nil
	}
	start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityProgress: callAndCancel}})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityProgress, From: alice, Conversation: alice, Request: "earlier"})
	var err error = <-outcome
	if err != nil || len(bot.cancelled) != 1 {
		test.Errorf("from a handler's session: %v, cancelled %v", err, bot.cancelled)
	}
}
