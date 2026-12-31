// botkit's API: a provider's Config, New, and the Kit it runs.

// Package botkit is the SDK for third-party Botropolis bots
// (docs/botkit-design.md): the generic workflow every provider needs, so it
// writes only its own logic, a Handler. botkit gates people (a sealed
// challenge, proof of work and App Attest checked by the `botropolis`
// CLI, and the provider's Validate judging what its pages gathered),
// provisions them (the bot's account kept online, the person let in on
// its allowlist, Handler.Admitted once they add the bot), isolates them
// (each person's messages handed to Handler.Messages in a Session of
// their own, which reaches no other account), and terminates them (on
// the person's removal or Kit.Remove: session stopped, contact and
// allowlist entry removed, Handler.Removed called until it succeeds).
// It wraps the `botropolis` CLI, which a provider's code never reaches.
package botkit

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/gate"
	"github.com/diagramtale/botropolis-botkit/internal/inbox"
	"github.com/diagramtale/botropolis-botkit/internal/limits"
	"github.com/diagramtale/botropolis-botkit/internal/providerdata"
	"github.com/diagramtale/botropolis-botkit/internal/session"
)

// Config is how a provider sets botkit up.
type Config struct {
	// Profile is the bot's Botropolis profile, made on the first Run.
	Profile string
	// CLI is the `botropolis` program, by name or path.
	CLI string
	// Password opens the profile's keys. It is given to the CLI in its
	// environment, never its arguments; the process's environment should
	// hold no other secret. Kit.ChangePassword changes it while botkit
	// runs.
	Password string
	// Gate is the gate's HTTPS address, as the provider's gate link names
	// it: where GateHandler is served.
	Gate string
	// SealKey seals the gate's challenges and each person's Data on its
	// way through their app: 64 hex digits, kept secret. Kit.RotateSealKey
	// changes it while botkit runs.
	SealKey string
	// PreviousSealKey, when not "", is a seal key being retired: what was
	// sealed under it is still accepted for an hour after New, so a
	// restart in the hour after a rotation fails no one. 64 hex digits,
	// not SealKey.
	PreviousSealKey string
	// LandingPage is the HTTPS address of the provider's landing page,
	// the first of its pages, which the app opens in the gate; "" for no
	// pages, when botkit's check alone lets a person in and Validate is
	// never called.
	LandingPage string
	// PassKey, when not "", signs each pass, which then carries the bot's
	// acceptance of the person, so their app adds the bot at once: the
	// Ed25519 private key's 32-byte seed in base64, kept secret. PassKeyIdentifier
	// is its ID in freechat's key file; both or neither
	// (docs/botkit-design.md §A pass signed by the provider's key).
	PassKey           string
	PassKeyIdentifier string
	// Sessions bounds the sessions loaded at once.
	Sessions SessionConfig
	// Limits are the gate's and the messages' caps.
	Limits LimitConfig
	// Words are what botkit tells a person; each left empty is the default.
	Words Words
	// Events are the handlers by event type set at bootstrapping, filling
	// the map Kit.Handle changes; a type botkit handles itself is refused
	// (docs/botkit-design.md §Event handlers by type).
	Events map[string]EventHandler
	// Log is where botkit logs: account IDs and outcomes, never what a
	// person wrote. slog.Default when nil.
	Log *slog.Logger
}

// SessionConfig bounds the sessions loaded at once.
type SessionConfig struct {
	// MostLoaded is the most sessions loaded at once; past it, a new
	// person is told the bot is busy. 500 when 0.
	MostLoaded int
	// QuietAfter is how long a session with nothing to do stays loaded.
	// 10 minutes when 0.
	QuietAfter time.Duration
}

// LimitConfig are the caps, each its default when 0.
type LimitConfig struct {
	// MessagesPerMinute is the most messages one person may write a
	// minute; past it, they are told once. 20 by default.
	MessagesPerMinute int
	// AdmissionsPerHour is the most people let in an hour. 200 by default.
	AdmissionsPerHour int
	// ChallengesPerMinute is the most challenges one account may ask for
	// a minute. 5 by default.
	ChallengesPerMinute int
	// AllChallengesPerMinute is the most challenges everyone together may
	// ask for a minute. 600 by default.
	AllChallengesPerMinute int
}

// Words are what botkit tells a person, in the provider's words.
type Words struct {
	// Busy tells a new person the most sessions are loaded.
	Busy string
	// TooFast tells a person they write past MessagesPerMinute.
	TooFast string
	// Failed tells a person the provider's Handler failed on what they
	// wrote.
	Failed string
}

// The default Words.
const (
	DefaultBusy    string = "I'm with too many people right now. Please write again in a few minutes."
	DefaultTooFast string = "That's a lot of messages at once. I'll answer again in a minute."
	DefaultFailed  string = "Something went wrong on my side, sorry. Please try again in a moment."
)

// The waits before a failed removal is tried again: the first, doubled
// each time up to the longest.
const (
	firstRetry   time.Duration = time.Second
	longestRetry time.Duration = time.Minute
)

// unloadEvery is how often quiet sessions are unloaded, at most: more
// often for sessions quiet after less than two of it.
const unloadEvery time.Duration = time.Minute

// sealKeyPattern is a seal key: 64 hex digits.
var sealKeyPattern *regexp.Regexp = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// historyMessage is one message of a chat's history, as the CLI prints it.
type historyMessage = botropolis.HistoryMessage

// botAccount is the bot's Botropolis account
// (botropolis.BotropolisCommandLine).
type botAccount interface {
	Send(callContext context.Context, person string, text string) error
	Ask(callContext context.Context, person string, text string, options []string) error
	CallCapability(callContext context.Context, person string, capability string, arguments json.RawMessage) (string, error)
	Capabilities(callContext context.Context, person string) ([]botropolis.Capability, error)
	CallMessages(callContext context.Context, person string, capability string, arguments json.RawMessage) (json.RawMessage, error)
	CallDesktop(callContext context.Context, self string, capability string, arguments json.RawMessage, limit time.Duration) (json.RawMessage, error)
	Cancel(callContext context.Context, request string) error
	Latest(callContext context.Context, person string, count int) ([]botropolis.HistoryMessage, error)
	TracesFrom(callContext context.Context, person string, author string, count int) ([]botropolis.HistoryMessage, error)
	SendHiddenTrace(callContext context.Context, person string, text string) error
	AllowlistAdd(callContext context.Context, account string) error
	Preaccept(callContext context.Context, account string, seconds int) (json.RawMessage, error)
	AllowlistRemove(callContext context.Context, account string) error
	RemoveContact(callContext context.Context, account string) error
	Done(callContext context.Context, eventNumber int64) error
	AccountIdentifier(callContext context.Context) (string, error)
	CreateAccount(callContext context.Context) (string, error)
	MarkBot(callContext context.Context) error
	ChangePassword(callContext context.Context, newPassword string) error
	KeepOnline(runningContext context.Context, report func(error))
	FollowEvents(runningContext context.Context, handle func(botropolis.InboxEvent), report func(error))
}

// gateCommands are the gate's commands (botropolis.GateCommandLine).
type gateCommands interface {
	Challenge(callContext context.Context, account string, pages string) (json.RawMessage, error)
	Check(callContext context.Context, answer []byte) (botropolis.GateChecked, error)
	Stop()
}

// event is one thing queued on a person's session: their adding the bot,
// or a message.
type event struct {
	admitted bool
	message  Message
}

// known is a person's data, once read.
type known struct {
	data json.RawMessage
}

// waiting is a person's data from their pass, held until they add the
// bot, and when it was kept: past providerdata.Lifetime, their app's
// cache has expired too, and it is dropped.
type waiting struct {
	data  json.RawMessage
	since time.Time
}

// stripes is how many locks the people's admissions and removals are
// spread over.
const stripes int = 64

// Kit is botkit running for one bot.
type Kit struct {
	config Config
	// passKey signs each pass; nil for none.
	passKey  ed25519.PrivateKey
	handler  Handler
	bot      botAccount
	keys     *sealKeys
	limits   *limits.Limits
	ledger   *inbox.Ledger
	sessions *session.Sessions[event]
	// lanes run each person's events of each registered type, keyed by
	// account and type.
	lanes *session.Sessions[queuedEvent]
	log   *slog.Logger
	base  context.Context
	stop  context.CancelFunc
	retry time.Duration
	// cacheWait is how long Admitted waits for a person's cache.
	cacheWait time.Duration
	// tickerFor starts the ticker unloadQuiet looks for quiet sessions by.
	tickerFor func(period time.Duration) *time.Ticker

	lock sync.Mutex
	// self is the bot's account ID, once Run has read it.
	self string
	// pending is the data of each person let in, until they add the bot
	// or providerdata.Lifetime passes: kept from their pass, or handed
	// back by their app's cache.
	pending map[string]waiting
	// arriving are the people whose Admitted waits for their app's cache.
	arriving map[string]chan struct{}
	// data is each loaded person's data, as read from their chat.
	data map[string]known
	// told are the people told they write too fast, until one of their
	// messages is let through again.
	told map[string]bool
	// removing are the people being removed, until it is done or they
	// are let in again.
	removing map[string]bool
	// handlers are the handlers by event type, from Config.Events and
	// Kit.Handle.
	handlers map[string]EventHandler
	// calls are the calls made on each person's app not yet answered.
	calls    *callBook
	retrying sync.WaitGroup
	// changes keep one person's admission and removal from interleaving.
	changes [stripes]sync.Mutex
}

// New returns botkit for config, calling handler; nothing runs until Run.
func New(config Config, handler Handler) (*Kit, error) {
	if config.Profile == "" || config.CLI == "" || config.Password == "" {
		return nil, errors.New("botkit: Config needs Profile, CLI and Password")
	}
	if !sealKeyPattern.MatchString(config.SealKey) {
		return nil, errors.New("botkit: Config.SealKey must be 64 hex digits")
	}
	if config.PreviousSealKey != "" && (!sealKeyPattern.MatchString(config.PreviousSealKey) || sameKey(config.PreviousSealKey, config.SealKey)) {
		return nil, errors.New("botkit: Config.PreviousSealKey must be 64 hex digits, not Config.SealKey")
	}
	var err error
	if err = httpsAddress(config.Gate); err != nil {
		return nil, fmt.Errorf("botkit: Config.Gate: %w", err)
	}
	if config.LandingPage != "" {
		if err = httpsAddress(config.LandingPage); err != nil {
			return nil, fmt.Errorf("botkit: Config.LandingPage: %w", err)
		}
	}
	if _, err = passKeyOf(config); err != nil {
		return nil, err
	}
	if handler == nil {
		return nil, errors.New("botkit: a Handler is needed")
	}
	if err = checkEvents(config.Events); err != nil {
		return nil, err
	}
	var bot botropolis.BotropolisCommandLine = botropolis.NewBotropolisCommandLine(config.CLI, config.Profile, config.Password)
	var gateFor func(key string) gateCommands = func(key string) gateCommands {
		return botropolis.NewGateCommandLine(config.CLI, config.Gate, key)
	}
	return newKit(config, handler, bot, gateFor), nil
}

// httpsAddress checks address is an absolute HTTPS URL.
func httpsAddress(address string) error {
	var parsed *url.URL
	var err error
	if parsed, err = url.Parse(address); err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return errors.New("must be an https:// address")
	}
	return nil
}

// newKit is New, with the bot's account and the gate's commands for each
// seal key given.
func newKit(config Config, handler Handler, bot botAccount, gateFor func(key string) gateCommands) *Kit {
	config = withDefaults(config)
	var passKey ed25519.PrivateKey
	passKey, _ = passKeyOf(config)
	var kit *Kit = &Kit{config: config, passKey: passKey, handler: handler, bot: bot, keys: newSealKeys(config.SealKey, config.PreviousSealKey, gateFor), log: config.Log, retry: firstRetry, cacheWait: cacheWait, tickerFor: time.NewTicker, pending: map[string]waiting{}, arriving: map[string]chan struct{}{}, data: map[string]known{}, told: map[string]bool{}, removing: map[string]bool{}}
	kit.base, kit.stop = context.WithCancel(context.Background())
	kit.limits = limits.NewLimits(config.Limits.AdmissionsPerHour, config.Limits.ChallengesPerMinute, config.Limits.AllChallengesPerMinute, config.Limits.MessagesPerMinute)
	kit.ledger = inbox.NewLedger(bot, config.Log)
	kit.sessions = session.New(kit.base, kit.runBatch, config.Sessions.MostLoaded, config.Sessions.QuietAfter)
	kit.lanes = session.New(kit.base, kit.runLane, config.Sessions.MostLoaded, config.Sessions.QuietAfter)
	kit.handlers = map[string]EventHandler{}
	kit.calls = newCallBook()
	var eventType string
	var eventHandler EventHandler
	for eventType, eventHandler = range config.Events {
		if eventHandler != nil {
			kit.handlers[eventType] = eventHandler
		}
	}
	return kit
}

// withDefaults is config with each value left empty set to its default.
func withDefaults(config Config) Config {
	var orDefault func(value int, fallback int) int = func(value int, fallback int) int {
		if value > 0 {
			return value
		}
		return fallback
	}
	config.Sessions.MostLoaded = orDefault(config.Sessions.MostLoaded, 500)
	if config.Sessions.QuietAfter <= 0 {
		config.Sessions.QuietAfter = 10 * time.Minute
	}
	config.Limits.MessagesPerMinute = orDefault(config.Limits.MessagesPerMinute, 20)
	config.Limits.AdmissionsPerHour = orDefault(config.Limits.AdmissionsPerHour, 200)
	config.Limits.ChallengesPerMinute = orDefault(config.Limits.ChallengesPerMinute, 5)
	config.Limits.AllChallengesPerMinute = orDefault(config.Limits.AllChallengesPerMinute, 600)
	if config.Words.Busy == "" {
		config.Words.Busy = DefaultBusy
	}
	if config.Words.TooFast == "" {
		config.Words.TooFast = DefaultTooFast
	}
	if config.Words.Failed == "" {
		config.Words.Failed = DefaultFailed
	}
	if config.Log == nil {
		config.Log = slog.Default()
	}
	return config
}

// GateHandler serves the gate the app calls, POST /challenge and POST
// /answer, relative to where it is mounted: mount it at Config.Gate with
// http.StripPrefix.
func (kit *Kit) GateHandler() http.Handler {
	return gate.Gate{
		Challenger:  kit.keys,
		Checker:     kit.keys,
		LandingPage: kit.config.LandingPage,
		Validate:    kit.validate,
		Admitter:    kit.admit,
		Limits:      kit.limits,
		Log:         kit.log,
	}.Handler()
}

// validate asks the provider's Validate, keeping its data within
// LargestData and the cache's cap once sealed: Data that is not is the
// provider's error, logged by the gate, the person not let in.
func (kit *Kit) validate(callContext context.Context, account string, gathered json.RawMessage) (bool, json.RawMessage, error) {
	var verdict Verdict
	var err error
	if verdict, err = kit.handler.Validate(callContext, account, gathered); err != nil {
		return false, nil, err
	}
	if len(verdict.Data) > LargestData || (len(verdict.Data) > 0 && !json.Valid(verdict.Data)) {
		return false, nil, fmt.Errorf("botkit: Validate's Data is not JSON of at most %d bytes", LargestData)
	}
	if verdict.Pass && len(verdict.Data) > 0 {
		if _, err = kit.keys.Seal(account, verdict.Data); err != nil {
			return false, nil, fmt.Errorf("botkit: Validate's Data does not fit the cache once sealed: %w", err)
		}
	}
	return verdict.Pass, verdict.Data, nil
}

// admit lets a person who passed the gate in (gate.Admitter): their data
// sealed into the pass as the bot provider data cache, which their app
// hands back should the bot restart meanwhile; on the bot's allowlist;
// their data kept until they add the bot; the bot named as what their app
// adds. A seal that fails lets no one in: the error is the answer's.
func (kit *Kit) admit(callContext context.Context, account string, data json.RawMessage) (gate.Pass, error) {
	kit.lock.Lock()
	var self string = kit.self
	kit.lock.Unlock()
	if self == "" {
		return gate.Pass{}, gate.ErrNotReady
	}
	var pass gate.Pass = gate.Pass{Bot: self, Contacts: []string{self}}
	var err error
	if len(data) > 0 {
		if pass.ProviderData, err = kit.keys.Seal(account, data); err != nil {
			return gate.Pass{}, fmt.Errorf("sealing the person's data: %w", err)
		}
	}
	var change *sync.Mutex = kit.change(account)
	change.Lock()
	kit.lock.Lock()
	delete(kit.removing, account)
	kit.lock.Unlock()
	err = kit.bot.AllowlistAdd(callContext, account)
	change.Unlock()
	if err != nil {
		return gate.Pass{}, err
	}
	if kit.passKey != nil {
		kit.signPass(callContext, account, &pass)
	}
	kit.lock.Lock()
	kit.pending[account] = waiting{data: append(json.RawMessage(nil), data...), since: time.Now()}
	kit.lock.Unlock()
	kit.log.Info("a person let in", "account", account)
	return pass, nil
}

// change is the lock of the account's stripe.
func (kit *Kit) change(account string) *sync.Mutex {
	var hashed hash.Hash32 = fnv.New32a()
	_, _ = hashed.Write([]byte(account))
	return &kit.changes[hashed.Sum32()%uint32(stripes)]
}

// Run makes or finds the bot's account, keeps it online, and follows its
// inbox, handing each person's events to the Handler, until callContext ends;
// then it stops every session and waits for them. It returns an error
// only when the account cannot be had.
func (kit *Kit) Run(callContext context.Context) error {
	var err error
	if _, err = kit.bot.CreateAccount(callContext); err != nil && !errors.Is(err, botropolis.ErrAccountExists) {
		return fmt.Errorf("botkit: making the bot's account: %w", err)
	}
	if err = kit.bot.MarkBot(callContext); err != nil {
		return fmt.Errorf("botkit: marking the account a bot: %w", err)
	}
	var self string
	if self, err = kit.bot.AccountIdentifier(callContext); err != nil {
		return fmt.Errorf("botkit: reading the bot's account: %w", err)
	}
	kit.lock.Lock()
	kit.self = self
	kit.lock.Unlock()
	kit.log.Info("botkit running", "bot", self)
	var report func(error) = func(failure error) {
		kit.log.Error("botkit", "error", failure.Error())
	}
	var running sync.WaitGroup
	var keepOnline func() = func() {
		defer running.Done()
		kit.bot.KeepOnline(callContext, report)
	}
	var handleEach func(botropolis.InboxEvent) = func(each botropolis.InboxEvent) { kit.handle(callContext, each) }
	var followTheInbox func() = func() {
		defer running.Done()
		kit.bot.FollowEvents(callContext, handleEach, report)
	}
	var unloadTheQuiet func() = func() {
		defer running.Done()
		kit.unloadQuiet(callContext)
	}
	running.Add(3)
	go keepOnline()
	go followTheInbox()
	go unloadTheQuiet()
	running.Wait()
	kit.stop()
	kit.sessions.Wait()
	kit.lanes.Wait()
	kit.retrying.Wait()
	kit.keys.stop()
	return nil
}

// unloadPeriod is how often quiet sessions are looked for: half of
// quietAfter, so one is unloaded at most half as late again, but never
// more often than every millisecond nor less often than unloadEvery.
func unloadPeriod(quietAfter time.Duration) time.Duration {
	return max(time.Millisecond, min(unloadEvery, quietAfter/2))
}

// unloadQuiet unloads quiet sessions, and drops the data of people let
// in who never added the bot, every unloadPeriod, until callContext ends.
func (kit *Kit) unloadQuiet(callContext context.Context) {
	var ticker *time.Ticker = kit.tickerFor(unloadPeriod(kit.config.Sessions.QuietAfter))
	defer ticker.Stop()
	for {
		select {
		case <-callContext.Done():
			return
		case <-ticker.C:
		}
		kit.forgetData(kit.sessions.UnloadQuiet())
		kit.lanes.UnloadQuiet()
		kit.dropExpired(time.Now())
		kit.keys.expire()
	}
}

// dropExpired drops the data of the people who were let in and have not
// added the bot within providerdata.Lifetime: their pass's cache has
// expired too, so the gate is theirs to pass again.
func (kit *Kit) dropExpired(now time.Time) {
	kit.lock.Lock()
	defer kit.lock.Unlock()
	var account string
	var held waiting
	for account, held = range kit.pending {
		if now.Sub(held.since) >= providerdata.Lifetime {
			delete(kit.pending, account)
		}
	}
}

// forgetData drops what is read of each account's data.
func (kit *Kit) forgetData(accounts []string) {
	kit.lock.Lock()
	defer kit.lock.Unlock()
	var account string
	for _, account = range accounts {
		delete(kit.data, account)
	}
}

// RotateSealKey makes newSealKey, 64 hex digits, the key every new
// challenge and cache is sealed under, while botkit runs. What was sealed
// under the key it replaces is still accepted for an hour (a challenge
// lasts 2 minutes, a cache at most an hour), then refused, so no one fails
// during the change; a key retired earlier and still accepted is dropped.
// The provider keeps newSealKey as Config.SealKey for its next start, and
// the key it replaces as Config.PreviousSealKey should that start come
// within the hour.
func (kit *Kit) RotateSealKey(newSealKey string) error {
	var err error
	if err = kit.keys.rotate(newSealKey); err != nil {
		return err
	}
	kit.log.Info("the seal key rotated; the previous one is accepted for an hour")
	return nil
}

// ChangePassword locks the bot's keys under newPassword, while botkit
// runs, opening them with the password botkit runs with, in one
// transaction: `listen` and `inbox --follow` stopped first, as a
// running `listen` would lock them under the old password again; then
// runs every later command, and those two again at once, with
// newPassword. The gate keeps answering, and messages that arrive
// meanwhile are delivered. From then on only newPassword opens the
// keys: the provider saves it as Config.Password for its next start,
// before calling this, so it is never lost. Keys already under
// newPassword are left as they are, so calling it again is safe. On an
// error, whether the keys changed is unknown, and they may already be
// under newPassword, as when the Keychain refuses it: the provider
// calls it again with the same newPassword, or restarts with it. It
// waits for `listen`, `inbox --follow` and any command of the bot's
// running to end, giving up when callContext ends; a Handler method may
// call it, as events are handled apart from `inbox --follow`.
func (kit *Kit) ChangePassword(callContext context.Context, newPassword string) error {
	if newPassword == "" {
		return errors.New("botkit: a new password is needed")
	}
	var err error
	if err = kit.bot.ChangePassword(callContext, newPassword); err != nil {
		return fmt.Errorf("botkit: changing the password: %w", err)
	}
	kit.log.Info("the bot's password changed")
	return nil
}

// Remove ends the provider's service to account, as the person removing
// the bot does: their session stopped, the contact and their place on the
// allowlist removed, and Handler.Removed called; nil once done, or once
// the person is found let in again meanwhile, when they are left in and
// Removed is not called. A failed step is tried again, with a growing
// wait, until it is done or callContext ends, when callContext's error is
// returned.
func (kit *Kit) Remove(callContext context.Context, account string) error {
	kit.forget(account)
	return kit.settle(callContext, account)
}
