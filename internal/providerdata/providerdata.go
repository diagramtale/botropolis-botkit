// The bot provider data cache's seal: a person's Data sealed into the
// pass, for the app to keep and hand back to the bot.

// Package providerdata seals and opens the bot provider data cache
// (docs/design.md §Decided, *The bot provider data cache*). botkit seals a
// person's Data, bound to their account and an expiry, with an HMAC-SHA-256
// under a key derived from the gate's seal key; the pass carries it as
// `provider_data`; the app keeps it, opaque, and right after adding the
// bot sends it back as a hidden trace, its text TracePrefix and the
// cache's JSON. Open refuses a cache whose seal, account or expiry does
// not hold.
package providerdata

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"strings"
	"time"
)

// TracePrefix starts the hidden trace in which the app hands a cache back.
const TracePrefix string = "botropolis-provider-data "

// Lifetime is how long a cache may be handed back after it was sealed.
const Lifetime time.Duration = time.Hour

// LargestCache is the most a sealed cache holds, in bytes, as the app
// keeps it.
const LargestCache int = 8 * 1024

// keyContext is mixed into the seal key, so a cache's seal is never one
// of the gate's.
const keyContext string = "botkit provider data v1"

// Cache is a sealed cache: its payload's JSON, as sealed, and the seal.
type Cache struct {
	Payload string `json:"payload"`
	Seal    string `json:"seal"`
}

// payload is what a cache's payload says.
type payload struct {
	Account   string          `json:"account"`
	ExpiresAt int64           `json:"expires_at"`
	Data      json.RawMessage `json:"data"`
}

// ErrRefused is a cache whose seal, account or expiry does not hold.
var ErrRefused error = errors.New("providerdata: a cache refused")

// Sealer seals and opens caches under one seal key.
type Sealer struct {
	key   []byte
	clock func() time.Time
}

// NewSealer returns the sealer for the gate's seal key.
func NewSealer(sealKey string) Sealer {
	var derived []byte = sign([]byte(sealKey), []byte(keyContext))
	return Sealer{key: derived, clock: time.Now}
}

// WithClock is the sealer read against clock, for a test.
func (sealer Sealer) WithClock(clock func() time.Time) Sealer {
	sealer.clock = clock
	return sealer
}

// sign is the HMAC-SHA-256 of message under key.
func sign(key []byte, message []byte) []byte {
	var mac hash.Hash = hmac.New(sha256.New, key)
	_, _ = mac.Write(message)
	return mac.Sum(nil)
}

// Seal seals data for account, expiring after Lifetime: the cache's JSON,
// or an error when it would be larger than LargestCache.
func (sealer Sealer) Seal(account string, data json.RawMessage) (json.RawMessage, error) {
	var written []byte
	var err error
	if written, err = json.Marshal(payload{Account: account, ExpiresAt: sealer.clock().Add(Lifetime).Unix(), Data: data}); err != nil {
		return nil, err
	}
	var sealed []byte
	if sealed, err = json.Marshal(Cache{Payload: string(written), Seal: hex.EncodeToString(sign(sealer.key, written))}); err != nil {
		return nil, err
	}
	if len(sealed) > LargestCache {
		return nil, errors.New("providerdata: the cache would be larger than its cap")
	}
	return sealed, nil
}

// Open reads the cache a trace from account carries: its data, once its
// seal, its account and its expiry hold; ErrRefused otherwise.
func (sealer Sealer) Open(account string, trace string) (json.RawMessage, error) {
	if !strings.HasPrefix(trace, TracePrefix) || len(trace) > len(TracePrefix)+LargestCache {
		return nil, ErrRefused
	}
	var cache Cache
	if json.Unmarshal([]byte(strings.TrimPrefix(trace, TracePrefix)), &cache) != nil {
		return nil, ErrRefused
	}
	var given []byte
	var err error
	if given, err = hex.DecodeString(cache.Seal); err != nil || !hmac.Equal(given, sign(sealer.key, []byte(cache.Payload))) {
		return nil, ErrRefused
	}
	var read payload
	if json.Unmarshal([]byte(cache.Payload), &read) != nil || read.Account != account || sealer.clock().Unix() > read.ExpiresAt {
		return nil, ErrRefused
	}
	return read.Data, nil
}
