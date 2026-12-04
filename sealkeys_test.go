// Tests of rotating the seal key and changing the password while botkit
// runs (docs/botkit-design.md §Rotating the secrets).

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/providerdata"
)

// The seal keys of the rotation tests.
const (
	oldKey string = "1111111111111111111111111111111111111111111111111111111111111111"
	newKey string = "2222222222222222222222222222222222222222222222222222222222222222"
	// laterKey is a key rotated to after newKey
	laterKey string = "3333333333333333333333333333333333333333333333333333333333333333"
)

// keyedAnswer is an answer to a keyedGate's challenge: the key it was
// sealed under, and the challenge's ID.
type keyedAnswer struct {
	Key       string `json:"key"`
	Challenge string `json:"challenge"`
}

// keyedGate is `gate check` under one seal key, as the CLI checks: an
// answer whose challenge was sealed under another key refused as "seal",
// and each challenge let through once.
type keyedGate struct {
	key     string
	lock    sync.Mutex
	taken   map[string]bool
	stopped bool
	// beforeCheck, when set, runs as a check starts, before the gate
	// looks whether it is stopped
	beforeCheck func()
}

// Challenge is a challenge sealed under the gate's key.
func (gate *keyedGate) Challenge(_ context.Context, account string, _ string) (json.RawMessage, error) {
	var said []byte
	said, _ = json.Marshal(keyedAnswer{Key: gate.key, Challenge: "for-" + account})
	return said, nil
}

// Check lets through an answer sealed under the gate's key, once; once
// stopped, it fails, as the CLI's does.
func (gate *keyedGate) Check(_ context.Context, answer []byte) (botropolis.GateChecked, error) {
	var read keyedAnswer
	_ = json.Unmarshal(answer, &read)
	if gate.beforeCheck != nil {
		gate.beforeCheck()
	}
	gate.lock.Lock()
	defer gate.lock.Unlock()
	if gate.stopped {
		return botropolis.GateChecked{}, botropolis.ErrCheckStopped
	}
	if read.Key != gate.key {
		return botropolis.GateChecked{Refused: refusedSeal}, nil
	}
	if gate.taken[read.Challenge] {
		return botropolis.GateChecked{Refused: "taken"}, nil
	}
	gate.taken[read.Challenge] = true
	return botropolis.GateChecked{Passed: true, Account: alice, Challenge: read.Challenge}, nil
}

// Stop records the check stopped.
func (gate *keyedGate) Stop() {
	gate.lock.Lock()
	defer gate.lock.Unlock()
	gate.stopped = true
}

// keyedGates starts a keyedGate for each key, keeping each.
type keyedGates struct {
	lock    sync.Mutex
	started map[string]*keyedGate
}

// gateFor starts the gate for key.
func (gates *keyedGates) gateFor(key string) gateCommands {
	gates.lock.Lock()
	defer gates.lock.Unlock()
	var started *keyedGate = &keyedGate{key: key, taken: map[string]bool{}}
	gates.started[key] = started
	return started
}

// isStopped says whether the gate for key was stopped.
func (gates *keyedGates) isStopped(key string) bool {
	gates.lock.Lock()
	var gate *keyedGate = gates.started[key]
	gates.lock.Unlock()
	gate.lock.Lock()
	defer gate.lock.Unlock()
	return gate.stopped
}

// answerUnder is an answer to challenge, sealed under key.
func answerUnder(key string, challenge string) []byte {
	var said []byte
	said, _ = json.Marshal(keyedAnswer{Key: key, Challenge: challenge})
	return said
}

// TestARotatedKeyAcceptsTheOldOneForAnHourEachChallengeOnce rotates the
// seal key: a new challenge is sealed under the new key; one sealed under
// the old key is still let through, once; and, the hour up, refused, its
// check stopped.
func TestARotatedKeyAcceptsTheOldOneForAnHourEachChallengeOnce(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(oldKey, "", gates.gateFor)
	var now time.Time = time.Now()
	keys.clock = func() time.Time { return now }
	var callContext context.Context = context.Background()
	var checked botropolis.GateChecked
	checked, _ = keys.Check(callContext, answerUnder(oldKey, "before"))
	if !checked.Passed {
		test.Fatalf("a challenge refused before the rotation: %+v", checked)
	}
	var err error
	if err = keys.rotate(newKey); err != nil {
		test.Fatal(err)
	}
	// the old key keeps its check, and the challenges it let through
	checked, _ = keys.Check(callContext, answerUnder(oldKey, "before"))
	if checked.Passed || checked.Refused != "taken" {
		test.Fatalf("a challenge let through before the rotation let through again: %+v", checked)
	}
	var challenge json.RawMessage
	challenge, _ = keys.Challenge(callContext, alice, "")
	if !strings.Contains(string(challenge), newKey) {
		test.Fatalf("a new challenge not under the new key: %s", challenge)
	}
	checked, _ = keys.Check(callContext, answerUnder(oldKey, "one"))
	if !checked.Passed {
		test.Fatalf("an old challenge refused after the rotation: %+v", checked)
	}
	checked, _ = keys.Check(callContext, answerUnder(oldKey, "one"))
	if checked.Passed || checked.Refused != "taken" {
		test.Fatalf("an old challenge let through twice: %+v", checked)
	}
	checked, _ = keys.Check(callContext, answerUnder(newKey, "two"))
	if !checked.Passed {
		test.Fatalf("a new challenge refused: %+v", checked)
	}
	now = now.Add(providerdata.Lifetime)
	checked, _ = keys.Check(callContext, answerUnder(oldKey, "three"))
	if checked.Passed || checked.Refused != refusedSeal {
		test.Fatalf("an old challenge let through after the hour: %+v", checked)
	}
	keys.expire()
	if !gates.started[oldKey].stopped || gates.started[newKey].stopped {
		test.Error("the old key's check not stopped once its hour was up, or the new one's stopped")
	}
}

// TestACacheUnderTheOldKeyOpensForAnHour seals a person's data under the
// old key, rotates, and opens it under either key; the hour up, it is
// refused.
func TestACacheUnderTheOldKeyOpensForAnHour(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(oldKey, "", gates.gateFor)
	var now time.Time = time.Now()
	keys.clock = func() time.Time { return now }
	var sealed json.RawMessage
	var err error
	if sealed, err = keys.Seal(alice, json.RawMessage(`{"user":42}`)); err != nil {
		test.Fatal(err)
	}
	var trace string = providerdata.TracePrefix + string(sealed)
	if err = keys.rotate(newKey); err != nil {
		test.Fatal(err)
	}
	var data json.RawMessage
	if data, err = keys.Open(alice, trace); err != nil || string(data) != `{"user":42}` {
		test.Fatalf("a cache under the old key not opened: %s, %v", data, err)
	}
	now = now.Add(providerdata.Lifetime)
	if _, err = keys.Open(alice, trace); err == nil {
		test.Fatal("a cache under the old key opened after the hour")
	}
	var unrotated *sealKeys = newSealKeys(newKey, "", gates.gateFor)
	if _, err = unrotated.Open(alice, trace); err == nil {
		test.Fatal("a cache under another key opened with no previous key")
	}
}

// TestAChallengeUnderAnotherKeyIsRefusedWithNoPreviousKey starts with no
// previous key: a challenge sealed under any other key is refused for its
// seal.
func TestAChallengeUnderAnotherKeyIsRefusedWithNoPreviousKey(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(newKey, "", gates.gateFor)
	var checked botropolis.GateChecked
	var err error
	checked, err = keys.Check(context.Background(), answerUnder(oldKey, "one"))
	if err != nil || checked.Passed || checked.Refused != refusedSeal {
		test.Fatalf("a challenge under another key: %+v, %v", checked, err)
	}
}

// TestAnAnswerRacingThePreviousKeysEndIsRefused has the previous key's
// check stopped between the answer finding the key accepted and checking
// under it: the answer is refused for its seal, and the check is not
// started again.
func TestAnAnswerRacingThePreviousKeysEndIsRefused(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(newKey, oldKey, gates.gateFor)
	gates.started[oldKey].Stop()
	var checked botropolis.GateChecked
	var err error
	checked, err = keys.Check(context.Background(), answerUnder(oldKey, "one"))
	if err != nil || checked.Passed || checked.Refused != refusedSeal {
		test.Fatalf("an answer under a stopped previous key: %+v, %v", checked, err)
	}
}

// TestAnAnswerRacingTwoRotationsIsCheckedUnderTheKeyCurrentNow has the
// current key's check stopped while an answer is checked under it, two
// rotations having retired and then dropped that key: the answer is
// checked again under the key current now, and refused for its seal, not
// failed as a check that could not judge.
func TestAnAnswerRacingTwoRotationsIsCheckedUnderTheKeyCurrentNow(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(oldKey, "", gates.gateFor)
	var rotateTwice func() = func() {
		_ = keys.rotate(newKey)
		_ = keys.rotate(laterKey)
	}
	gates.started[oldKey].beforeCheck = rotateTwice
	var checked botropolis.GateChecked
	var err error
	checked, err = keys.Check(context.Background(), answerUnder(oldKey, "one"))
	if !gates.isStopped(oldKey) {
		test.Fatal("the first key's check was not stopped by the rotations")
	}
	if err != nil || checked.Passed || checked.Refused != refusedSeal {
		test.Fatalf("an answer racing two rotations: %+v, %v", checked, err)
	}
	checked, err = keys.Check(context.Background(), answerUnder(laterKey, "two"))
	if err != nil || !checked.Passed {
		test.Fatalf("an answer under the key current now: %+v, %v", checked, err)
	}
}

// TestTheRetiredKeysCheckIsStoppedOnceItsHourIsUp runs the Kit's
// unloading with the previous key's hour up: its check is stopped, the
// current one's left running.
func TestTheRetiredKeysCheckIsStoppedOnceItsHourIsUp(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var config Config = Config{SealKey: newKey, PreviousSealKey: oldKey, Sessions: SessionConfig{QuietAfter: time.Hour}}
	var kit *Kit = newKit(config, newProvider(), newAccount(), gates.gateFor)
	kit.keys.clock = func() time.Time { return time.Now().Add(providerdata.Lifetime) }
	kit.tickerFor = func(time.Duration) *time.Ticker { return time.NewTicker(time.Millisecond) }
	var unloading context.Context
	var stop context.CancelFunc
	unloading, stop = context.WithCancel(context.Background())
	defer stop()
	go kit.unloadQuiet(unloading)
	var retiredStopped func() bool = func() bool {
		return gates.isStopped(oldKey)
	}
	eventually(test, "the retired key's check stopped", retiredStopped)
	if gates.isStopped(newKey) {
		test.Error("the current key's check stopped")
	}
}

// TestAPreviousKeyIsAcceptedForAnHourAfterStart starts with
// Config.PreviousSealKey, as after a restart in the hour after a
// rotation: what was sealed under it is let through.
func TestAPreviousKeyIsAcceptedForAnHourAfterStart(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(newKey, oldKey, gates.gateFor)
	var checked botropolis.GateChecked
	checked, _ = keys.Check(context.Background(), answerUnder(oldKey, "one"))
	if !checked.Passed {
		test.Fatalf("a challenge under the previous key refused: %+v", checked)
	}
	keys.clock = func() time.Time { return time.Now().Add(providerdata.Lifetime) }
	checked, _ = keys.Check(context.Background(), answerUnder(oldKey, "two"))
	if checked.Passed {
		test.Fatal("a challenge under the previous key let through after the hour")
	}
}

// TestABadOrRepeatedKeyIsRefused refuses a new seal key that is not 64
// hex digits, or the current one, whatever its case; and New refuses such
// a Config.PreviousSealKey.
func TestABadOrRepeatedKeyIsRefused(test *testing.T) {
	var gates *keyedGates = &keyedGates{started: map[string]*keyedGate{}}
	var keys *sealKeys = newSealKeys(strings.Repeat("a", 64), "", gates.gateFor)
	var refused string
	for _, refused = range []string{"", "short", strings.Repeat("g", 64), strings.Repeat("a", 64), strings.Repeat("A", 64)} {
		if keys.rotate(refused) == nil {
			test.Errorf("rotated to %q", refused)
		}
	}
	var err error
	var config Config = Config{Profile: "bot", CLI: "botropolis", Password: "pw", Gate: "https://provider.test/gate", SealKey: sealKey}
	for _, refused = range []string{"short", sealKey, strings.ToUpper(sealKey)} {
		config.PreviousSealKey = refused
		if _, err = New(config, newProvider()); err == nil || !strings.Contains(err.Error(), "PreviousSealKey") {
			test.Errorf("New took the previous key %q: %v", refused, err)
		}
	}
	config.PreviousSealKey = oldKey
	if _, err = New(config, newProvider()); err != nil {
		test.Errorf("New refused a good previous key: %v", err)
	}
}

// TestKitChangePasswordChangesTheBotsPassword changes the password through
// the Kit while it runs: an empty one refused, one whose context has
// ended given up with its cause, a failure returned, a good one passed to
// the bot's account.
func TestKitChangePasswordChangesTheBotsPassword(test *testing.T) {
	var bot *account = newAccount()
	var run running = start(test, bot, newProvider(), passing(alice), Config{})
	var err error
	if err = run.kit.ChangePassword(context.Background(), ""); err == nil {
		test.Error("an empty password taken")
	}
	var ended context.Context
	var end context.CancelCauseFunc
	ended, end = context.WithCancelCause(context.Background())
	var givenUp error = errors.New("the admin gave up")
	end(givenUp)
	if err = run.kit.ChangePassword(ended, "fresh"); !errors.Is(err, givenUp) {
		test.Errorf("a change whose context ended: %v", err)
	}
	bot.fail("account password", 1)
	if err = run.kit.ChangePassword(context.Background(), "fresh"); err == nil {
		test.Error("a failed change not returned")
	}
	if err = run.kit.ChangePassword(context.Background(), "fresh"); err != nil {
		test.Fatal(err)
	}
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if bot.password != "fresh" {
		test.Errorf("the bot's password %q", bot.password)
	}
}

// changingHandler is a provider whose Messages changes the bot's
// password through kit, then sends, sending on what it got.
type changingHandler struct {
	*provider
	kit     *Kit
	changed chan error
}

// Messages changes the password to "the-new", then answers the person.
func (handler *changingHandler) Messages(callContext context.Context, personal *Session, _ []Message) error {
	var err error = handler.kit.ChangePassword(callContext, "the-new")
	handler.changed <- err
	if err != nil {
		return err
	}
	return personal.Send(callContext, "changed")
}

// TestAHandlerMayChangeThePassword runs a Kit on the botropolis
// stand-in, its Handler's Messages calling ChangePassword while
// `inbox --follow` and `listen` run: the change succeeds, the keys are
// locked under the new password, and the Handler's send after it, and
// the long runs started again, run with it.
func TestAHandlerMayChangeThePassword(test *testing.T) {
	var standIn string
	var err error
	if standIn, err = filepath.Abs("internal/botropolis/testdata/botropolis-stand-in.sh"); err != nil {
		test.Fatal(err)
	}
	var records string = test.TempDir()
	test.Setenv("STAND_IN_RECORDS", records)
	var events string = filepath.Join(test.TempDir(), "events")
	var line string = `{"id":1,"type":"message","from":"` + alice + `","conversation":"` + alice + `","text":"rotate","message_type":"text"}` + "\n"
	if err = os.WriteFile(events, []byte(line), 0o600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_EVENTS", events)
	var handler *changingHandler = &changingHandler{provider: newProvider(), changed: make(chan error, 1)}
	var config Config = Config{LandingPage: "https://provider.test/start", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var bot botropolis.BotropolisCommandLine = botropolis.NewBotropolisCommandLine(standIn, "onboarding", "the-old")
	handler.kit = newKit(config, handler, bot, gateForEveryKey(passing(alice)))
	var runContext context.Context
	var stop context.CancelFunc
	runContext, stop = context.WithCancel(context.Background())
	var done chan struct{} = make(chan struct{})
	var run func() = func() {
		defer close(done)
		_ = handler.kit.Run(runContext)
	}
	go run()
	defer func() { stop(); <-done }()
	select {
	case err = <-handler.changed:
	case <-time.After(5 * time.Second):
		test.Fatal("the Handler's change never ended")
	}
	if err != nil {
		test.Fatal(err)
	}
	var keys []byte
	if keys, err = os.ReadFile(filepath.Join(records, "keys-under")); err != nil || string(keys) != "the-new" {
		test.Fatalf("the keys locked under %q: %v", keys, err)
	}
	var environments func() string = func() string {
		var read []byte
		read, _ = os.ReadFile(filepath.Join(records, "environment"))
		return string(read)
	}
	var sentWithTheNew func() bool = func() bool {
		var each string
		for _, each = range strings.Split(environments(), "== ") {
			if strings.HasPrefix(each, "send ") && strings.Contains(each, "BOTROPOLIS_PASSWORD=the-new\n") {
				return true
			}
		}
		return false
	}
	eventually(test, "the Handler's send with the new password", sentWithTheNew)
	var followedWithTheNew func() bool = func() bool {
		var each string
		for _, each = range strings.Split(environments(), "== ") {
			if strings.HasPrefix(each, "inbox --follow") && strings.Contains(each, "BOTROPOLIS_PASSWORD=the-new\n") {
				return true
			}
		}
		return false
	}
	eventually(test, "inbox --follow started again with the new password", followedWithTheNew)
}
