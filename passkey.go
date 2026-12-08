// A pass signed by the provider's key (docs/botkit-design.md §A pass
// signed by the provider's key; freechat docs/instant-contacts-design.md
// §4): the bot's acceptance of the person made ahead, and the provider's
// Ed25519 signature over the passing account, the bots, the acceptance's
// nonce and the pass's day, as freechat's gate_pass::sign makes it.

package botkit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/gate"
)

// passContext is what freechat signs a pass under, before a zero byte.
const passContext string = "freechat gate pass v1"

// passSeconds is how long a pass's signature and its acceptance hold: a
// day, the most freechat takes.
const passSeconds int = 24 * 60 * 60

// passKeyOf is the Config's pass key, nil for none, or why it is refused.
func passKeyOf(config Config) (ed25519.PrivateKey, error) {
	if config.PassKey == "" && config.PassKeyIdentifier == "" {
		return nil, nil
	}
	if config.PassKey == "" || config.PassKeyIdentifier == "" {
		return nil, errors.New("botkit: Config.PassKey and Config.PassKeyIdentifier go together")
	}
	var seed []byte
	var err error
	if seed, err = base64.StdEncoding.DecodeString(config.PassKey); err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("botkit: Config.PassKey must be a 32-byte seed in base64")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// signPass adds the bot's acceptance of the account and the provider's
// signature to the pass; an acceptance that cannot be made is logged, and
// the pass left unsigned, which the person's app asks them about first.
func (kit *Kit) signPass(callContext context.Context, account string, pass *gate.Pass) {
	var acceptance json.RawMessage
	var err error
	if acceptance, err = kit.bot.Preaccept(callContext, account, passSeconds); err != nil {
		kit.log.Warn("the pass goes unsigned: its acceptance was not made", "account", account, "error", err.Error())
		return
	}
	var made struct {
		Nonce string `json:"nonce"`
	}
	if err = json.Unmarshal(acceptance, &made); err != nil || made.Nonce == "" {
		kit.log.Warn("the pass goes unsigned: its acceptance names no nonce", "account", account)
		return
	}
	var issuedAt int64 = time.Now().Unix()
	pass.Acceptance = acceptance
	pass.Signed = signedPass(kit.passKey, kit.config.PassKeyIdentifier, account, pass.Contacts, made.Nonce, issuedAt, issuedAt+int64(passSeconds))
}

// signedPass is the pass's signature by the key: Ed25519 over passContext,
// a zero byte, and the canonical JSON of what it binds.
func signedPass(key ed25519.PrivateKey, keyIdentifier string, account string, contacts []string, nonce string, issuedAt int64, expiresAt int64) *gate.Signed {
	var message []byte = append([]byte(passContext+"\x00"), passMessage(account, contacts, nonce, issuedAt, expiresAt)...)
	return &gate.Signed{KeyIdentifier: keyIdentifier, IssuedAt: issuedAt, ExpiresAt: expiresAt, Signature: hex.EncodeToString(ed25519.Sign(key, message))}
}

// passMessage is freechat's canonical JSON of the pass's signed fields:
// keys sorted, no spaces, strings written as serde_json writes them.
func passMessage(account string, contacts []string, nonce string, issuedAt int64, expiresAt int64) []byte {
	var written bytes.Buffer
	written.WriteString(`{"acceptance_nonce":`)
	written.Write(jsonString(nonce))
	written.WriteString(`,"contacts":[`)
	var index int
	var contact string
	for index, contact = range contacts {
		if index > 0 {
			written.WriteByte(',')
		}
		written.Write(jsonString(contact))
	}
	written.WriteString(`],"expires_at":`)
	written.WriteString(strconv.FormatInt(expiresAt, 10))
	written.WriteString(`,"issued_at":`)
	written.WriteString(strconv.FormatInt(issuedAt, 10))
	written.WriteString(`,"passed_account":`)
	written.Write(jsonString(account))
	written.WriteByte('}')
	return written.Bytes()
}

// jsonString is the text as a JSON string with no HTML escaping, as
// serde_json writes it.
func jsonString(text string) []byte {
	var written bytes.Buffer
	var encoder *json.Encoder = json.NewEncoder(&written)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(text)
	return bytes.TrimSuffix(written.Bytes(), []byte("\n"))
}
