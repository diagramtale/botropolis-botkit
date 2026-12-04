// Tests of the cache's seal: opened only by its own account, unchanged,
// unexpired, under the same seal key, and never past its cap.

package providerdata

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"strings"
	"testing"
	"time"
)

// sealKey is a seal key for the tests, no secret.
const sealKey string = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestACacheOpensOnlyWhenItsSealAccountAndExpiryHold seals a cache, then
// opens it as given, for another account, changed, under another key,
// and an hour and a second later.
func TestACacheOpensOnlyWhenItsSealAccountAndExpiryHold(test *testing.T) {
	var now time.Time = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	var sealer Sealer = NewSealer(sealKey)
	sealer.clock = func() time.Time { return now }
	var cache json.RawMessage
	var err error
	if cache, err = sealer.Seal("alice", json.RawMessage(`{"user":42}`)); err != nil {
		test.Fatal(err)
	}
	var trace string = TracePrefix + string(cache)
	var data json.RawMessage
	if data, err = sealer.Open("alice", trace); err != nil || string(data) != `{"user":42}` {
		test.Fatalf("opened: %s %v", data, err)
	}
	if _, err = sealer.Open("bob", trace); err != ErrRefused {
		test.Error("another account's cache opened")
	}
	var changed string = strings.Replace(trace, "42", "43", 1)
	if _, err = sealer.Open("alice", changed); err != ErrRefused {
		test.Error("a changed cache opened")
	}
	var other Sealer = NewSealer(strings.Repeat("f", 64))
	other.clock = func() time.Time { return now }
	if _, err = other.Open("alice", trace); err != ErrRefused {
		test.Error("a cache opened under another seal key")
	}
	if _, err = sealer.Open("alice", "not a cache"); err != ErrRefused {
		test.Error("a trace with no cache opened")
	}
	now = now.Add(Lifetime + time.Second)
	if _, err = sealer.Open("alice", trace); err != ErrRefused {
		test.Error("an expired cache opened")
	}
}

// TestACacheIsNeverPastItsCap seals data too large for the cap.
func TestACacheIsNeverPastItsCap(test *testing.T) {
	var sealer Sealer = NewSealer(sealKey)
	var large json.RawMessage = json.RawMessage(`"` + strings.Repeat("x", LargestCache) + `"`)
	var err error
	if _, err = sealer.Seal("alice", large); err == nil {
		test.Error("a cache past its cap sealed")
	}
}

// TestTheSealIsUnderAKeyOfItsOwn checks the seal against one computed
// here: the HMAC-SHA-256 of the payload under the HMAC-SHA-256 of "botkit
// provider data v1" under the seal key, never under the seal key itself,
// which the gate's challenges are sealed with; a cache sealed so is
// refused.
func TestTheSealIsUnderAKeyOfItsOwn(test *testing.T) {
	var sealer Sealer = NewSealer(sealKey)
	var sealed json.RawMessage
	var err error
	if sealed, err = sealer.Seal("alice", json.RawMessage(`{"user":42}`)); err != nil {
		test.Fatal(err)
	}
	var cache Cache
	if err = json.Unmarshal(sealed, &cache); err != nil {
		test.Fatal(err)
	}
	var mac func(key []byte, message []byte) []byte = func(key []byte, message []byte) []byte {
		var signer hash.Hash = hmac.New(sha256.New, key)
		signer.Write(message)
		return signer.Sum(nil)
	}
	var derived []byte = mac([]byte(sealKey), []byte("botkit provider data v1"))
	if cache.Seal != hex.EncodeToString(mac(derived, []byte(cache.Payload))) {
		test.Errorf("the seal is not under the derived key: %s", cache.Seal)
	}
	var underTheSealKey []byte
	if underTheSealKey, err = json.Marshal(Cache{Payload: cache.Payload, Seal: hex.EncodeToString(mac([]byte(sealKey), []byte(cache.Payload)))}); err != nil {
		test.Fatal(err)
	}
	if _, err = sealer.Open("alice", TracePrefix+string(underTheSealKey)); err == nil {
		test.Error("a cache sealed under the seal key itself was opened")
	}
}
