// Tests of event handlers by type (docs/botkit-design.md, acceptance
// criterion 14), on the bot's account in memory and a provider recording
// every call.

package botkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// handled records the events an EventHandler was given, one running at
// a time or not, holding each while hold is open.
type handled struct {
	lock    sync.Mutex
	events  []Event
	data    []string
	running int
	most    int
	hold    chan struct{}
	cut     int
	fail    error
}

// handle records the event, waiting while held.
func (record *handled) handle(callContext context.Context, personal *Session, event Event) error {
	record.lock.Lock()
	record.events = append(record.events, event)
	record.data = append(record.data, string(personal.Data()))
	record.running++
	record.most = max(record.most, record.running)
	var hold chan struct{} = record.hold
	record.lock.Unlock()
	var release func() = func() {
		record.lock.Lock()
		record.running--
		record.lock.Unlock()
	}
	defer release()
	if event.From != personal.Account() {
		return errors.New("another person's session")
	}
	if hold != nil {
		select {
		case <-hold:
		case <-callContext.Done():
			record.lock.Lock()
			record.cut++
			record.lock.Unlock()
			return callContext.Err()
		}
	}
	time.Sleep(time.Millisecond)
	return record.fail
}

// requests are the requests of the events recorded, in order.
func (record *handled) requests() []string {
	record.lock.Lock()
	defer record.lock.Unlock()
	var requests []string
	var each Event
	for _, each = range record.events {
		requests = append(requests, each.Request)
	}
	return requests
}

// cutShort is how many events were cut short.
func (record *handled) cutShort() int {
	record.lock.Lock()
	defer record.lock.Unlock()
	return record.cut
}

// from is how many of person's events were recorded.
func (record *handled) from(person string) int {
	record.lock.Lock()
	defer record.lock.Unlock()
	var count int
	var each Event
	for _, each = range record.events {
		if each.From == person {
			count++
		}
	}
	return count
}

// answerOf is person's app's answer to request, in their chat.
func answerOf(person string, request string) botropolis.InboxEvent {
	return botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: person, Conversation: person, Request: request}
}

// result is alice's app's answer to request, in her chat.
func result(request string) botropolis.InboxEvent {
	return botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: alice, Conversation: alice, Request: request, Output: json.RawMessage(`{"ok":1}`)}
}

// TestAnAnswerReachesItsHandlerWhileMessagesWaitsForIt has alice's
// Messages call wait for her app's answer, as the tour waits: the answer
// reaches its handler while Messages still runs, which lets it return.
func TestAnAnswerReachesItsHandlerWhileMessagesWaitsForIt(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	handler.hold = make(chan struct{})
	var answered *handled = &handled{}
	var deliver EventHandler = func(callContext context.Context, personal *Session, event Event) error {
		close(handler.hold)
		return answered.handle(callContext, personal, event)
	}
	start(test, bot, handler, passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: deliver}})
	bot.give(message(alice, "show me where Settings is"))
	<-handler.started
	bot.give(result("r-open"))
	eventually(test, "both done", func() bool { return bot.donePosition() == 2 })
	if !slices.Equal(answered.requests(), []string{"r-open"}) || len(handler.callsOf("Messages")) != 1 || handler.cut[alice] {
		test.Errorf("handler %v, Messages %+v", answered.requests(), handler.callsOf("Messages"))
	}
	var each Event = answered.events[0]
	if each.Type != MessageCapabilityResult || each.From != alice || string(each.Output) != `{"ok":1}` {
		test.Errorf("event %+v", each)
	}
}

// TestHandledEventsAreNotCountedAmongThePersonsMessages gives alice's
// handler four answers past a cap of two messages a minute: all four
// reach it, and her next message still reaches Messages.
func TestHandledEventsAreNotCountedAmongThePersonsMessages(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var answered *handled = &handled{}
	start(test, bot, handler, passing(alice), Config{Limits: LimitConfig{MessagesPerMinute: 2}, Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	var round int
	for round = 0; round < 4; round++ {
		bot.give(result("r"))
	}
	bot.give(message(alice, "hi"))
	eventually(test, "all done", func() bool { return bot.donePosition() == 5 })
	if len(answered.requests()) != 4 || len(handler.callsOf("Messages")) != 1 || slices.Contains(bot.sendsTo(alice), DefaultTooFast) {
		test.Errorf("handled %d, Messages %+v, sent %v", len(answered.requests()), handler.callsOf("Messages"), bot.sendsTo(alice))
	}
}

// TestOneTypesEventsRunInOrderOneAtATime gives alice's handler five
// answers at once: it gets them in order, never two at a time.
func TestOneTypesEventsRunInOrderOneAtATime(test *testing.T) {
	var bot *account = newAccount()
	var answered *handled = &handled{}
	start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	var want []string = []string{"r0", "r1", "r2", "r3", "r4"}
	var request string
	for _, request = range want {
		bot.give(result(request))
	}
	eventually(test, "all done", func() bool { return bot.donePosition() == 5 })
	answered.lock.Lock()
	var most int = answered.most
	answered.lock.Unlock()
	if !slices.Equal(answered.requests(), want) || most != 1 {
		test.Errorf("handled %v, at most %d at once", answered.requests(), most)
	}
}

// TestHandleRegistersReplacesAndRemovesDuringRun starts with no handler,
// so an answer reaches Messages; registers one during Run, which takes
// the next; replaces it; then removes it, the answers going to Messages
// again.
func TestHandleRegistersReplacesAndRemovesDuringRun(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	bot.give(result("r-before"))
	eventually(test, "the first done", func() bool { return bot.donePosition() == 1 })
	var first *handled = &handled{}
	var second *handled = &handled{}
	var err error
	if err = run.kit.Handle(MessageCapabilityResult, first.handle); err != nil {
		test.Fatal(err)
	}
	bot.give(result("r-first"))
	eventually(test, "the second done", func() bool { return bot.donePosition() == 2 })
	if err = run.kit.Handle(MessageCapabilityResult, second.handle); err != nil {
		test.Fatal(err)
	}
	bot.give(result("r-second"))
	eventually(test, "the third done", func() bool { return bot.donePosition() == 3 })
	if err = run.kit.Handle(MessageCapabilityResult, nil); err != nil {
		test.Fatal(err)
	}
	bot.give(result("r-after"))
	eventually(test, "the fourth done", func() bool { return bot.donePosition() == 4 })
	var reached []string
	var each call
	for _, each = range handler.callsOf("Messages") {
		reached = append(reached, each.texts...)
	}
	if !slices.Equal(first.requests(), []string{"r-first"}) || !slices.Equal(second.requests(), []string{"r-second"}) || !slices.Equal(reached, []string{"capability_result r-before", "capability_result r-after"}) {
		test.Errorf("first %v, second %v, Messages %v", first.requests(), second.requests(), reached)
	}
}

// TestATypeBotkitHandlesItselfIsRefused registers a handler for each type
// botkit handles itself, in Config.Events and with Handle: each refused.
func TestATypeBotkitHandlesItselfIsRefused(test *testing.T) {
	var good Config = Config{Profile: "p", CLI: "botropolis", Password: "x", Gate: "https://provider.test/gate", SealKey: sealKey}
	var answered *handled = &handled{}
	var kit *Kit
	var err error
	if kit, err = New(good, newProvider()); err != nil {
		test.Fatal(err)
	}
	var owned string
	for _, owned = range []string{"", botropolis.EventMessage, botropolis.EventContactAccepted, botropolis.EventContactRemoved, botropolis.EventOversized} {
		var bad Config = good
		bad.Events = map[string]EventHandler{owned: answered.handle}
		if _, err = New(bad, newProvider()); !errors.Is(err, errOwnedType) {
			test.Errorf("Config.Events[%q]: %v", owned, err)
		}
		if err = kit.Handle(owned, answered.handle); !errors.Is(err, errOwnedType) {
			test.Errorf("Handle(%q): %v", owned, err)
		}
	}
	var fine Config = good
	fine.Events = map[string]EventHandler{MessageCapabilityResult: answered.handle, MessageCapabilityProgress: answered.handle}
	if _, err = New(fine, newProvider()); err != nil {
		test.Errorf("capability handlers refused: %v", err)
	}
}

// TestAHandlersErrorIsLoggedAndTold has alice's handler fail: the error is
// logged with her account and she is told, as a Messages error is.
func TestAHandlersErrorIsLoggedAndTold(test *testing.T) {
	var bot *account = newAccount()
	var answered *handled = &handled{fail: errors.New("the tour broke")}
	var written *lockedLog = &lockedLog{}
	start(test, bot, newProvider(), passing(alice), Config{Log: slog.New(slog.NewTextHandler(written, nil)), Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(result("r"))
	eventually(test, "told", func() bool { return slices.Contains(bot.sendsTo(alice), DefaultFailed) })
	var loggedWithHerAccount func() bool = func() bool {
		return bytes.Contains([]byte(written.String()), []byte("the tour broke")) && bytes.Contains([]byte(written.String()), []byte(alice))
	}
	eventually(test, "logged", loggedWithHerAccount)
}

// TestAnEventInAGroupOrTheBotsOwnIsLeft gives a registered type's event
// in a group, one naming no conversation, and one from the bot itself in
// its own chat, which only the bot's own check stops: none reaches the
// handler nor Messages, and all are done.
func TestAnEventInAGroupOrTheBotsOwnIsLeft(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var answered *handled = &handled{}
	start(test, bot, handler, passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: carol, Conversation: "group-1", Request: "r-group"})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: carol, Request: "r-nowhere"})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: botAccountIdentifier, Conversation: botAccountIdentifier, Request: "r-self"})
	eventually(test, "all done", func() bool { return bot.donePosition() == 3 })
	if len(answered.requests()) != 0 || len(handler.callsOf("Messages")) != 0 {
		test.Errorf("handled %v, Messages %+v", answered.requests(), handler.callsOf("Messages"))
	}
}

// TestRemovingTheBotDropsTheQueuedEvents has alice remove the bot while
// her handler runs and two answers wait: the running one is cut short,
// the waiting ones never reach it, and every event is done.
func TestRemovingTheBotDropsTheQueuedEvents(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	var answered *handled = &handled{hold: make(chan struct{})}
	start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(result("r-running"))
	eventually(test, "running", func() bool { return len(answered.requests()) == 1 })
	bot.give(result("r-waiting-1"))
	bot.give(result("r-waiting-2"))
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "all done", func() bool { return bot.donePosition() == 4 })
	answered.lock.Lock()
	var cut int = answered.cut
	answered.lock.Unlock()
	if cut != 1 || !slices.Equal(answered.requests(), []string{"r-running"}) {
		test.Errorf("cut %d, handled %v", cut, answered.requests())
	}
	close(answered.hold)
}

// releasing is an EventHandler that waits, whatever its context, until
// release is closed, marking started as it begins.
type releasing struct {
	started chan struct{}
	release chan struct{}
}

// handle waits for release.
func (waiting releasing) handle(context.Context, *Session, Event) error {
	waiting.started <- struct{}{}
	<-waiting.release
	return nil
}

// TestRunWaitsForARunningHandler stops Run while alice's handler runs
// and does not heed its context: Run returns only once it has.
func TestRunWaitsForARunningHandler(test *testing.T) {
	var bot *account = newAccount()
	var waiting releasing = releasing{started: make(chan struct{}, 1), release: make(chan struct{})}
	var run running = start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: waiting.handle}})
	bot.give(result("r"))
	<-waiting.started
	run.stop()
	select {
	case <-run.done:
		test.Fatal("Run returned while a handler ran")
	case <-time.After(100 * time.Millisecond):
	}
	close(waiting.release)
	<-run.done
}

// TestAQuietLaneIsUnloadedAndKeepsNoData has alice's handler run once
// with a short quiet period and room for one person's events of a type:
// bob's answer is handled only once Run's own sweep has unloaded hers,
// and botkit holds none of her data for it; her events load again once
// his are unloaded, and her removal cuts the one running short.
func TestAQuietLaneIsUnloadedAndKeepsNoData(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`}
	var answered *handled = &handled{}
	var run running = start(test, bot, newProvider(), passing(alice), Config{Sessions: SessionConfig{MostLoaded: 1, QuietAfter: 5 * time.Millisecond}, Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(result("r-first"))
	eventually(test, "the first done", func() bool { return bot.donePosition() == 1 })
	var untilHandled func(person string) = func(person string) {
		var before int = answered.from(person)
		var tries int
		for tries = 0; answered.from(person) == before; tries++ {
			if tries == 1000 {
				test.Fatalf("never handled: %s", person)
			}
			var given int64 = bot.donePosition()
			bot.give(answerOf(person, fmt.Sprintf("r-%d", tries)))
			eventually(test, "taken", func() bool { return bot.donePosition() > given || answered.from(person) > before })
		}
	}
	untilHandled(bob)
	var kept bool
	run.kit.lock.Lock()
	_, kept = run.kit.data[alice]
	run.kit.lock.Unlock()
	if kept {
		test.Error("a lane kept her data")
	}
	answered.lock.Lock()
	answered.hold = make(chan struct{})
	answered.lock.Unlock()
	untilHandled(alice)
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "hers cut short", func() bool { return answered.cutShort() == 1 })
}

// TestRemovingOnePersonLeavesAnotherWhoseAccountBeginsTheSame holds an answer
// of alice's and one of an account whose account ID begins with hers: removing
// alice cuts hers short and leaves theirs running.
func TestRemovingOnePersonLeavesAnotherWhoseAccountBeginsTheSame(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	var longer string = alice + "a1"
	var answered *handled = &handled{hold: make(chan struct{})}
	start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(result("r-alice"))
	bot.give(answerOf(longer, "r-longer"))
	eventually(test, "both running", func() bool { return len(answered.requests()) == 2 })
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "hers cut short", func() bool { return answered.cutShort() == 1 })
	close(answered.hold)
	eventually(test, "all done", func() bool { return bot.donePosition() == 3 })
	if answered.cutShort() != 1 {
		test.Errorf("%d cut short", answered.cutShort())
	}
}

// TestAHandlerIsGivenTheDataBotkitHolds holds alice's data in botkit and
// other data in her chat: her handler's Session has what botkit holds,
// her chat never read.
func TestAHandlerIsGivenTheDataBotkitHolds(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":2}`}
	var answered *handled = &handled{}
	var run running = start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	run.kit.lock.Lock()
	run.kit.data[alice] = known{data: json.RawMessage(`{"user":1}`)}
	run.kit.lock.Unlock()
	bot.give(result("r1"))
	eventually(test, "done", func() bool { return bot.donePosition() == 1 })
	answered.lock.Lock()
	var data []string = answered.data
	answered.lock.Unlock()
	if !slices.Equal(data, []string{`{"user":1}`}) || bot.triesOf("read trace") != 0 {
		test.Errorf("data %v after %d reads", data, bot.triesOf("read trace"))
	}
}

// TestAFailedDataReadIsTriedAgain has the read of alice's data from her
// chat fail twice: it is tried again, and her handler is given it.
func TestAFailedDataReadIsTriedAgain(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`}
	bot.fail("read trace", 2)
	var answered *handled = &handled{}
	start(test, bot, newProvider(), passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(result("r1"))
	eventually(test, "done", func() bool { return bot.donePosition() == 1 })
	answered.lock.Lock()
	var data []string = answered.data
	answered.lock.Unlock()
	if !slices.Equal(data, []string{`{"user":9}`}) || bot.triesOf("read trace") != 3 {
		test.Errorf("data %v after %d reads", data, bot.triesOf("read trace"))
	}
}

// TestAQueuedEventKeepsTheHandlerItArrivedWith queues an answer behind a
// running one, then replaces the handler: the queued answer still goes
// to the handler it arrived with, the next to the new one.
func TestAQueuedEventKeepsTheHandlerItArrivedWith(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var first *handled = &handled{hold: make(chan struct{})}
	var second *handled = &handled{}
	var run running = start(test, bot, handler, passing(alice), Config{Events: map[string]EventHandler{MessageCapabilityResult: first.handle}})
	bot.give(result("r1"))
	eventually(test, "the first running", func() bool { return len(first.requests()) == 1 })
	bot.give(result("r2"))
	// bob's message is handled after r2 is queued, in the inbox's order
	bot.give(message(bob, "hi"))
	<-handler.started
	var err error
	if err = run.kit.Handle(MessageCapabilityResult, second.handle); err != nil {
		test.Fatal(err)
	}
	close(first.hold)
	bot.give(result("r3"))
	eventually(test, "all done", func() bool { return bot.donePosition() == 4 })
	if !slices.Equal(first.requests(), []string{"r1", "r2"}) || !slices.Equal(second.requests(), []string{"r3"}) {
		test.Errorf("first %v, second %v", first.requests(), second.requests())
	}
}

// TestALaneWithNoRoomIsToldAndHandled loads the most lanes, alice's, then
// gives bob an answer: he is told the bot is busy, and his event, never
// handled, is done once alice's is.
func TestALaneWithNoRoomIsToldAndHandled(test *testing.T) {
	var bot *account = newAccount()
	var answered *handled = &handled{hold: make(chan struct{})}
	start(test, bot, newProvider(), passing(alice), Config{Sessions: SessionConfig{MostLoaded: 1}, Events: map[string]EventHandler{MessageCapabilityResult: answered.handle}})
	bot.give(result("r-alice"))
	eventually(test, "alice's running", func() bool { return len(answered.requests()) == 1 })
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: bob, Conversation: bob, Request: "r-bob"})
	eventually(test, "bob told", func() bool { return slices.Contains(bot.sendsTo(bob), DefaultBusy) })
	close(answered.hold)
	eventually(test, "both done", func() bool { return bot.donePosition() == 2 })
	if slices.Contains(answered.requests(), "r-bob") {
		test.Errorf("handled %v", answered.requests())
	}
}
