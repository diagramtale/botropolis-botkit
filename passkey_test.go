// A pass signed by the provider's key (docs/botkit-design.md §A pass
// signed by the provider's key, criterion 17).

package botkit

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/gate"
)

// passKey is a test pass key, the seed of 32 sevens, and passPublic its
// public half, as freechat's gate_pass_tests.rs pins them.
const (
	passKey    string = "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="
	passPublic string = "6kpsY+KcUgq+9VB7Ey7F+ZVHdq6+vnuSQh7qaRRG0iw="
)

// The signature freechat's gate_pass::sign makes of the same pass with the
// same seed (freechat crates/core/src/gate_pass_tests.rs,
// botkits_signature_of_a_pass_is_freechats): Ed25519 is deterministic.
func TestAPassSignatureIsFreechats(test *testing.T) {
	var key ed25519.PrivateKey
	var err error
	if key, err = passKeyOf(Config{PassKey: passKey, PassKeyIdentifier: "2026-12"}); err != nil {
		test.Fatal(err)
	}
	var public string = base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	if public != passPublic {
		test.Errorf("the public key: %s", public)
	}
	var signed *gate.Signed = signedPass(key, "2026-12", strings.Repeat("01", 20), []string{strings.Repeat("02", 20)}, "00112233445566778899aabbccddeeff", 1795780000, 1795780000+86400)
	var want string = "d24bf0f2dfcf256f733fbe13855691dacce72161847ca2d35c139c5f82a0639bcb398aaeefc11c3dec6f88c7bf8d48559668500d463b2d6ac4c1ce5ec8f5910f"
	if signed.Signature != want || signed.KeyIdentifier != "2026-12" || signed.IssuedAt != 1795780000 || signed.ExpiresAt != 1795866400 {
		test.Errorf("the signature: %+v", signed)
	}
}

// passOf is the pass the gate answered.
type passOf struct {
	Bot        string          `json:"bot"`
	Contacts   []string        `json:"contacts"`
	Acceptance json.RawMessage `json:"acceptance"`
	Signed     *struct {
		KeyIdentifier string `json:"key_id"`
		IssuedAt      int64  `json:"issued_at"`
		ExpiresAt     int64  `json:"expires_at"`
		Signature     string `json:"signature"`
	} `json:"signed"`
}

// readPass reads the gate's answer.
func readPass(test *testing.T, said string) passOf {
	test.Helper()
	var pass passOf
	var err error
	if err = json.Unmarshal([]byte(said), &pass); err != nil {
		test.Fatalf("the pass: %v: %s", err, said)
	}
	return pass
}

// With a key, the pass carries the bot's acceptance of the person, made for
// a day, and a signature of it that the key's public half verifies.
func TestWithAKeyThePassCarriesTheAcceptanceAndASignature(test *testing.T) {
	var bot *account = newAccount()
	var run running = start(test, bot, newProvider(), passing(alice), Config{PassKey: passKey, PassKeyIdentifier: "2026-12"})
	defer run.end()
	var before int64 = time.Now().Unix()
	var pass passOf = readPass(test, answer(test, run.kit))
	if string(pass.Acceptance) != `{"v":1,"for":"`+alice+`","nonce":"00112233445566778899aabbccddeeff"}` {
		test.Errorf("the acceptance: %s", pass.Acceptance)
	}
	bot.lock.Lock()
	var preaccepted []string = append([]string(nil), bot.preaccepted...)
	bot.lock.Unlock()
	if len(preaccepted) != 1 || preaccepted[0] != alice+" for 86400" {
		test.Errorf("preaccepted: %v", preaccepted)
	}
	if pass.Signed == nil || pass.Signed.KeyIdentifier != "2026-12" || pass.Signed.IssuedAt < before || pass.Signed.ExpiresAt != pass.Signed.IssuedAt+86400 {
		test.Fatalf("signed: %+v", pass.Signed)
	}
	var public []byte
	public, _ = base64.StdEncoding.DecodeString(passPublic)
	var message []byte = append([]byte("freechat gate pass v1\x00"), passMessage(alice, pass.Contacts, "00112233445566778899aabbccddeeff", pass.Signed.IssuedAt, pass.Signed.ExpiresAt)...)
	var signature []byte = mustHex(test, pass.Signed.Signature)
	if !ed25519.Verify(ed25519.PublicKey(public), message, signature) {
		test.Error("the signature does not verify")
	}
	if !bot.allowed(alice) {
		test.Error("the person is not on the allowlist")
	}
}

// An acceptance that cannot be made leaves the pass unsigned, as with no
// key, and the person is still let in.
func TestAFailedAcceptanceLeavesThePassUnsigned(test *testing.T) {
	var bot *account = newAccount()
	bot.fail("preaccept", 1)
	var run running = start(test, bot, newProvider(), passing(alice), Config{PassKey: passKey, PassKeyIdentifier: "2026-12"})
	defer run.end()
	var said string = answer(test, run.kit)
	var pass passOf = readPass(test, said)
	if pass.Acceptance != nil || pass.Signed != nil || pass.Bot != botAccountIdentifier {
		test.Errorf("the pass: %s", said)
	}
	if !bot.allowed(alice) {
		test.Error("the person is not on the allowlist")
	}
}

// With no key, the pass is as before: no acceptance asked for, none
// carried, no signature.
func TestWithNoKeyThePassIsAsBefore(test *testing.T) {
	var bot *account = newAccount()
	var run running = start(test, bot, newProvider(), passing(alice), Config{})
	defer run.end()
	var said string = answer(test, run.kit)
	if strings.Contains(said, `"acceptance"`) || strings.Contains(said, `"signed"`) {
		test.Errorf("the pass: %s", said)
	}
	bot.lock.Lock()
	defer bot.lock.Unlock()
	if len(bot.preaccepted) != 0 {
		test.Errorf("preaccepted: %v", bot.preaccepted)
	}
}

// New refuses a key alone, an ID alone, or a key that is not a 32-byte
// seed in base64.
func TestNewRefusesAPassKeyMisgiven(test *testing.T) {
	var cases map[string]Config = map[string]Config{
		"a key alone": {PassKey: passKey},
		"an ID alone": {PassKeyIdentifier: "2026-12"},
		"a short key": {PassKey: base64.StdEncoding.EncodeToString(make([]byte, 31)), PassKeyIdentifier: "2026-12"},
		"not base64":  {PassKey: "not base64!", PassKeyIdentifier: "2026-12"},
	}
	var name string
	var config Config
	for name, config = range cases {
		config.Profile, config.CLI, config.Password = "guide", "botropolis", "secret"
		config.Gate, config.SealKey = "https://provider.test/gate", sealKey
		var err error
		if _, err = New(config, newProvider()); err == nil || !strings.Contains(err.Error(), "PassKey") {
			test.Errorf("%s: %v", name, err)
		}
	}
	var good Config = Config{Profile: "guide", CLI: "botropolis", Password: "secret", Gate: "https://provider.test/gate", SealKey: sealKey, PassKey: passKey, PassKeyIdentifier: "2026-12"}
	var err error
	if _, err = New(good, newProvider()); err != nil {
		test.Errorf("a good key: %v", err)
	}
}

// mustHex is the hex's bytes.
func mustHex(test *testing.T, text string) []byte {
	test.Helper()
	var decoded []byte
	var err error
	if decoded, err = hex.DecodeString(text); err != nil {
		test.Fatalf("hex: %v", err)
	}
	return decoded
}
