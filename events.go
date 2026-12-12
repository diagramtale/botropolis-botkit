// What botkit does with each inbox event: a person's message onto their
// session, their adding the bot greeted, their removal ended, the done
// position moved.

package botkit

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/providerdata"
	"github.com/diagramtale/botropolis-botkit/internal/session"
)

// dataTracePrefix starts the hidden trace keeping a person's data in
// their chat with the bot, written each time they are let in, before the
// Handler is told: the newest is the one read.
const dataTracePrefix string = "botkit-data "

// noteTracePrefix starts each hidden trace a provider keeps with
// Session.Note, so a note is never read as the person's data, nor the
// data as a note.
const noteTracePrefix string = "botkit-note "

// handle acts on one event, in the order the inbox gives them; one begun
// already, or behind the done position, is passed over. An event of a
// type with a registered handler goes to it (toHandler), beside the
// person's Messages and not counted among their messages a minute. A
// message, a cache or a capability's answer in a group is not one
// person's, and is left (docs/botkit-design.md §3); a capability's
// answers with no handler count among the person's few messages a
// minute, those past it left unsaid. One too large to read is logged at
// Error and passed over, the requester's "Skip the unreadable line"
// (docs/botkit-design.md §3).
func (kit *Kit) handle(callContext context.Context, each botropolis.InboxEvent) {
	if !kit.ledger.Begin(each.Identifier) {
		return
	}
	var identifier int64 = each.Identifier
	var handled func() = func() {
		kit.ledger.Finish(callContext, identifier)
	}
	kit.lock.Lock()
	var self string = kit.self
	kit.lock.Unlock()
	if each.Type == botropolis.EventCapabilityResult && each.From != "" && each.Conversation == each.From {
		// answered: no longer to be cancelled
		kit.calls.ended(each.From, each.Request)
	}
	if each.Type == botropolis.EventCapabilitiesChanged && each.Account != "" {
		// the person's own event, in their lane, though no message of theirs
		each.From = each.Account
		each.Conversation = each.Account
	}
	var handler EventHandler
	if !ownedTypes[each.Type] {
		handler = kit.registered(each.Type)
	}
	switch {
	case each.Type == botropolis.EventOversized:
		kit.log.Error("an event too large to read passed over", "account", each.From, "event", each.Identifier)
		handled()
	case handler != nil && each.From != "" && each.From != self && each.Conversation == each.From:
		kit.toHandler(callContext, handler, each, handled)
	case each.Type == botropolis.EventMessage && each.From != "" && each.From != self && each.Conversation == each.From && each.MessageType == botropolis.MessageTrace && strings.HasPrefix(each.Text, providerdata.TracePrefix):
		kit.receiveCache(each.From, each.Text)
		handled()
	case each.Type == botropolis.EventMessage && each.From != "" && each.From != self && each.Conversation == each.From:
		if !kit.mayTalk(callContext, each.From) {
			handled()
			return
		}
		var messageType string = each.MessageType
		if messageType == "" {
			messageType = MessageText
		}
		kit.enqueue(callContext, each.From, event{message: Message{Hash: each.Hash, From: each.From, Type: messageType, Text: each.Text}}, handled)
	case (each.Type == botropolis.EventCapabilityResult || each.Type == botropolis.EventCapabilityProgress) && each.From != "" && each.From != self && each.Conversation == each.From:
		if !kit.limits.MayTalk(each.From) {
			kit.log.Warn("a capability's answer past the person's few a minute; left", "account", each.From)
			handled()
			return
		}
		var output json.RawMessage = each.Output
		if each.Type == botropolis.EventCapabilityProgress {
			output = each.Progress
		}
		kit.enqueue(callContext, each.From, event{message: Message{From: each.From, Type: each.Type, Request: each.Request, Output: output, Failure: each.Failure}}, handled)
	case each.Type == botropolis.EventContactAccepted && each.Contact != "":
		kit.enqueue(callContext, each.Contact, event{admitted: true}, handled)
	case each.Type == botropolis.EventContactRemoved && each.Contact != "":
		kit.forget(each.Contact)
		var removed string = each.Contact
		var settleThenFinish func() = func() {
			defer kit.retrying.Done()
			if kit.settle(callContext, removed) == nil {
				handled()
			}
		}
		kit.retrying.Add(1)
		go settleThenFinish()
	default:
		handled()
	}
}

// enqueue queues the event on the person's session; with no room for it,
// they are told the bot is busy, and it is handled.
func (kit *Kit) enqueue(callContext context.Context, account string, queued event, handled func()) {
	if kit.sessions.Enqueue(account, session.Item[event]{Event: queued, Handled: handled}) {
		return
	}
	kit.log.Info("no room for a session", "account", account)
	kit.tell(callContext, account, kit.config.Words.Busy)
	handled()
}

// mayTalk says whether the person's message is within their few a
// minute; past it, they are told once until one is let through again.
func (kit *Kit) mayTalk(callContext context.Context, account string) bool {
	var allowed bool = kit.limits.MayTalk(account)
	kit.lock.Lock()
	var told bool = kit.told[account]
	if allowed {
		delete(kit.told, account)
	} else {
		kit.told[account] = true
	}
	kit.lock.Unlock()
	if !allowed && !told {
		kit.tell(callContext, account, kit.config.Words.TooFast)
	}
	return allowed
}

// tell sends the person text, logging a failure.
func (kit *Kit) tell(callContext context.Context, account string, text string) {
	var err error = kit.bot.Send(callContext, account, text)
	if err != nil {
		kit.log.Error("telling a person failed", "account", account, "error", err.Error())
	}
}

// runBatch runs one batch of a person's events on the Handler: Admitted
// first if they added the bot, then their messages. A Handler's error is
// logged with the account and told to the person in plain words. Their
// data is read, or kept, before the Handler is called: a failure is tried
// again until it is done, and with the run ending first, nothing is
// called and the batch is left to be read again after a restart.
func (kit *Kit) runBatch(callContext context.Context, account string, events []event) {
	var admitted bool
	var messages []Message
	var each event
	for _, each = range events {
		if each.admitted {
			admitted = true
			continue
		}
		messages = append(messages, each.message)
	}
	var data json.RawMessage
	var err error
	if data, err = kit.dataOf(callContext, account, admitted); err != nil {
		return
	}
	kit.lock.Lock()
	var self string = kit.self
	kit.lock.Unlock()
	var personal *Session = &Session{account: account, data: data, bot: kit.bot, self: self, calls: kit.calls}
	if admitted {
		kit.log.Info("a person added the bot", "account", account)
		if err = kit.handler.Admitted(callContext, personal); err != nil {
			kit.failed(callContext, account, "Admitted", err)
		}
	}
	if len(messages) > 0 && callContext.Err() == nil {
		if err = kit.handler.Messages(callContext, personal, messages); err != nil {
			kit.failed(callContext, account, "Messages", err)
		}
	}
}

// failed logs a Handler's failure with the account, never what the person
// wrote, and tells them, unless their session was stopped, as when they
// removed the bot: then there is no one to tell, and the log says so.
func (kit *Kit) failed(callContext context.Context, account string, call string, err error) {
	if callContext.Err() != nil {
		kit.log.Error("the handler failed as the person's session stopped; not told", "account", account, "call", call, "error", err.Error())
		return
	}
	kit.log.Error("the handler failed", "account", account, "call", call, "error", err.Error())
	kit.tell(callContext, account, kit.config.Words.Failed)
}

// cacheWait is how long Admitted waits for the person's app to hand back
// their bot provider data cache, when botkit holds none of their data, as
// after a restart between their pass and their adding the bot.
const cacheWait time.Duration = 15 * time.Second

// receiveCache keeps the data a person's app handed back in its bot
// provider data cache, once its seal, account and expiry hold, unless
// their data is known already; whoever waits for it is woken. A cache
// refused is logged as a warning: an app's cache past its hour, or one
// not sealed by this bot.
func (kit *Kit) receiveCache(account string, trace string) {
	var data json.RawMessage
	var err error
	if data, err = kit.keys.Open(account, trace); err != nil {
		kit.log.Warn("a bot provider data cache refused", "account", account, "error", err.Error())
		return
	}
	kit.lock.Lock()
	defer kit.lock.Unlock()
	var have bool
	_, have = kit.data[account]
	var held bool
	_, held = kit.pending[account]
	if !have && !held {
		kit.pending[account] = waiting{data: data, since: time.Now()}
	}
	var arriving chan struct{} = kit.arriving[account]
	if arriving != nil {
		close(arriving)
		delete(kit.arriving, account)
	}
}

// awaitCache waits, at most cacheWait, for the person's app to hand back
// their cache.
func (kit *Kit) awaitCache(callContext context.Context, account string) {
	kit.lock.Lock()
	var held bool
	_, held = kit.pending[account]
	if held {
		kit.lock.Unlock()
		return
	}
	var arriving chan struct{} = kit.arriving[account]
	if arriving == nil {
		arriving = make(chan struct{})
		kit.arriving[account] = arriving
	}
	kit.lock.Unlock()
	var timer *time.Timer = time.NewTimer(kit.cacheWait)
	defer timer.Stop()
	select {
	case <-arriving:
	case <-timer.C:
	case <-callContext.Done():
	}
}

// dataOf is the person's data: kept in memory once read; on their
// adding the bot, what Validate gave, kept from their pass or handed back
// by their app's bot provider data cache, written into their chat as a
// hidden trace so a restart finds it, even when Validate gave none, so a
// person let in again while their chat survives does not get their
// earlier data, unless botkit restarted with no data to hand it back
// (nothing is written then, so their earlier record is read;
// botkit-design.md); otherwise read from the newest such trace
// (dataBack). A write or read that fails is tried again until it is
// done; an error only when callContext ends first.
func (kit *Kit) dataOf(callContext context.Context, account string, admitted bool) (json.RawMessage, error) {
	if admitted && kit.config.LandingPage != "" {
		kit.lock.Lock()
		var have bool
		_, have = kit.data[account]
		kit.lock.Unlock()
		if !have {
			kit.awaitCache(callContext, account)
		}
	}
	kit.lock.Lock()
	var held waiting
	var isHeld bool
	held, isHeld = kit.pending[account]
	var read known
	var have bool
	read, have = kit.data[account]
	var self string = kit.self
	kit.lock.Unlock()
	var err error
	if admitted && isHeld {
		var keep func(context.Context) error = func(tryContext context.Context) error {
			return kit.bot.SendHiddenTrace(tryContext, account, dataTracePrefix+string(held.data))
		}
		if err = kit.untilDone(callContext, account, "keeping a person's data in their chat", keep); err != nil {
			return nil, err
		}
		kit.lock.Lock()
		delete(kit.pending, account)
		kit.data[account] = known{data: held.data}
		kit.lock.Unlock()
		return held.data, nil
	}
	if have {
		return read.data, nil
	}
	var data json.RawMessage
	var readTrace func(context.Context) error = func(tryContext context.Context) error {
		var readError error
		data, readError = dataBack(tryContext, kit.bot, account, self)
		return readError
	}
	if err = kit.untilDone(callContext, account, "reading a person's data", readTrace); err != nil {
		return nil, err
	}
	kit.lock.Lock()
	kit.data[account] = known{data: data}
	kit.lock.Unlock()
	return data, nil
}

// firstDataRead is how many of the bot's traces dataBack reads first.
const firstDataRead int = 64

// dataBack is the person's data as botkit's newest record of it in the
// bot's direct chat with them holds it: none when there is no record, or
// it holds none or what is not JSON. The bot's traces are read from the
// newest back (tracesBack), so the read costs as many traces as were
// written after the record: the notes kept since the person was let in.
func dataBack(callContext context.Context, bot botAccount, person string, self string) (json.RawMessage, error) {
	var isRecord func(historyMessage) bool = func(trace historyMessage) bool {
		return strings.HasPrefix(trace.Text, dataTracePrefix)
	}
	var hasRecord func([]historyMessage) bool = func(read []historyMessage) bool {
		return slices.ContainsFunc(read, isRecord)
	}
	var read []historyMessage
	var err error
	if read, err = tracesBack(callContext, bot, person, self, firstDataRead, hasRecord); err != nil {
		return nil, err
	}
	var index int
	for index = len(read) - 1; index >= 0; index-- {
		if !isRecord(read[index]) {
			continue
		}
		var held string = strings.TrimPrefix(read[index].Text, dataTracePrefix)
		if held == "" || !json.Valid([]byte(held)) {
			return nil, nil
		}
		return json.RawMessage(held), nil
	}
	return nil, nil
}

// untilDone runs try until it succeeds, after a growing wait each time it
// fails, each failure logged as what it was doing for account; callContext's
// error when it ends first.
func (kit *Kit) untilDone(callContext context.Context, account string, what string, try func(context.Context) error) error {
	var wait time.Duration = kit.retry
	for {
		var err error = try(callContext)
		if err == nil {
			return nil
		}
		if callContext.Err() != nil {
			return callContext.Err()
		}
		kit.log.Error(what+" failed; trying again", "account", account, "error", err.Error())
		var timer *time.Timer = time.NewTimer(wait)
		select {
		case <-callContext.Done():
			timer.Stop()
			return callContext.Err()
		case <-timer.C:
		}
		wait = min(wait*2, longestRetry)
	}
}

// forget drops everything botkit holds of the person: their session and
// its queue, their counts and their data; they are marked as being
// removed.
func (kit *Kit) forget(account string) {
	kit.sessions.Forget(account)
	kit.forgetLanes(account)
	kit.limits.Forget(account)
	kit.calls.forget(account)
	kit.lock.Lock()
	delete(kit.pending, account)
	delete(kit.data, account)
	delete(kit.told, account)
	kit.removing[account] = true
	kit.lock.Unlock()
}

// settle removes the person from the bot's contacts and allowlist, unless
// they were let in again meanwhile, then calls Handler.Removed; a failed
// step is tried again after a growing wait, until all is done (nil) or
// callContext ends (its error).
func (kit *Kit) settle(callContext context.Context, account string) error {
	var wait time.Duration = kit.retry
	var removed bool
	for {
		if kit.removeOnce(callContext, account, &removed) {
			return nil
		}
		var timer *time.Timer = time.NewTimer(wait)
		select {
		case <-callContext.Done():
			timer.Stop()
			return callContext.Err()
		case <-timer.C:
		}
		wait = min(wait*2, longestRetry)
	}
}

// removeOnce tries the removal once, the contact and allowlist entry
// first, then Handler.Removed; whether it is done. removed records that
// the first part is done, so a retry calls only Removed. A person let in
// again before that part is left as they are.
func (kit *Kit) removeOnce(callContext context.Context, account string, removed *bool) bool {
	var change *sync.Mutex = kit.change(account)
	change.Lock()
	kit.lock.Lock()
	var still bool = kit.removing[account]
	kit.lock.Unlock()
	if !*removed && !still {
		change.Unlock()
		kit.log.Info("a person let in again before their removal; left in", "account", account)
		return true
	}
	if !*removed {
		var err error
		if err = kit.bot.RemoveContact(callContext, account); err != nil {
			change.Unlock()
			kit.log.Error("removing a contact failed; trying again", "account", account, "error", err.Error())
			return false
		}
		if err = kit.bot.AllowlistRemove(callContext, account); err != nil {
			change.Unlock()
			kit.log.Error("taking a person off the allowlist failed; trying again", "account", account, "error", err.Error())
			return false
		}
		kit.lock.Lock()
		delete(kit.removing, account)
		kit.lock.Unlock()
		*removed = true
	}
	change.Unlock()
	var err error = kit.handler.Removed(callContext, account)
	if err != nil {
		kit.log.Error("the handler's Removed failed; calling it again", "account", account, "error", err.Error())
		return false
	}
	kit.log.Info("a person removed", "account", account)
	return true
}
