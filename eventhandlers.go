// Event handlers by type: what a provider registers with Config.Events
// and Kit.Handle, and how botkit runs them beside Messages
// (docs/botkit-design.md §Event handlers by type).

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/session"
)

// Event is one inbox event of a type a provider registered a handler
// for, from the person whose Session the handler is given.
type Event struct {
	// Type is the event's type, as registered, such as
	// MessageCapabilityResult.
	Type string
	// From is the person's account ID.
	From string
	// Hash names a message, when the event is one.
	Hash string
	// Text is a message's text, when the event is one.
	Text string
	// Request is the call a capability's result or progress belongs to.
	Request string
	// Output is a capability's result.
	Output json.RawMessage
	// Failure is a capability's error, as Botropolis wrote it.
	Failure json.RawMessage
	// Progress is a capability's progress update.
	Progress json.RawMessage
}

// EventHandler handles one event of the type it is registered for, in the
// person's Session. An error is logged and told to the person, as
// Messages's is.
type EventHandler func(callContext context.Context, session *Session, event Event) error

// errOwnedType is a handler registered for a type botkit handles itself.
var errOwnedType error = errors.New("botkit: botkit handles this event type itself")

// ownedTypes are the event types botkit handles itself: no handler may be
// registered for them, so its gate and sessions are never passed by.
var ownedTypes map[string]bool = map[string]bool{
	"":                              true,
	botropolis.EventMessage:         true,
	botropolis.EventContactAccepted: true,
	botropolis.EventContactRemoved:  true,
	botropolis.EventOversized:       true,
}

// laneSeparator joins an account and an event type into a lane's key; no
// account ID nor event type holds it.
const laneSeparator string = "\x00"

// queuedEvent is one event queued on a person's lane for one type, with
// the handler the map held as it arrived.
type queuedEvent struct {
	handler EventHandler
	event   Event
}

// Handle registers handler for eventType into the map Config.Events
// filled, at any time, before or during Run, from any goroutine, a
// handler among them: replacing the one registered, or, with nil,
// removing it, the type's events going to Messages again. A type botkit
// handles itself is refused.
func (kit *Kit) Handle(eventType string, handler EventHandler) error {
	if ownedTypes[eventType] {
		return fmt.Errorf("%w: %q", errOwnedType, eventType)
	}
	kit.lock.Lock()
	defer kit.lock.Unlock()
	if handler == nil {
		delete(kit.handlers, eventType)
		return nil
	}
	kit.handlers[eventType] = handler
	return nil
}

// checkEvents refuses a type botkit handles itself among events.
func checkEvents(events map[string]EventHandler) error {
	var eventType string
	for eventType = range events {
		if ownedTypes[eventType] {
			return fmt.Errorf("%w: Config.Events[%q]", errOwnedType, eventType)
		}
	}
	return nil
}

// registered is the handler the map holds for eventType, nil for none.
func (kit *Kit) registered(eventType string) EventHandler {
	kit.lock.Lock()
	defer kit.lock.Unlock()
	return kit.handlers[eventType]
}

// toHandler queues each, an event of a registered type from the person
// in their direct chat, on their lane for its type, beside their
// Messages; not counted among their messages a minute.
func (kit *Kit) toHandler(handler EventHandler, each botropolis.InboxEvent, handled func()) {
	var key string = each.From + laneSeparator + each.Type
	kit.lock.Lock()
	if kit.lanesOf[each.From] == nil {
		kit.lanesOf[each.From] = map[string]bool{}
	}
	kit.lanesOf[each.From][key] = true
	kit.lock.Unlock()
	var queued queuedEvent = queuedEvent{handler: handler, event: Event{Type: each.Type, From: each.From, Hash: each.Hash, Text: each.Text, Request: each.Request, Output: each.Output, Failure: each.Failure, Progress: each.Progress}}
	if kit.lanes.Enqueue(key, session.Item[queuedEvent]{Event: queued, Handled: handled}) {
		return
	}
	kit.log.Info("no room for a person's events", "account", each.From, "type", each.Type)
	handled()
}

// runLane runs one batch of a person's events of one type, each on the
// handler it was queued with, in order, in their Session. Their data is
// read, or kept, first, as runBatch reads it.
func (kit *Kit) runLane(callContext context.Context, key string, queued []queuedEvent) {
	var account string
	account, _, _ = strings.Cut(key, laneSeparator)
	var data json.RawMessage
	var err error
	if data, err = kit.dataOf(callContext, account, false); err != nil {
		return
	}
	kit.lock.Lock()
	var self string = kit.self
	kit.lock.Unlock()
	var personal *Session = &Session{account: account, data: data, bot: kit.bot, self: self}
	var each queuedEvent
	for _, each = range queued {
		if callContext.Err() != nil {
			return
		}
		if err = each.handler(callContext, personal, each.event); err != nil {
			kit.failed(callContext, account, "the "+each.event.Type+" handler", err)
		}
	}
}

// forgetLanes stops each of the person's lanes, their queued events
// dropped, as they went.
func (kit *Kit) forgetLanes(account string) {
	kit.lock.Lock()
	var keys map[string]bool = kit.lanesOf[account]
	delete(kit.lanesOf, account)
	kit.lock.Unlock()
	var key string
	for key = range keys {
		kit.lanes.Forget(key)
	}
}

// unloadQuietLanes unloads the lanes quiet for the quiet period.
func (kit *Kit) unloadQuietLanes() {
	var unloaded []string = kit.lanes.UnloadQuiet()
	kit.lock.Lock()
	defer kit.lock.Unlock()
	var key string
	for _, key = range unloaded {
		var account string
		account, _, _ = strings.Cut(key, laneSeparator)
		delete(kit.lanesOf[account], key)
		if len(kit.lanesOf[account]) == 0 {
			delete(kit.lanesOf, account)
		}
	}
}
