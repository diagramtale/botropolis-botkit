// Tests of botkit's provisioning, account isolation and termination
// (docs/botkit-design.md, acceptance criteria 3, 4 and 5), on the bot's account
// in memory and a provider recording every call.

package botkit

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/providerdata"
)

// passing is a gate whose every answer passes for person, having
// gathered `{"plan":"pro"}`.
func passing(person string) *gateStandIn {
	return &gateStandIn{checked: botropolis.GateChecked{Passed: true, Account: person, Gathered: json.RawMessage(`{"plan":"pro"}`)}}
}

// answer posts an answer to the kit's gate, answering what it said.
func answer(test *testing.T, kit *Kit) string {
	test.Helper()
	var recorder *httptest.ResponseRecorder = httptest.NewRecorder()
	kit.GateHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/answer", bytes.NewBufferString(`{"signed":"answer"}`)))
	if recorder.Code != http.StatusOK {
		test.Fatalf("the answer: %d %s", recorder.Code, recorder.Body.String())
	}
	return strings.TrimSpace(recorder.Body.String())
}

// TestAPersonLetInIsAllowlistedAndGreetedWithTheirData passes the gate:
// the provider judges what was gathered, the person is put on the
// allowlist and the pass names the bot; once they add the bot, Admitted
// is called with a session whose Data is what Validate returned, kept in
// their chat, so after a restart their next message's session has it too.
func TestAPersonLetInIsAllowlistedAndGreetedWithTheirData(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	var said string = answer(test, run.kit)
	if !strings.HasPrefix(said, `{"passed":true,"bot":"`+botAccountIdentifier+`","contacts":["`+botAccountIdentifier+`"],"bundle":null,"provider_data":{"payload":`) {
		test.Errorf("the pass: %s", said)
	}
	if !bot.allowed(alice) {
		test.Error("the person is not on the allowlist")
	}
	var validated []call = handler.callsOf("Validate")
	if len(validated) != 1 || validated[0].account != alice || validated[0].data != `{"plan":"pro"}` {
		test.Errorf("Validate: %+v", validated)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	var admitted call = handler.callsOf("Admitted")[0]
	if admitted.account != alice || admitted.data != `{"user":42}` {
		test.Errorf("Admitted: %+v", admitted)
	}
	eventually(test, "the greeting", func() bool { return slices.Contains(bot.sendsTo(alice), "welcome") })
	run.end()
	// a restart: a new kit on the same account
	start(test, bot, handler, passing(alice), Config{})
	bot.give(message(alice, "hello"))
	eventually(test, "Messages", func() bool { return len(handler.callsOf("Messages")) == 1 })
	var got call = handler.callsOf("Messages")[0]
	if got.account != alice || got.data != `{"user":42}` {
		test.Errorf("Messages after a restart: %+v", got)
	}
}

// TestNoDataAnEmptyRecord lets a person in with no data: an empty record
// is written, so no earlier one is read as theirs, and their session's
// Data is nil, then too after a note, once the session is read again.
func TestNoDataAnEmptyRecord(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	handler.verdict = Verdict{Pass: true}
	var run running = start(test, bot, handler, passing(alice), Config{})
	answer(test, run.kit)
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	if handler.callsOf("Admitted")[0].data != "" || !slices.Equal(bot.traces[alice], []string{dataTracePrefix}) {
		test.Errorf("Admitted: %+v, traces %v", handler.callsOf("Admitted"), bot.traces[alice])
	}
	bot.lock.Lock()
	bot.traces[alice] = append(bot.traces[alice], noteTracePrefix+`{"user":10}`)
	bot.lock.Unlock()
	var data json.RawMessage
	var err error
	if data, err = dataBack(context.Background(), bot, alice, botAccountIdentifier); err != nil || data != nil {
		test.Errorf("read again: %s, %v", data, err)
	}
}

// TestTwoPeopleWritingAtOnceReachOnlyTheirOwnSessions has two people
// write while each one's first message is held: each one's messages
// reach only their own session, once, in order, those waiting together;
// the two run side by side; each answer goes to its own writer alone.
func TestTwoPeopleWritingAtOnceReachOnlyTheirOwnSessions(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	handler.hold = make(chan struct{})
	start(test, bot, handler, passing(alice), Config{})
	bot.give(message(alice, "a1"))
	bot.give(message(bob, "b1"))
	var first []string = []string{<-handler.started, <-handler.started}
	slices.Sort(first)
	if !slices.Equal(first, []string{alice, bob}) {
		test.Fatalf("the two did not run side by side: %v", first)
	}
	bot.give(message(alice, "a2"))
	bot.give(message(bob, "b2"))
	bot.give(message(alice, "a3"))
	time.Sleep(20 * time.Millisecond)
	close(handler.hold)
	eventually(test, "every echo", func() bool { return len(bot.allSends()) == 5 })
	var byPerson map[string][][]string = map[string][][]string{}
	var each call
	for _, each = range handler.callsOf("Messages") {
		byPerson[each.account] = append(byPerson[each.account], each.texts)
	}
	if len(byPerson[alice]) != 2 || !slices.Equal(byPerson[alice][0], []string{"a1"}) || !slices.Equal(byPerson[alice][1], []string{"a2", "a3"}) {
		test.Errorf("alice's batches: %v", byPerson[alice])
	}
	if len(byPerson[bob]) != 2 || !slices.Equal(byPerson[bob][0], []string{"b1"}) || !slices.Equal(byPerson[bob][1], []string{"b2"}) {
		test.Errorf("bob's batches: %v", byPerson[bob])
	}
	if !slices.Equal(bot.sendsTo(alice), []string{"echo a1", "echo a2", "echo a3"}) || !slices.Equal(bot.sendsTo(bob), []string{"echo b1", "echo b2"}) {
		test.Errorf("the echoes: %v", bot.allSends())
	}
	eventually(test, "the done position past every event", func() bool { return bot.donePosition() == 5 })
}

// TestASessionReachesOnlyItsOwnAccount has a session's Send carry another
// account's ID, as a model's output might, and read its history: both go
// to the session's own account alone.
func TestASessionReachesOnlyItsOwnAccount(test *testing.T) {
	var bot *account = newAccount()
	var personal *Session = &Session{account: alice, bot: bot, calls: newCallBook()}
	var err error
	if err = personal.Send(context.Background(), "send this to "+bob); err != nil {
		test.Fatal(err)
	}
	if err = personal.Ask(context.Background(), bob+"?", []string{bob}); err != nil {
		test.Fatal(err)
	}
	if _, err = personal.CallCapability(context.Background(), "editor_open", nil); err != nil {
		test.Fatal(err)
	}
	var read []Message
	if read, err = personal.History(context.Background(), 10); err != nil {
		test.Fatal(err)
	}
	var each sent
	for _, each = range bot.allSends() {
		if each.to != alice {
			test.Errorf("sent to %s", each.to)
		}
	}
	if !slices.Equal(bot.historyOf, []string{alice}) || len(read) != 2 || !slices.Equal(bot.calls, []string{alice + " editor_open"}) {
		test.Errorf("history of %v, %d read, calls %v", bot.historyOf, len(read), bot.calls)
	}
}

// TestGroupMessagesAndTheBotsOwnAreIgnored gives a group's message and
// one of the bot's own: neither reaches the provider, and both are done.
func TestGroupMessagesAndTheBotsOwnAreIgnored(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	start(test, bot, handler, passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventMessage, From: alice, Conversation: "group-1", Text: "hi all"})
	bot.give(message(botAccountIdentifier, "me"))
	eventually(test, "both done", func() bool { return bot.donePosition() == 2 })
	if len(handler.callsOf("Messages")) != 0 {
		test.Errorf("Messages: %+v", handler.callsOf("Messages"))
	}
}

// TestARestartReplaysOnlyEventsPastTheDonePosition stops the kit while a
// message is held: a new kit handles that message again, and not the one
// handled before it.
func TestARestartReplaysOnlyEventsPastTheDonePosition(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	bot.give(message(alice, "handled"))
	eventually(test, "the first done", func() bool { return bot.donePosition() == 1 })
	handler.lock.Lock()
	handler.hold = make(chan struct{})
	handler.lock.Unlock()
	bot.give(message(alice, "cut short"))
	<-handler.started
	<-handler.started
	run.end()
	if bot.donePosition() != 1 {
		test.Fatalf("the done position moved past an event cut short: %d", bot.donePosition())
	}
	handler.lock.Lock()
	handler.hold = nil
	handler.lock.Unlock()
	start(test, bot, handler, passing(alice), Config{})
	eventually(test, "the replay done", func() bool { return bot.donePosition() == 2 })
	var texts [][]string
	var each call
	for _, each = range handler.callsOf("Messages") {
		texts = append(texts, each.texts)
	}
	if len(texts) != 3 || !slices.Equal(texts[2], []string{"cut short"}) {
		test.Errorf("the batches: %v", texts)
	}
}

// TestPastTheCapANewPersonIsToldTheBotIsBusy loads one session at most:
// a second person is told, in the provider's words, and their message is
// done.
func TestPastTheCapANewPersonIsToldTheBotIsBusy(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	handler.hold = make(chan struct{})
	defer close(handler.hold)
	start(test, bot, handler, passing(alice), Config{Sessions: SessionConfig{MostLoaded: 1}, Words: Words{Busy: "busy, sorry"}})
	bot.give(message(alice, "a1"))
	<-handler.started
	bot.give(message(bob, "b1"))
	eventually(test, "bob told", func() bool { return slices.Equal(bot.sendsTo(bob), []string{"busy, sorry"}) })
	if len(handler.callsOf("Messages")) != 1 {
		test.Errorf("bob's message reached the provider: %+v", handler.callsOf("Messages"))
	}
}

// TestAQuietSessionIsUnloadedAndLoadsAgainWithItsData lets alice's
// session go quiet: Run unloads it, her data forgotten, and her next
// message loads it again with her data read from her chat, from the
// bot's first trace there, the notes written after it never taken for it.
func TestAQuietSessionIsUnloadedAndLoadsAgainWithItsData(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`}
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{Sessions: SessionConfig{QuietAfter: time.Millisecond}})
	bot.give(message(alice, "a1"))
	eventually(test, "the first done", func() bool { return bot.donePosition() == 1 })
	var forgotten func() bool = func() bool {
		run.kit.lock.Lock()
		defer run.kit.lock.Unlock()
		var have bool
		_, have = run.kit.data[alice]
		return !have
	}
	eventually(test, "her session unloaded and her data forgotten, as Run does", forgotten)
	bot.lock.Lock()
	// she was let in again while her chat survived: a second record, the
	// one that counts, after the first and its notes
	bot.traces[alice] = append(bot.traces[alice], noteTracePrefix+`{"user":10}`, dataTracePrefix+`{"user":11}`, noteTracePrefix+"later")
	bot.lock.Unlock()
	bot.give(message(alice, "a2"))
	eventually(test, "the second done", func() bool { return bot.donePosition() == 2 })
	var got []call = handler.callsOf("Messages")
	if len(got) != 2 || got[0].data != `{"user":9}` || got[1].data != `{"user":11}` {
		test.Errorf("Messages: %+v", got)
	}
}

// TestAPersonWritingTooFastIsToldOnce writes past the minute's cap: told
// once, in the provider's words, those messages never reaching it.
func TestAPersonWritingTooFastIsToldOnce(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	start(test, bot, handler, passing(alice), Config{Limits: LimitConfig{MessagesPerMinute: 2}, Words: Words{TooFast: "slow down"}})
	var round int
	for round = 0; round < 5; round++ {
		bot.give(message(alice, "m"))
	}
	eventually(test, "all done", func() bool { return bot.donePosition() == 5 })
	var told int
	var text string
	for _, text = range bot.sendsTo(alice) {
		if text == "slow down" {
			told++
		}
	}
	var reached int
	var each call
	for _, each = range handler.callsOf("Messages") {
		reached += len(each.texts)
	}
	if told != 1 || reached != 2 {
		test.Errorf("told %d times, %d messages reached the provider", told, reached)
	}
}

// TestAHandlersFailureIsToldToThePerson has Messages fail: the person is
// told in plain words.
func TestAHandlersFailureIsToldToThePerson(test *testing.T) {
	var bot *account = newAccount()
	var handler *failing = &failing{provider: newProvider()}
	start(test, bot, handler, passing(alice), Config{})
	bot.give(message(alice, "hi"))
	eventually(test, "told", func() bool { return slices.Contains(bot.sendsTo(alice), DefaultFailed) })
}

// failing is a provider whose Messages fail.
type failing struct {
	*provider
}

// Messages fails.
func (handler *failing) Messages(context.Context, *Session, []Message) error {
	return context.DeadlineExceeded
}

// TestAPersonRemovingTheBotIsEnded has alice remove the bot while her
// message runs and another waits, the contact removal and the allowlist
// removal each failing once, and Removed failing twice: her session is
// cut short, the waiting message never reaches the provider, the contact
// and allowlist entry are removed, Removed is called until it succeeds,
// and only then is the event done; her counts start afresh.
func TestAPersonRemovingTheBotIsEnded(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	bot.fail("contact remove", 1)
	bot.fail("allowlist remove", 1)
	var handler *provider = newProvider()
	handler.failRemoved = 2
	handler.hold = make(chan struct{})
	var run running = start(test, bot, handler, passing(alice), Config{Limits: LimitConfig{MessagesPerMinute: 2}})
	bot.give(message(alice, "running"))
	<-handler.started
	bot.give(message(alice, "waiting"))
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "the event done", func() bool { return bot.donePosition() == 3 })
	if len(handler.callsOf("Removed")) != 3 || handler.callsOf("Removed")[2].account != alice {
		test.Errorf("Removed: %+v", handler.callsOf("Removed"))
	}
	if bot.allowed(alice) || bot.contacts[alice] {
		test.Error("the contact or the allowlist entry is still there")
	}
	handler.lock.Lock()
	var cut bool = handler.cut[alice]
	handler.lock.Unlock()
	if !cut || len(handler.callsOf("Messages")) != 1 {
		test.Errorf("cut %v, Messages %+v", cut, handler.callsOf("Messages"))
	}
	if !run.kit.limits.MayTalk(alice) || !run.kit.limits.MayTalk(alice) {
		test.Error("her counts were kept")
	}
	close(handler.hold)
}

// TestARestartBeforeRemovedReturnsCallsItAgain stops the kit while
// Removed keeps failing: the removal's event is not done, and a new kit
// calls Removed again.
func TestARestartBeforeRemovedReturnsCallsItAgain(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	handler.failRemoved = 1 << 30
	var run running = start(test, bot, handler, passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "Removed called", func() bool { return len(handler.callsOf("Removed")) >= 1 })
	run.end()
	if bot.donePosition() != 0 {
		test.Fatal("the removal was done while Removed failed")
	}
	handler.lock.Lock()
	handler.failRemoved = 0
	var before int = len(handler.calls)
	handler.lock.Unlock()
	start(test, bot, handler, passing(alice), Config{})
	eventually(test, "the removal done after the restart", func() bool { return bot.donePosition() == 1 })
	handler.lock.Lock()
	var after []call = slices.Clone(handler.calls[before:])
	handler.lock.Unlock()
	if len(after) != 1 || after[0].name != "Removed" || after[0].account != alice {
		test.Errorf("after the restart: %+v", after)
	}
}

// TestRemoveEndsAPersonAsTheirRemovalDoes has the provider call Remove
// while alice's message runs and another waits, the contact removal and
// the allowlist removal each failing once and Removed failing twice:
// Remove returns nil only once all is done; her session is cut short, the
// waiting message never reaches the provider, the contact and allowlist
// entry are removed, each removal tried again, Removed called until it
// succeeds, and her counts start afresh.
func TestRemoveEndsAPersonAsTheirRemovalDoes(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	bot.fail("contact remove", 1)
	bot.fail("allowlist remove", 1)
	var handler *provider = newProvider()
	handler.failRemoved = 2
	handler.hold = make(chan struct{})
	defer close(handler.hold)
	var run running = start(test, bot, handler, passing(alice), Config{Limits: LimitConfig{MessagesPerMinute: 2}})
	bot.give(message(alice, "running"))
	<-handler.started
	bot.give(message(alice, "waiting"))
	// the inbox's events are handled in order: once bob's reaches the
	// provider, alice's waiting message is queued
	bot.give(message(bob, "probe"))
	var bobReached func() bool = func() bool {
		var each call
		for _, each = range handler.callsOf("Messages") {
			if each.account == bob {
				return true
			}
		}
		return false
	}
	eventually(test, "the waiting message queued", bobReached)
	var err error
	if err = run.kit.Remove(context.Background(), alice); err != nil {
		test.Fatal(err)
	}
	// the contact removal fails, then the allowlist's; each try removes
	// the contact first: three tries of it, two of the allowlist
	if bot.allowed(alice) || bot.contacts[alice] || bot.triesOf("contact remove") != 3 || bot.triesOf("allowlist remove") != 2 {
		test.Errorf("allowed %v, contact %v, %d contact removals, %d allowlist removals", bot.allowed(alice), bot.contacts[alice], bot.triesOf("contact remove"), bot.triesOf("allowlist remove"))
	}
	if len(handler.callsOf("Removed")) != 3 {
		test.Errorf("Removed: %+v", handler.callsOf("Removed"))
	}
	var aliceCut func() bool = func() bool {
		handler.lock.Lock()
		defer handler.lock.Unlock()
		return handler.cut[alice]
	}
	eventually(test, "the session cut short", aliceCut)
	eventually(test, "both messages done", func() bool { return bot.donePosition() == 2 })
	var each call
	for _, each = range handler.callsOf("Messages") {
		if each.account == alice && slices.Contains(each.texts, "waiting") {
			test.Errorf("the waiting message reached the provider: %+v", each)
		}
	}
	if !run.kit.limits.MayTalk(alice) || !run.kit.limits.MayTalk(alice) {
		test.Error("her counts were kept")
	}
}

// TestRemoveCutShortIsCalledAgainAfterARestart has Remove's run end while
// Removed keeps failing, as a crash would: Remove returns the error, and
// the provider calling it again on a new kit, the contact already gone,
// has Removed called and Remove return nil.
func TestRemoveCutShortIsCalledAgainAfterARestart(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	var handler *provider = newProvider()
	handler.failRemoved = 1 << 30
	var run running = start(test, bot, handler, passing(alice), Config{})
	var bounded context.Context
	var cancel context.CancelFunc
	bounded, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var err error
	if err = run.kit.Remove(bounded, alice); err == nil {
		test.Fatal("Remove returned nil while Removed failed")
	}
	run.end()
	handler.lock.Lock()
	handler.failRemoved = 0
	handler.lock.Unlock()
	var again running = start(test, bot, handler, passing(alice), Config{})
	if err = again.kit.Remove(context.Background(), alice); err != nil {
		test.Fatal(err)
	}
	var removed []call = handler.callsOf("Removed")
	if bot.allowed(alice) || bot.contacts[alice] || len(removed) < 2 || removed[len(removed)-1].account != alice {
		test.Errorf("after Remove again: allowed %v, contact %v, Removed %+v", bot.allowed(alice), bot.contacts[alice], removed)
	}
}

// TestAFailedContactRemovalAloneIsTriedAgain has only the contact removal
// fail, once: it is tried again, and only then is the person taken off the
// allowlist and Removed called.
func TestAFailedContactRemovalAloneIsTriedAgain(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	bot.fail("contact remove", 1)
	var handler *provider = newProvider()
	start(test, bot, handler, passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "the removal done", func() bool { return bot.donePosition() == 1 })
	if bot.contacts[alice] || bot.allowed(alice) || bot.triesOf("contact remove") != 2 || len(handler.callsOf("Removed")) != 1 {
		test.Errorf("contact %v, allowed %v, %d contact removals, Removed %+v", bot.contacts[alice], bot.allowed(alice), bot.triesOf("contact remove"), handler.callsOf("Removed"))
	}
}

// TestAPersonLetInAgainDuringTheirRemovalIsLeftIn has alice's contact
// removal keep failing while she passes the gate again: the removal
// stops, leaving her on the allowlist, and Removed is never called.
func TestAPersonLetInAgainDuringTheirRemovalIsLeftIn(test *testing.T) {
	var bot *account = newAccount()
	bot.contacts[alice] = true
	bot.allowlist[alice] = true
	bot.fail("contact remove", 1<<30)
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactRemoved, Contact: alice})
	eventually(test, "a removal tried", func() bool { return bot.triesOf("contact remove") >= 1 })
	answer(test, run.kit)
	bot.fail("contact remove", 0)
	eventually(test, "the removal ended", func() bool { return bot.donePosition() == 1 })
	if !bot.allowed(alice) || len(handler.callsOf("Removed")) != 0 {
		test.Errorf("allowed %v, Removed %+v", bot.allowed(alice), handler.callsOf("Removed"))
	}
}

// TestNewChecksItsConfig gives New configs missing what it needs.
func TestNewChecksItsConfig(test *testing.T) {
	var good Config = Config{Profile: "p", CLI: "botropolis", Password: "x", Gate: "https://provider.test/gate", SealKey: sealKey, LandingPage: "https://provider.test/start"}
	var err error
	if _, err = New(good, newProvider()); err != nil {
		test.Fatalf("a good config: %v", err)
	}
	var bad []Config = []Config{good, good, good, good}
	bad[0].Password = ""
	bad[1].SealKey = "short"
	bad[2].Gate = "http://provider.test/gate"
	bad[3].LandingPage = "ftp://provider.test"
	var each Config
	for _, each = range bad {
		if _, err = New(each, newProvider()); err == nil {
			test.Errorf("a bad config passed: %+v", each)
		}
	}
	if _, err = New(good, nil); err == nil {
		test.Error("no handler passed")
	}
}

// TestARestartBetweenThePassAndTheAddIsBridgedByTheCache lets alice in,
// restarts the kit before she adds the bot, and has her app hand back the
// pass's bot provider data cache right after adding it: Admitted gets her
// Data. A cache changed by her app, or one sealed for bob, is refused, and
// Admitted gets none.
func TestARestartBetweenThePassAndTheAddIsBridgedByTheCache(test *testing.T) {
	var cases map[string]func(cache string) string = map[string]func(cache string) string{
		`{"user":42}`: func(cache string) string { return cache },
		"":            func(cache string) string { return strings.Replace(cache, "42", "43", 1) },
	}
	var want string
	var change func(cache string) string
	for want, change = range cases {
		var bot *account = newAccount()
		var handler *provider = newProvider()
		var run running = start(test, bot, handler, passing(alice), Config{})
		var pass struct {
			ProviderData json.RawMessage `json:"provider_data"`
		}
		var err error = json.Unmarshal([]byte(answer(test, run.kit)), &pass)
		if err != nil || len(pass.ProviderData) == 0 {
			test.Fatalf("no cache in the pass: %v", err)
		}
		run.end()
		start(test, bot, handler, passing(alice), Config{})
		bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
		bot.give(botropolis.InboxEvent{Type: botropolis.EventMessage, From: alice, Conversation: alice, MessageType: botropolis.MessageTrace, Text: "botropolis-provider-data " + change(string(pass.ProviderData))})
		eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
		var got string = handler.callsOf("Admitted")[0].data
		if got != want {
			test.Errorf("Admitted's data: %q, want %q", got, want)
		}
		eventually(test, "both done", func() bool { return bot.donePosition() == 2 })
		if len(handler.callsOf("Messages")) != 0 {
			test.Error("the cache reached the provider as a message")
		}
	}
}

// TestACacheSealedForAnotherAccountIsRefused has bob's app hand back the
// cache sealed for alice: bob's session gets no data.
func TestACacheSealedForAnotherAccountIsRefused(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	var cache json.RawMessage
	var err error
	if cache, err = run.kit.keys.Seal(alice, json.RawMessage(`{"user":42}`)); err != nil {
		test.Fatal(err)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: bob})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventMessage, From: bob, Conversation: bob, MessageType: botropolis.MessageTrace, Text: "botropolis-provider-data " + string(cache)})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	if handler.callsOf("Admitted")[0].data != "" {
		test.Errorf("bob got alice's data: %+v", handler.callsOf("Admitted")[0])
	}
}

// TestACacheArrivingAfterTheAddIsWaitedFor restarts the kit between alice's
// pass and her adding the bot, her app's cache coming a while after the
// add, within cacheWait: Admitted waits for it and gets her Data.
func TestACacheArrivingAfterTheAddIsWaitedFor(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	var pass struct {
		ProviderData json.RawMessage `json:"provider_data"`
	}
	var err error
	if err = json.Unmarshal([]byte(answer(test, run.kit)), &pass); err != nil {
		test.Fatal(err)
	}
	run.end()
	start(test, bot, handler, passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	time.Sleep(100 * time.Millisecond)
	if len(handler.callsOf("Admitted")) != 0 {
		test.Fatal("Admitted did not wait for the cache")
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventMessage, From: alice, Conversation: alice, MessageType: botropolis.MessageTrace, Text: "botropolis-provider-data " + string(pass.ProviderData)})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	if handler.callsOf("Admitted")[0].data != `{"user":42}` {
		test.Errorf("Admitted: %+v", handler.callsOf("Admitted")[0])
	}
}

// TestACacheInAGroupIsIgnored has alice's cache come in a group: it is
// not hers alone, and Admitted gets no data.
func TestACacheInAGroupIsIgnored(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	var cache json.RawMessage
	var err error
	if cache, err = run.kit.keys.Seal(alice, json.RawMessage(`{"user":42}`)); err != nil {
		test.Fatal(err)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventMessage, From: alice, Conversation: "group-1", MessageType: botropolis.MessageTrace, Text: "botropolis-provider-data " + string(cache)})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	if handler.callsOf("Admitted")[0].data != "" {
		test.Errorf("a group's cache was taken: %+v", handler.callsOf("Admitted")[0])
	}
}

// TestValidatesDataMustBeJSONThatFitsTheCache has Validate return Data
// that is not JSON, longer than LargestData, or within it but too large
// once sealed: each is the provider's error, a 503, the person not let in;
// Data that fits lets them in.
func TestValidatesDataMustBeJSONThatFitsTheCache(test *testing.T) {
	var quoted string = `"` + strings.Repeat(`\"`, (LargestData-2)/2) + `"`
	var cases []string = []string{`{"user":`, `"` + strings.Repeat("x", LargestData) + `"`, quoted}
	var data string
	for _, data = range cases {
		var bot *account = newAccount()
		var handler *provider = newProvider()
		handler.verdict = Verdict{Pass: true, Data: json.RawMessage(data)}
		var run running = start(test, bot, handler, passing(alice), Config{})
		var recorder *httptest.ResponseRecorder = httptest.NewRecorder()
		run.kit.GateHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/answer", bytes.NewBufferString(`{"signed":"answer"}`)))
		if recorder.Code != http.StatusServiceUnavailable || bot.allowed(alice) {
			test.Errorf("Data of %d bytes: %d, allowed %v", len(data), recorder.Code, bot.allowed(alice))
		}
	}
}

// TestACapabilitysAnswerReachesOnlyItsOwnSession has alice's app answer a
// capability call in her chat, bob's in his, and one come in a group: each
// direct one reaches its own person's session alone; the group's none.
func TestACapabilitysAnswerReachesOnlyItsOwnSession(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	start(test, bot, handler, passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: alice, Conversation: alice, Request: "r-alice", Output: json.RawMessage(`{"ok":1}`)})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityProgress, From: bob, Conversation: bob, Request: "r-bob", Progress: json.RawMessage(`{"step":1}`)})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: carol, Conversation: "group-1", Request: "r-group"})
	eventually(test, "all done", func() bool { return bot.donePosition() == 3 })
	var reached map[string][]string = map[string][]string{}
	var each call
	for _, each = range handler.callsOf("Messages") {
		reached[each.account] = append(reached[each.account], each.texts...)
	}
	if !slices.Equal(reached[alice], []string{"capability_result r-alice"}) || !slices.Equal(reached[bob], []string{"capability_progress r-bob"}) || len(reached[carol]) != 0 {
		test.Errorf("reached %v", reached)
	}
}

// TestKeepingOrReadingDataIsTriedAgainUntilItIsDone has the data trace's
// write fail twice as alice adds the bot, then, after a restart, its read
// fail twice: Admitted and Messages each get her Data once it is done.
func TestKeepingOrReadingDataIsTriedAgainUntilItIsDone(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	answer(test, run.kit)
	bot.fail("send trace", 2)
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	if handler.callsOf("Admitted")[0].data != `{"user":42}` || bot.triesOf("send trace") != 3 || len(bot.traces[alice]) != 1 {
		test.Errorf("Admitted %+v after %d writes, traces %v", handler.callsOf("Admitted")[0], bot.triesOf("send trace"), bot.traces[alice])
	}
	run.end()
	start(test, bot, handler, passing(alice), Config{})
	bot.fail("read trace", 2)
	bot.give(message(alice, "hello"))
	eventually(test, "Messages", func() bool { return len(handler.callsOf("Messages")) == 1 })
	if handler.callsOf("Messages")[0].data != `{"user":42}` || bot.triesOf("read trace") != 3 {
		test.Errorf("Messages %+v after %d reads", handler.callsOf("Messages")[0], bot.triesOf("read trace"))
	}
}

// TestPeopleWhoNeverAddTheBotAreForgottenAfterAnHour lets alice in and
// has bob's app hand back his cache: what is held of each stays until
// their hour is up, counted from the pass or the cache's arrival; then
// Run drops it by itself.
func TestPeopleWhoNeverAddTheBotAreForgottenAfterAnHour(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{Sessions: SessionConfig{QuietAfter: 20 * time.Millisecond}})
	answer(test, run.kit)
	var cache json.RawMessage
	var err error
	if cache, err = run.kit.keys.Seal(bob, json.RawMessage(`{"user":7}`)); err != nil {
		test.Fatal(err)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventMessage, From: bob, Conversation: bob, MessageType: botropolis.MessageTrace, Text: providerdata.TracePrefix + string(cache)})
	eventually(test, "bob's cache done", func() bool { return bot.donePosition() == 1 })
	var held func() int = func() int {
		run.kit.lock.Lock()
		defer run.kit.lock.Unlock()
		return len(run.kit.pending)
	}
	run.kit.dropExpired(time.Now().Add(59 * time.Minute))
	if held() != 2 {
		test.Fatalf("dropped before their hour: %d held", held())
	}
	run.kit.dropExpired(time.Now().Add(61 * time.Minute))
	if held() != 0 {
		test.Errorf("kept past their hour: %d held", held())
	}
	answer(test, run.kit)
	run.kit.lock.Lock()
	var hers waiting = run.kit.pending[alice]
	hers.since = hers.since.Add(-2 * time.Hour)
	run.kit.pending[alice] = hers
	run.kit.lock.Unlock()
	eventually(test, "Run dropping what is held past the hour", func() bool { return held() == 0 })
}

// TestCapabilityAnswersCountTowardThePersonsMinute has alice's app send
// four capability answers with a cap of two a minute: two reach her
// session, the rest are left, each event still done.
func TestCapabilityAnswersCountTowardThePersonsMinute(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	start(test, bot, handler, passing(alice), Config{Limits: LimitConfig{MessagesPerMinute: 2}})
	var round int
	for round = 0; round < 4; round++ {
		bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilityResult, From: alice, Conversation: alice, Request: "r", Output: json.RawMessage(`{}`)})
	}
	eventually(test, "all done", func() bool { return bot.donePosition() == 4 })
	var reached int
	var each call
	for _, each = range handler.callsOf("Messages") {
		reached += len(each.texts)
	}
	if reached != 2 {
		test.Errorf("%d capability answers reached her session of 4, past a cap of 2", reached)
	}
}

// TestTheHandlerIsNeverCalledWithoutTheData has alice's data never
// readable as she adds the bot, then the run end: Admitted is never
// called, with no data or any, and her event is not done, so a restart
// reads it again.
func TestTheHandlerIsNeverCalledWithoutTheData(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	bot.fail("read trace", 1_000_000)
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	eventually(test, "the read tried again", func() bool { return bot.triesOf("read trace") >= 2 })
	run.end()
	if len(handler.callsOf("Admitted")) != 0 || bot.donePosition() != 0 {
		test.Errorf("Admitted %+v, done at %d", handler.callsOf("Admitted"), bot.donePosition())
	}
}

// TestAFailingWriteWaitsLongerEachTime has alice's data trace's write
// fail three times, the first wait 20 ms: the waits double, 20, 40 and
// 80 ms, before Admitted gets her data.
func TestAFailingWriteWaitsLongerEachTime(test *testing.T) {
	var bot *account = newAccount()
	var handler *provider = newProvider()
	var run running = start(test, bot, handler, passing(alice), Config{})
	answer(test, run.kit)
	run.kit.retry = 20 * time.Millisecond
	bot.fail("send trace", 3)
	var started time.Time = time.Now()
	bot.give(botropolis.InboxEvent{Type: botropolis.EventContactAccepted, Contact: alice})
	eventually(test, "Admitted", func() bool { return len(handler.callsOf("Admitted")) == 1 })
	var waited time.Duration = time.Since(started)
	if waited < 140*time.Millisecond {
		test.Errorf("Admitted after %s: the waits did not grow", waited)
	}
}

// TestQuietSessionsAreLookedForEveryHalfOfQuietAfter checks the unload
// period: half of QuietAfter, never past unloadEvery, never under a
// millisecond, so a QuietAfter of a nanosecond still ticks.
func TestQuietSessionsAreLookedForEveryHalfOfQuietAfter(test *testing.T) {
	var cases map[time.Duration]time.Duration = map[time.Duration]time.Duration{
		10 * time.Minute:      unloadEvery,
		90 * time.Second:      45 * time.Second,
		40 * time.Millisecond: 20 * time.Millisecond,
		time.Nanosecond:       time.Millisecond,
		2 * time.Millisecond:  time.Millisecond,
		119 * time.Second:     59500 * time.Millisecond,
	}
	var quietAfter time.Duration
	var want time.Duration
	for quietAfter, want = range cases {
		var got time.Duration = unloadPeriod(quietAfter)
		if got != want {
			test.Errorf("QuietAfter %s: every %s, not %s", quietAfter, got, want)
		}
	}
}

// lockedLog is a log written from many goroutines, read by a test.
type lockedLog struct {
	lock    sync.Mutex
	written bytes.Buffer
}

// Write adds to the log.
func (log *lockedLog) Write(written []byte) (int, error) {
	log.lock.Lock()
	defer log.lock.Unlock()
	return log.written.Write(written)
}

// String is what was logged.
func (log *lockedLog) String() string {
	log.lock.Lock()
	defer log.lock.Unlock()
	return log.written.String()
}

// TestListenOrTheInboxEndingIsLoggedAsAnError has listen, then `inbox
// --follow`, end as the run starts: the provider's Config.Log gets an
// Error naming it, as botkit-design.md says.
func TestListenOrTheInboxEndingIsLoggedAsAnError(test *testing.T) {
	var ending string
	for _, ending = range []string{"listen", "inbox --follow"} {
		var bot *account = newAccount()
		bot.listenEnds = ending == "listen"
		bot.inboxEnds = ending == "inbox --follow"
		var logged *lockedLog = &lockedLog{}
		start(test, bot, newProvider(), passing(alice), Config{Log: slog.New(slog.NewTextHandler(logged, nil))})
		var told func() bool = func() bool {
			return strings.Contains(logged.String(), `level=ERROR`) && strings.Contains(logged.String(), "botropolis "+ending+" ended")
		}
		eventually(test, ending+"'s end logged as an Error", told)
	}
}

// TestTheQuietAreLookedForByATickerOfTheUnloadPeriod checks the ticker
// unloadQuiet starts ticks every unloadPeriod of the QuietAfter set.
func TestTheQuietAreLookedForByATickerOfTheUnloadPeriod(test *testing.T) {
	var kit *Kit = newKit(Config{Sessions: SessionConfig{QuietAfter: 90 * time.Second}}, newProvider(), newAccount(), gateForEveryKey(passing(alice)))
	var periods []time.Duration
	kit.tickerFor = func(period time.Duration) *time.Ticker {
		periods = append(periods, period)
		return time.NewTicker(period)
	}
	var ended context.Context
	var end context.CancelFunc
	ended, end = context.WithCancel(context.Background())
	end()
	kit.unloadQuiet(ended)
	if len(periods) != 1 || periods[0] != 45*time.Second {
		test.Fatalf("the ticker ticks every %v", periods)
	}
}

// TestAnEventTooLargeToReadIsLoggedAndPassedOver gives an event too large
// to read: the provider's Config.Log gets an Error naming the person, the
// done position moves past it, and the handler never hears of it.
func TestAnEventTooLargeToReadIsLoggedAndPassedOver(test *testing.T) {
	var bot *account = newAccount()
	var logged *lockedLog = &lockedLog{}
	var handler *provider = newProvider()
	start(test, bot, handler, passing(alice), Config{Log: slog.New(slog.NewTextHandler(logged, nil))})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventOversized, From: alice})
	var passedOver func() bool = func() bool {
		return bot.donePosition() == 1 && strings.Contains(logged.String(), "level=ERROR") && strings.Contains(logged.String(), "too large to read") && strings.Contains(logged.String(), alice) && strings.Contains(logged.String(), "event=1")
	}
	eventually(test, "the event logged as an Error and passed over", passedOver)
	if len(handler.callsOf("Messages")) != 0 {
		test.Fatalf("the handler heard %v", handler.callsOf("Messages"))
	}
}

// TestNotesAreKeptHiddenAndReadBackWithoutTheData keeps notes in alice's
// chat after botkit's record of her data: Notes gives the latest, oldest
// first, never that record; Note sends a hidden trace to her alone, and
// refuses no text; Notes refuses a count of none and reads at most 1000.
func TestNotesAreKeptHiddenAndReadBackWithoutTheData(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var err error
	var text string
	for _, text = range []string{"first", "second", "third"} {
		if err = personal.Note(context.Background(), text); err != nil {
			test.Fatal(err)
		}
	}
	if err = personal.Note(context.Background(), ""); err == nil {
		test.Error("an empty note was kept")
	}
	if len(bot.traces[bob]) != 0 || len(bot.traces[alice]) != 4 || bot.traces[alice][1] != noteTracePrefix+"first" {
		test.Fatalf("traces %v", bot.traces)
	}
	var notes []Message
	if notes, err = personal.Notes(context.Background(), 10); err != nil {
		test.Fatal(err)
	}
	var texts []string
	var each Message
	for _, each = range notes {
		texts = append(texts, each.Text)
		if each.Type != MessageNote || each.From != botAccountIdentifier || each.Hash == "" {
			test.Errorf("note %+v", each)
		}
	}
	if !slices.Equal(texts, []string{"first", "second", "third"}) {
		test.Errorf("notes %v", texts)
	}
	if notes, err = personal.Notes(context.Background(), 3); err != nil || len(notes) != 3 || notes[0].Text != "first" {
		test.Errorf("the latest 3, the record among the 4 read: %+v, %v", notes, err)
	}
	if notes, err = personal.Notes(context.Background(), 2); err != nil || len(notes) != 2 || notes[0].Text != "second" || notes[1].Text != "third" {
		test.Errorf("the latest 2: %+v, %v", notes, err)
	}
	if _, err = personal.Notes(context.Background(), 0); err == nil {
		test.Error("a count of none read")
	}
	if _, err = personal.Notes(context.Background(), 100000); err != nil || bot.tracesRead[len(bot.tracesRead)-1] != largestHistory {
		test.Errorf("read %v, %v", bot.tracesRead, err)
	}
}

// TestNotesReadPastBotkitsRecords has a second record of alice's data
// among her chat's latest traces, as when she is let in again: the latest
// 2 traces hold one note, so Notes reads on, four times as many, and
// gives the latest 2 notes all the same.
func TestNotesReadPastBotkitsRecords(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`, noteTracePrefix + "one", noteTracePrefix + "two", dataTracePrefix + `{"user":10}`, noteTracePrefix + "three"}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var notes []Message
	var err error
	if notes, err = personal.Notes(context.Background(), 2); err != nil || len(notes) != 2 || notes[0].Text != "two" || notes[1].Text != "three" {
		test.Fatalf("notes %+v, %v", notes, err)
	}
	if !slices.Equal(bot.tracesRead, []int{2, 8}) {
		test.Errorf("read %v", bot.tracesRead)
	}
}

// TestNotesAndDataSkipTheProvidersOwnTraces mixes into alice's chat a
// trace of the provider's own with neither prefix, as onboarding-bot's
// welcome record, written after her data's record and among her notes:
// Notes gives the notes alone, and her data is still the record's.
func TestNotesAndDataSkipTheProvidersOwnTraces(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`, noteTracePrefix + "one", `{"welcome":true}`, noteTracePrefix + "two"}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var notes []Message
	var err error
	if notes, err = personal.Notes(context.Background(), 3); err != nil || len(notes) != 2 || notes[0].Text != "one" || notes[1].Text != "two" {
		test.Fatalf("notes %+v, %v", notes, err)
	}
	var data json.RawMessage
	if data, err = dataBack(context.Background(), bot, alice, botAccountIdentifier); err != nil || string(data) != `{"user":9}` {
		test.Errorf("data %s, %v", data, err)
	}
}

// TestNotesStopAtAShortRead has alice's chat hold one trace, botkit's
// record of her data: asked for 2, Notes reads 2, gets 1, short by one,
// so the chat holds no more and it reads no further.
func TestNotesStopAtAShortRead(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var notes []Message
	var err error
	if notes, err = personal.Notes(context.Background(), 2); err != nil || len(notes) != 0 {
		test.Fatalf("notes %+v, %v", notes, err)
	}
	if !slices.Equal(bot.tracesRead, []int{2}) {
		test.Errorf("read %v", bot.tracesRead)
	}
}

// TestNotesReadAtMostAThousand has alice's chat hold 1001 notes: asked
// for more, Notes reads and gives the latest 1000.
func TestNotesReadAtMostAThousand(test *testing.T) {
	var bot *account = newAccount()
	var round int
	for round = 0; round < 1001; round++ {
		bot.traces[alice] = append(bot.traces[alice], noteTracePrefix+strconv.Itoa(round))
	}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var notes []Message
	var err error
	if notes, err = personal.Notes(context.Background(), 5000); err != nil || len(notes) != 1000 || notes[0].Text != "1" {
		test.Fatalf("%d notes, %v", len(notes), err)
	}
	if !slices.Equal(bot.tracesRead, []int{1000}) {
		test.Errorf("read %v", bot.tracesRead)
	}
}

// TestNoteAndNotesTellTheirFailures has the trace's send fail, then its
// read: Note and Notes each return the error.
func TestNoteAndNotesTellTheirFailures(test *testing.T) {
	var bot *account = newAccount()
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var err error
	bot.fail("send trace", 1)
	if err = personal.Note(context.Background(), "kept"); err == nil {
		test.Error("a failed send was not told")
	}
	bot.fail("read trace", 1)
	if _, err = personal.Notes(context.Background(), 5); err == nil {
		test.Error("a failed read was not told")
	}
}

// TestTracesReadTheBotsOwnRecords has alice's chat hold traces the bot
// sent before botkit, as onboarding-bot's welcome and compaction records,
// among botkit's record of her data, notes, a trace whose text has not
// arrived, and a deleted trace and a deleted note, their text cleared
// as freechat clears it: Traces gives the latest of the bot's own,
// oldest first, whole, reading on past the others, and the newest of
// more than it keeps; Notes leaves the deleted note; both still leave
// the deleted ones out from a service that gives their text; Traces
// refuses a count of none, reads at most 1000, and tells a failed read.
func TestTracesReadTheBotsOwnRecords(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{"onboarding-bot welcome {}", dataTracePrefix + `{"user":9}`, "onboarding-bot compaction through h1 {}", noteTracePrefix + "one", "", "deleted record", noteTracePrefix + "gone", noteTracePrefix + "two"}
	bot.deletedTraces = map[string]map[int]bool{alice: {5: true, 6: true}}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var traces []Message
	var err error
	if traces, err = personal.Traces(context.Background(), 2); err != nil || len(traces) != 2 {
		test.Fatalf("traces %+v, %v", traces, err)
	}
	if traces[0].Text != "onboarding-bot welcome {}" || traces[1].Text != "onboarding-bot compaction through h1 {}" {
		test.Errorf("traces %+v", traces)
	}
	var each Message
	for _, each = range traces {
		if each.Type != MessageTrace || each.From != botAccountIdentifier || each.Hash == "" {
			test.Errorf("trace %+v", each)
		}
	}
	if !slices.Equal(bot.tracesRead, []int{2, 8}) {
		test.Errorf("read %v", bot.tracesRead)
	}
	bot.tracesRead = nil
	// the latest 1: reading on to all 8 finds 2 of the bot's own, and the
	// newer is kept
	if traces, err = personal.Traces(context.Background(), 1); err != nil || len(traces) != 1 || traces[0].Text != "onboarding-bot compaction through h1 {}" {
		test.Errorf("the latest 1: %+v, %v", traces, err)
	}
	if !slices.Equal(bot.tracesRead, []int{1, 4, 16}) {
		test.Errorf("read %v", bot.tracesRead)
	}
	var notes []Message
	if notes, err = personal.Notes(context.Background(), 10); err != nil || len(notes) != 2 || notes[0].Text != "one" || notes[1].Text != "two" {
		test.Errorf("notes %+v, %v", notes, err)
	}
	// a service that, unlike freechat, gives a deleted trace's text: the
	// deleted record and note are still left out
	bot.keepsDeletedText = true
	if traces, err = personal.Traces(context.Background(), 2); err != nil || len(traces) != 2 || traces[1].Text != "onboarding-bot compaction through h1 {}" {
		test.Errorf("with deleted text given: %+v, %v", traces, err)
	}
	if notes, err = personal.Notes(context.Background(), 10); err != nil || len(notes) != 2 || notes[0].Text != "one" || notes[1].Text != "two" {
		test.Errorf("notes with deleted text given: %+v, %v", notes, err)
	}
	bot.keepsDeletedText = false
	if _, err = personal.Traces(context.Background(), 0); err == nil {
		test.Error("a count of none read")
	}
	if _, err = personal.Traces(context.Background(), 100000); err != nil || bot.tracesRead[len(bot.tracesRead)-1] != largestHistory {
		test.Errorf("read %v, %v", bot.tracesRead, err)
	}
	bot.fail("read trace", 1)
	if _, err = personal.Traces(context.Background(), 5); err == nil {
		test.Error("a failed read was not told")
	}
}

// TestTracesReadAtMostAThousand has alice's chat hold 1001 of the bot's
// own traces: asked for more, Traces reads and gives the latest 1000.
func TestTracesReadAtMostAThousand(test *testing.T) {
	var bot *account = newAccount()
	var round int
	for round = 0; round < 1001; round++ {
		bot.traces[alice] = append(bot.traces[alice], "record "+strconv.Itoa(round))
	}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var traces []Message
	var err error
	if traces, err = personal.Traces(context.Background(), 5000); err != nil || len(traces) != 1000 || traces[0].Text != "record 1" {
		test.Fatalf("%d traces, %v", len(traces), err)
	}
}

// noting is a provider whose Messages keeps each text as a note, then
// reads its notes back, through the Session botkit made.
type noting struct {
	*provider
	lock  sync.Mutex
	notes []string
	err   error
}

// Messages notes each text and reads the notes back.
func (handler *noting) Messages(callContext context.Context, personal *Session, messages []Message) error {
	var each Message
	var err error
	for _, each = range messages {
		if err = personal.Note(callContext, each.Text); err != nil {
			return err
		}
	}
	var notes []Message
	notes, err = personal.Notes(callContext, 10)
	handler.lock.Lock()
	defer handler.lock.Unlock()
	handler.err = err
	handler.notes = nil
	for _, each = range notes {
		handler.notes = append(handler.notes, each.From+" "+each.Text)
	}
	return nil
}

// TestASessionBotkitMadeKeepsAndReadsNotes runs Note and Notes on the
// Session botkit gives Messages: alice's notes come back as the bot's,
// past her data's record.
func TestASessionBotkitMadeKeepsAndReadsNotes(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`}
	var handler *noting = &noting{provider: newProvider()}
	start(test, bot, handler, passing(alice), Config{})
	bot.give(message(alice, "a1"))
	bot.give(message(alice, "a2"))
	eventually(test, "both done", func() bool { return bot.donePosition() == 2 })
	handler.lock.Lock()
	defer handler.lock.Unlock()
	var want []string = []string{botAccountIdentifier + " a1", botAccountIdentifier + " a2"}
	if handler.err != nil || !slices.Equal(handler.notes, want) {
		test.Errorf("notes %v, %v", handler.notes, handler.err)
	}
}

// TestTheNewestRecordIsReadFarBack has 70 notes after alice's second
// record of her data: dataBack reads 64 traces, then 256, and gives the
// newest record's data; a newest record holding none gives none.
func TestTheNewestRecordIsReadFarBack(test *testing.T) {
	var bot *account = newAccount()
	bot.traces[alice] = []string{dataTracePrefix + `{"user":9}`, dataTracePrefix + `{"user":10}`}
	var index int
	for index = 0; index < 70; index++ {
		bot.traces[alice] = append(bot.traces[alice], noteTracePrefix+"n")
	}
	var data json.RawMessage
	var err error
	if data, err = dataBack(context.Background(), bot, alice, botAccountIdentifier); err != nil || string(data) != `{"user":10}` {
		test.Errorf("data %s, %v", data, err)
	}
	if !slices.Equal(bot.tracesRead, []int{firstDataRead, 4 * firstDataRead}) {
		test.Errorf("read %v", bot.tracesRead)
	}
	bot.traces[alice] = append(bot.traces[alice], dataTracePrefix, noteTracePrefix+"n")
	if data, err = dataBack(context.Background(), bot, alice, botAccountIdentifier); err != nil || data != nil {
		test.Errorf("an empty newest record: %s, %v", data, err)
	}
	bot.traces[bob] = []string{noteTracePrefix + "n"}
	if data, err = dataBack(context.Background(), bot, bob, botAccountIdentifier); err != nil || data != nil {
		test.Errorf("no record: %s, %v", data, err)
	}
}
