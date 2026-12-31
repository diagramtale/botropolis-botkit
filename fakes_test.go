// Stand-ins for the tests of the root package: the bot's Botropolis
// account kept in memory, its inbox fed by the test, the gate's commands,
// and a provider's Handler recording every call.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// The accounts of the tests.
const (
	botAccountIdentifier string = "b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0"
	alice                string = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	bob                  string = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	carol                string = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	sealKey              string = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// sent is one message the bot sent: to whom, and its text.
type sent struct {
	to   string
	text string
}

// account is the bot's account in memory: what Botropolis keeps (the
// done position, the allowlist, the contacts, each chat's hidden traces)
// outlives a Kit, as a restart does.
type account struct {
	lock      sync.Mutex
	done      int64
	allowlist map[string]bool
	contacts  map[string]bool
	traces    map[string][]string
	// deletedTraces are the indexes in traces of each person's traces
	// read as deleted, as a test sets them: their text cleared, as
	// freechat clears a deleted message's text.
	deletedTraces map[string]map[int]bool
	// keepsDeletedText has TracesFrom give a deleted trace's text, as a
	// service that, unlike freechat, does not clear it: botkit's check
	// that leaves deleted traces out is tested not to rely on freechat.
	keepsDeletedText bool
	// tracesRead are the counts TracesFrom was asked for.
	tracesRead []int
	sends      []sent
	historyOf  []string
	// latestRead are the counts Latest was asked for.
	latestRead []int
	calls      []string
	// cancelled are the requests Cancel was given.
	cancelled []string
	// cancelHold, when set, has each Cancel wait for it once tried.
	cancelHold chan struct{}
	// beforeReturning, when set, is run with each call's request before
	// CallCapability returns it, as a result coming that soon.
	beforeReturning func(request string)
	// capabilities are what Capabilities lists, by person.
	capabilities map[string][]botropolis.Capability
	// messagesCalls are the Messages calls made: "<person> <capability>
	// <arguments>".
	messagesCalls []string
	// messagesAnswers are what each Messages capability answers; one not
	// set is refused messagesRefusal's code.
	messagesAnswers map[string]json.RawMessage
	messagesRefusal string
	// desktopCalls are the desktop_* calls made: "<account> <capability>
	// <arguments> <limit>".
	desktopCalls []string
	// desktopAnswers are what each desktop_* capability answers; one not
	// set is refused desktopRefusal's code.
	desktopAnswers map[string]json.RawMessage
	desktopRefusal string
	// history is what Latest gives beside the bot's sends, by person.
	history map[string][]botropolis.HistoryMessage
	// preaccepted are the acceptances Preaccept made, "<person> for <seconds>".
	preaccepted []string
	// failures are how many times each named command still fails.
	failures map[string]int
	// tries counts each named command's calls, failed or not.
	tries map[string]int
	// events are fed to every FollowEvents running, past the done position.
	events chan botropolis.InboxEvent
	// record are every event given, so a later FollowEvents gives again
	// those past the done position.
	record []botropolis.InboxEvent
	// password is the password last changed to, "" before any change.
	password string
	// listenEnds has KeepOnline report listen ending, and inboxEnds
	// FollowEvents report `inbox --follow` ending.
	listenEnds bool
	inboxEnds  bool
}

// newAccount is an account with nothing in it.
func newAccount() *account {
	return &account{allowlist: map[string]bool{}, contacts: map[string]bool{}, traces: map[string][]string{}, history: map[string][]botropolis.HistoryMessage{}, failures: map[string]int{}, tries: map[string]int{}}
}

// fail has the named command fail times times more.
func (bot *account) fail(command string, times int) {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.failures[command] = times
}

// failing counts one call of command, and says whether it fails.
func (bot *account) failing(command string) bool {
	bot.tries[command]++
	if bot.failures[command] > 0 {
		bot.failures[command]--
		return true
	}
	return false
}

// Send records the text.
func (bot *account) Send(_ context.Context, person string, text string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.sends = append(bot.sends, sent{to: person, text: text})
	return nil
}

// Ask records the question as its text.
func (bot *account) Ask(_ context.Context, person string, text string, options []string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.sends = append(bot.sends, sent{to: person, text: text})
	return nil
}

// CallMessages records the call, and answers what messagesAnswers holds
// for its capability, or refuses it.
func (bot *account) CallMessages(_ context.Context, person string, capability string, arguments json.RawMessage) (json.RawMessage, error) {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.messagesCalls = append(bot.messagesCalls, person+" "+capability+" "+string(arguments))
	var answer json.RawMessage
	var found bool
	if answer, found = bot.messagesAnswers[capability]; !found {
		return nil, MessagesRefused{Code: bot.messagesRefusal}
	}
	return answer, nil
}

// CallDesktop records the call, and answers what desktopAnswers holds
// for its capability, or refuses it.
func (bot *account) CallDesktop(_ context.Context, self string, capability string, arguments json.RawMessage, limit time.Duration) (json.RawMessage, error) {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.desktopCalls = append(bot.desktopCalls, fmt.Sprintf("%s %s %s %s", self, capability, arguments, limit))
	var answer json.RawMessage
	var found bool
	if answer, found = bot.desktopAnswers[capability]; !found {
		return nil, DesktopRefused{Code: bot.desktopRefusal}
	}
	return answer, nil
}

// CallCapability records the call; its request is named by its place
// among the calls, from request-1.
func (bot *account) CallCapability(_ context.Context, person string, capability string, _ json.RawMessage) (string, error) {
	bot.lock.Lock()
	bot.calls = append(bot.calls, person+" "+capability)
	var request string = fmt.Sprintf("request-%d", len(bot.calls))
	var hook func(request string) = bot.beforeReturning
	bot.lock.Unlock()
	if hook != nil {
		hook(request)
	}
	return request, nil
}

// Capabilities lists what the test set for person.
func (bot *account) Capabilities(_ context.Context, person string) ([]botropolis.Capability, error) {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	return bot.capabilities[person], nil
}

// Cancel records the request, unless it fails, once cancelHold, if set,
// lets it go on; its context ending first ends it.
func (bot *account) Cancel(callContext context.Context, request string) error {
	bot.lock.Lock()
	bot.tries["cancel"]++
	var hold chan struct{} = bot.cancelHold
	bot.lock.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-callContext.Done():
			return callContext.Err()
		}
	}
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if bot.failures["cancel"] > 0 {
		bot.failures["cancel"]--
		return errors.New("cancel failed")
	}
	bot.cancelled = append(bot.cancelled, request)
	return nil
}

// cancelTries is how many times Cancel was called.
func (bot *account) cancelTries() int {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	return bot.tries["cancel"]
}

// Latest records whose history was read, and answers what history holds
// for the person, then its sends.
func (bot *account) Latest(_ context.Context, person string, count int) ([]botropolis.HistoryMessage, error) {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.historyOf = append(bot.historyOf, person)
	bot.latestRead = append(bot.latestRead, count)
	var messages []botropolis.HistoryMessage = slices.Clone(bot.history[person])
	var each sent
	for _, each = range bot.sends {
		if each.to == person {
			messages = append(messages, botropolis.HistoryMessage{From: botAccountIdentifier, Type: MessageText, Text: each.text})
		}
	}
	return messages, nil
}

// TracesFrom are the chat's latest count traces, oldest first, each
// hashed by its place, unless it fails.
func (bot *account) TracesFrom(_ context.Context, person string, author string, count int) ([]botropolis.HistoryMessage, error) {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.tracesRead = append(bot.tracesRead, count)
	if bot.failing("read trace") {
		return nil, errors.New("history failed")
	}
	if author != botAccountIdentifier {
		return nil, nil
	}
	var kept []string = bot.traces[person]
	var from int = max(len(kept)-count, 0)
	var traces []botropolis.HistoryMessage
	var index int
	for index = from; index < len(kept); index++ {
		var deleted bool = bot.deletedTraces[person][index]
		var text string = kept[index]
		if deleted && !bot.keepsDeletedText {
			text = ""
		}
		traces = append(traces, botropolis.HistoryMessage{Hash: fmt.Sprintf("t%d", index), From: botAccountIdentifier, Type: botropolis.MessageTrace, Text: text, Deleted: deleted})
	}
	return traces, nil
}

// SendHiddenTrace keeps the trace in the person's chat, unless it fails.
func (bot *account) SendHiddenTrace(_ context.Context, person string, text string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if bot.failing("send trace") {
		return errors.New("send failed")
	}
	bot.traces[person] = append(bot.traces[person], text)
	return nil
}

// AllowlistAdd puts the account on the allowlist.
func (bot *account) AllowlistAdd(_ context.Context, person string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.allowlist[person] = true
	return nil
}

// Preaccept makes an acceptance of the person naming a nonce, unless
// "preaccept" fails, recording what it was asked.
func (bot *account) Preaccept(_ context.Context, person string, seconds int) (json.RawMessage, error) {
	if bot.failing("preaccept") {
		return nil, errors.New("preaccept failed")
	}
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.preaccepted = append(bot.preaccepted, fmt.Sprintf("%s for %d", person, seconds))
	return json.RawMessage(`{"v":1,"for":"` + person + `","nonce":"00112233445566778899aabbccddeeff"}`), nil
}

// AllowlistRemove takes the account off, unless it fails.
func (bot *account) AllowlistRemove(_ context.Context, person string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if bot.failing("allowlist remove") {
		return errors.New("allowlist remove failed")
	}
	delete(bot.allowlist, person)
	return nil
}

// RemoveContact removes the contact and its chat, unless it fails.
func (bot *account) RemoveContact(_ context.Context, person string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if bot.failing("contact remove") {
		return errors.New("contact remove failed")
	}
	delete(bot.contacts, person)
	delete(bot.traces, person)
	return nil
}

// Done moves the done position forward.
func (bot *account) Done(_ context.Context, eventNumber int64) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	bot.done = max(bot.done, eventNumber)
	return nil
}

// donePosition is the done position.
func (bot *account) donePosition() int64 {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	return bot.done
}

// ChangePassword records the new password, failing when "account
// password" is set to fail, or with callContext's cause once it has
// ended, as the change gives up then.
func (bot *account) ChangePassword(callContext context.Context, newPassword string) error {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if callContext.Err() != nil {
		return context.Cause(callContext)
	}
	if bot.failing("account password") {
		return errors.New("botropolis account password: exit status 1")
	}
	bot.password = newPassword
	return nil
}

// AccountIdentifier is the bot's account ID.
func (bot *account) AccountIdentifier(context.Context) (string, error) {
	return botAccountIdentifier, nil
}

// CreateAccount makes nothing: the account is there.
func (bot *account) CreateAccount(context.Context) (string, error) {
	return "", botropolis.ErrAccountExists
}

// MarkBot does nothing.
func (bot *account) MarkBot(context.Context) error {
	return nil
}

// KeepOnline reports listen ending once, when listenEnds is set, as the
// command line does before starting it again; then waits for the run's
// end.
func (bot *account) KeepOnline(runningContext context.Context, report func(error)) {
	bot.lock.Lock()
	var ends bool = bot.listenEnds
	bot.lock.Unlock()
	if ends {
		report(errors.New("botropolis listen ended: exit status 1"))
	}
	<-runningContext.Done()
}

// FollowEvents reports `inbox --follow` ending once, when inboxEnds is
// set, as the command line does before starting it again; then gives
// every recorded event past the done position, then each new one, until
// the run ends.
func (bot *account) FollowEvents(runningContext context.Context, handle func(botropolis.InboxEvent), report func(error)) {
	bot.lock.Lock()
	if bot.inboxEnds {
		report(errors.New("botropolis inbox --follow ended: exit status 1"))
	}
	var events chan botropolis.InboxEvent = make(chan botropolis.InboxEvent, 100)
	bot.events = events
	var replay []botropolis.InboxEvent
	var each botropolis.InboxEvent
	for _, each = range bot.record {
		if each.Identifier > bot.done {
			replay = append(replay, each)
		}
	}
	bot.lock.Unlock()
	for _, each = range replay {
		handle(each)
	}
	for {
		select {
		case <-runningContext.Done():
			return
		case each = <-events:
			handle(each)
		}
	}
}

// give records an event and hands it to the FollowEvents running.
func (bot *account) give(each botropolis.InboxEvent) {
	bot.lock.Lock()
	each.Identifier = int64(len(bot.record) + 1)
	bot.record = append(bot.record, each)
	var events chan botropolis.InboxEvent = bot.events
	bot.lock.Unlock()
	events <- each
}

// sendsTo are the texts sent to person.
func (bot *account) sendsTo(person string) []string {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	var texts []string
	var each sent
	for _, each = range bot.sends {
		if each.to == person {
			texts = append(texts, each.text)
		}
	}
	return texts
}

// allSends are every message sent.
func (bot *account) allSends() []sent {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	return slices.Clone(bot.sends)
}

// triesOf is how many times command was called.
func (bot *account) triesOf(command string) int {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	return bot.tries[command]
}

// allowed says whether person is on the allowlist.
func (bot *account) allowed(person string) bool {
	bot.lock.Lock()
	defer bot.lock.Unlock()
	return bot.allowlist[person]
}

// gateStandIn answers every answer with checked.
type gateStandIn struct {
	checked botropolis.GateChecked
}

// Challenge answers a challenge naming the pages.
func (stand *gateStandIn) Challenge(_ context.Context, person string, pages string) (json.RawMessage, error) {
	var said []byte
	said, _ = json.Marshal(map[string]string{"account": person, "pages": pages})
	return said, nil
}

// Check answers checked.
func (stand *gateStandIn) Check(context.Context, []byte) (botropolis.GateChecked, error) {
	return stand.checked, nil
}

// Stop does nothing.
func (stand *gateStandIn) Stop() {}

// call is one call of the provider's Handler.
type call struct {
	name    string
	account string
	data    string
	texts   []string
}

// provider is a Handler recording each call, its Messages echoing each
// text back, held while hold is open, its Removed failing failRemoved
// times.
type provider struct {
	lock        sync.Mutex
	calls       []call
	hold        chan struct{}
	started     chan string
	failRemoved int
	verdict     Verdict
	cut         map[string]bool
}

// newProvider is a provider letting everyone in with data.
func newProvider() *provider {
	return &provider{started: make(chan string, 100), verdict: Verdict{Pass: true, Data: json.RawMessage(`{"user":42}`)}, cut: map[string]bool{}}
}

// record keeps a call.
func (handler *provider) record(made call) {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	handler.calls = append(handler.calls, made)
}

// Validate lets in by its verdict.
func (handler *provider) Validate(_ context.Context, person string, gathered json.RawMessage) (Verdict, error) {
	handler.record(call{name: "Validate", account: person, data: string(gathered)})
	return handler.verdict, nil
}

// Admitted greets the person.
func (handler *provider) Admitted(callContext context.Context, personal *Session) error {
	handler.record(call{name: "Admitted", account: personal.Account(), data: string(personal.Data())})
	return personal.Send(callContext, "welcome")
}

// Messages echoes each text, waiting while held.
func (handler *provider) Messages(callContext context.Context, personal *Session, messages []Message) error {
	var texts []string
	var each Message
	for _, each = range messages {
		if each.Type == MessageCapabilityResult || each.Type == MessageCapabilityProgress {
			texts = append(texts, each.Type+" "+each.Request)
			continue
		}
		texts = append(texts, each.Text)
	}
	handler.record(call{name: "Messages", account: personal.Account(), data: string(personal.Data()), texts: texts})
	handler.started <- personal.Account()
	handler.lock.Lock()
	var hold chan struct{} = handler.hold
	handler.lock.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-callContext.Done():
			handler.lock.Lock()
			handler.cut[personal.Account()] = true
			handler.lock.Unlock()
			return callContext.Err()
		}
	}
	for _, each = range messages {
		if each.Text == "" {
			continue
		}
		var err error = personal.Send(callContext, "echo "+each.Text)
		if err != nil {
			return err
		}
	}
	return nil
}

// Removed records the account, failing while failRemoved lasts.
func (handler *provider) Removed(_ context.Context, person string) error {
	handler.record(call{name: "Removed", account: person})
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if handler.failRemoved > 0 {
		handler.failRemoved--
		return errors.New("the provider's store is down")
	}
	return nil
}

// callsOf are the calls named name.
func (handler *provider) callsOf(name string) []call {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	var named []call
	var each call
	for _, each = range handler.calls {
		if each.name == name {
			named = append(named, each)
		}
	}
	return named
}

// running is a Kit running in the background, and how to stop it.
type running struct {
	kit  *Kit
	stop context.CancelFunc
	done chan struct{}
}

// end stops the Kit and waits for its Run to return.
func (run running) end() {
	run.stop()
	<-run.done
}

// start runs a Kit on bot, handler and gate, with config's sessions and
// limits, waiting until it follows the inbox.
func start(test *testing.T, bot *account, handler Handler, gateCommands gateCommands, config Config) running {
	test.Helper()
	config.LandingPage = "https://provider.test/start"
	if config.Log == nil {
		config.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	var kit *Kit = newKit(config, handler, bot, gateForEveryKey(gateCommands))
	kit.retry = time.Millisecond
	kit.cacheWait = 300 * time.Millisecond
	var runContext context.Context
	var stop context.CancelFunc
	runContext, stop = context.WithCancel(context.Background())
	var done chan struct{} = make(chan struct{})
	var runUntilStopped func() = func() {
		defer close(done)
		_ = kit.Run(runContext)
	}
	go runUntilStopped()
	var deadline time.Time = time.Now().Add(5 * time.Second)
	for {
		bot.lock.Lock()
		var following bool = bot.events != nil
		bot.lock.Unlock()
		kit.lock.Lock()
		var ready bool = kit.self != ""
		kit.lock.Unlock()
		if following && ready {
			break
		}
		if time.Now().After(deadline) {
			test.Fatal("the kit did not start")
		}
		time.Sleep(time.Millisecond)
	}
	var stopped running = running{kit: kit, stop: stop, done: done}
	test.Cleanup(stopped.end)
	return stopped
}

// eventually waits up to 5 seconds for done to hold.
func eventually(test *testing.T, what string, done func() bool) {
	test.Helper()
	var deadline time.Time = time.Now().Add(5 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			test.Fatalf("never: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// message is a direct message from person.
func message(person string, text string) botropolis.InboxEvent {
	return botropolis.InboxEvent{Type: botropolis.EventMessage, From: person, Conversation: person, Text: text, MessageType: MessageText}
}

// gateForEveryKey starts gateCommands for every seal key.
func gateForEveryKey(commands gateCommands) func(key string) gateCommands {
	return func(string) gateCommands { return commands }
}
