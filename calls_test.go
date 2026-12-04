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

// TestOnlyTheLatestCallsAreKept makes one more call than are kept: the
// oldest can no longer be cancelled, the newest can.
func TestOnlyTheLatestCallsAreKept(test *testing.T) {
	var book *callBook = newCallBook()
	var round int
	for round = 0; round <= mostOpenCalls; round++ {
		book.made(alice, fmt.Sprintf("request-%d", round))
	}
	if len(book.open[alice]) != mostOpenCalls || book.holds(alice, "request-0") || !book.holds(alice, "request-1") || !book.holds(alice, fmt.Sprintf("request-%d", mostOpenCalls)) {
		test.Errorf("kept %d: %v", len(book.open[alice]), book.open[alice])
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
