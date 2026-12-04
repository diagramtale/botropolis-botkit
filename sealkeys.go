// The gate's seal keys: the one botkit seals under, and the one it
// retired, still accepted for providerdata.Lifetime after a rotation
// (docs/botkit-design.md §Rotating the secrets).

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/providerdata"
)

// refusedSeal is how `gate check` names an answer whose challenge's seal
// does not hold under its key.
const refusedSeal string = "seal"

// sealingKey is one seal key's gate commands and sealer.
type sealingKey struct {
	key    string
	gate   gateCommands
	sealer providerdata.Sealer
}

// sealKeys are the gate's seal keys: every challenge and cache sealed
// under the current one; one sealed under the previous one still let
// through until the previous one's time is up.
type sealKeys struct {
	// gateFor starts the gate's commands for a seal key.
	gateFor func(key string) gateCommands
	// clock is the time now.
	clock func() time.Time

	lock     sync.Mutex
	current  sealingKey
	previous *sealingKey
	// previousUntil is when the previous key stops being accepted.
	previousUntil time.Time
}

// newSealKeys returns the keys for current, with previous, when not "",
// accepted for providerdata.Lifetime from now.
func newSealKeys(current string, previous string, gateFor func(key string) gateCommands) *sealKeys {
	var keys *sealKeys = &sealKeys{gateFor: gateFor, clock: time.Now}
	keys.current = keys.keyFor(current)
	if previous != "" {
		var retired sealingKey = keys.keyFor(previous)
		keys.previous = &retired
		keys.previousUntil = keys.clock().Add(providerdata.Lifetime)
	}
	return keys
}

// keyFor is key's gate commands and sealer.
func (keys *sealKeys) keyFor(key string) sealingKey {
	return sealingKey{key: key, gate: keys.gateFor(key), sealer: providerdata.NewSealer(key)}
}

// sameKey says whether two seal keys are the same, whatever the case of
// their hex digits.
func sameKey(one string, other string) bool {
	return strings.EqualFold(one, other)
}

// rotate makes key the current one, and the current one the previous one,
// accepted for providerdata.Lifetime from now; a previous key still
// accepted is dropped. The key must be 64 hex digits, not the current one.
func (keys *sealKeys) rotate(key string) error {
	if !sealKeyPattern.MatchString(key) {
		return errors.New("botkit: a seal key must be 64 hex digits")
	}
	var next sealingKey = keys.keyFor(key)
	keys.lock.Lock()
	if sameKey(key, keys.current.key) {
		keys.lock.Unlock()
		next.gate.Stop()
		return errors.New("botkit: the new seal key is the current one")
	}
	var dropped *sealingKey = keys.previous
	var retired sealingKey = keys.current
	keys.previous = &retired
	keys.previousUntil = keys.clock().Add(providerdata.Lifetime)
	keys.current = next
	keys.lock.Unlock()
	if dropped != nil {
		dropped.gate.Stop()
	}
	return nil
}

// accepted is the previous key while it is still accepted, else nil.
func (keys *sealKeys) accepted() *sealingKey {
	keys.lock.Lock()
	defer keys.lock.Unlock()
	if keys.previous == nil || !keys.clock().Before(keys.previousUntil) {
		return nil
	}
	var previous sealingKey = *keys.previous
	return &previous
}

// now is the current key.
func (keys *sealKeys) now() sealingKey {
	keys.lock.Lock()
	defer keys.lock.Unlock()
	return keys.current
}

// expire drops the previous key once its time is up, stopping its check.
func (keys *sealKeys) expire() {
	keys.lock.Lock()
	var dropped *sealingKey
	if keys.previous != nil && !keys.clock().Before(keys.previousUntil) {
		dropped = keys.previous
		keys.previous = nil
	}
	keys.lock.Unlock()
	if dropped != nil {
		dropped.gate.Stop()
	}
}

// stop stops every key's check.
func (keys *sealKeys) stop() {
	keys.lock.Lock()
	var stopping []gateCommands = []gateCommands{keys.current.gate}
	if keys.previous != nil {
		stopping = append(stopping, keys.previous.gate)
	}
	keys.lock.Unlock()
	var each gateCommands
	for _, each = range stopping {
		each.Stop()
	}
}

// Challenge is a challenge sealed under the current key (gate.Challenger).
func (keys *sealKeys) Challenge(callContext context.Context, account string, pages string) (json.RawMessage, error) {
	return keys.now().gate.Challenge(callContext, account, pages)
}

// Check checks answer under the current key, and, refused for its seal,
// under the previous key while it is accepted (gate.Checker). A challenge
// opens under one key only, so each key's check, keeping the challenges
// it has let through, still lets each through once. A key's check
// stopped meanwhile, by a rotation or the previous key's time running
// out, is never started again: under the key current now, the answer is
// checked again; under the previous one, it is refused for its seal.
func (keys *sealKeys) Check(callContext context.Context, answer []byte) (botropolis.GateChecked, error) {
	var checked botropolis.GateChecked
	var err error
	checked, err = keys.now().gate.Check(callContext, answer)
	if errors.Is(err, botropolis.ErrCheckStopped) {
		checked, err = keys.now().gate.Check(callContext, answer)
	}
	if err != nil || checked.Passed || checked.Refused != refusedSeal {
		return checked, err
	}
	var previous *sealingKey = keys.accepted()
	if previous == nil {
		return checked, nil
	}
	var underPrevious botropolis.GateChecked
	if underPrevious, err = previous.gate.Check(callContext, answer); errors.Is(err, botropolis.ErrCheckStopped) {
		return checked, nil
	}
	return underPrevious, err
}

// Seal seals data for account under the current key.
func (keys *sealKeys) Seal(account string, data json.RawMessage) (json.RawMessage, error) {
	var current sealingKey = keys.now()
	return current.sealer.Seal(account, data)
}

// Open opens account's cache under the current key, and, refused, under
// the previous key while it is accepted.
func (keys *sealKeys) Open(account string, trace string) (json.RawMessage, error) {
	var current sealingKey = keys.now()
	var data json.RawMessage
	var err error
	if data, err = current.sealer.Open(account, trace); err == nil {
		return data, nil
	}
	var previous *sealingKey = keys.accepted()
	if previous == nil {
		return nil, err
	}
	return previous.sealer.Open(account, trace)
}
