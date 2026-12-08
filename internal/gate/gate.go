// The gate's two HTTPS requests (freechat docs/human-gate-design.md §The
// provider's service): a sealed challenge, naming the provider's pages
// when it has them, and each answer checked, judged and let in.

// Package gate serves botkit's gating (docs/botkit-design.md §1, Gating):
// POST /challenge takes {"account"} and answers a sealed challenge,
// naming the provider's pages when it has them; POST /answer takes the
// answer as the app sends it, has `gate check` check it (the account's
// signature, the proof of work, App Attest, single use, expiry), and only
// then asks the provider's Validator to judge what the pages gathered, as
// the check gave it back, signed by the account; an answer without it, or
// with anything but a JSON object, which `gate check` passes, is refused
// before the Validator is asked or a place taken under the hour's cap.
// Both valid: the person is let in, answering {"passed": true, "bot",
// "contacts", "bundle": null}, and with the provider's key "acceptance"
// and "signed". Either not: {"passed": false}, its reason
// never said, which sends the app back to the pages with a fresh
// challenge. Status 429 is the limits'; 503, the provider's Validator or
// the admission failing. Nothing about the person is logged but their
// account ID and the outcome.
package gate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/limits"
)

// largestChallengeRequest and largestAnswer are the most of a request's
// body read: an account ID's object, and an answer as the app sends it.
const (
	largestChallengeRequest int64 = 4 * 1024
	largestAnswer           int64 = 64 * 1024
)

// AnswerWait bounds the whole of an answer, from its check waiting its
// turn to the person let in: past it, what is still running is stopped
// and the answer is an error, within the 30 seconds a CDN waits.
const AnswerWait time.Duration = 25 * time.Second

// refused is the answer to a refused check or judgement.
var refused json.RawMessage = json.RawMessage(`{"passed":false}`)

// accountPattern is an account ID: 40 lower-case hex digits.
var accountPattern *regexp.Regexp = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Challenger makes sealed challenges (botropolis.GateCommandLine).
type Challenger interface {
	Challenge(callContext context.Context, account string, pages string) (json.RawMessage, error)
}

// Checker checks answers (botropolis.GateCommandLine).
type Checker interface {
	Check(callContext context.Context, answer []byte) (botropolis.GateChecked, error)
}

// Validator is the provider's judgement of what its pages gathered: let
// in or not, and the data to keep beside the person.
type Validator func(callContext context.Context, account string, gathered json.RawMessage) (bool, json.RawMessage, error)

// Pass is what passing gives the person, as the app reads it: the bot it
// shows, the accounts it adds, no bundle, and the bot provider data cache
// the app keeps and hands back to the bot once it has added it, if any.
type Pass struct {
	Bot          string          `json:"bot"`
	Contacts     []string        `json:"contacts,omitempty"`
	Bundle       json.RawMessage `json:"bundle"`
	ProviderData json.RawMessage `json:"provider_data,omitempty"`
	// Acceptance is the bot's acceptance of the person, made ahead, and
	// Signed the provider's signature over the pass, when it has a key
	// (docs/botkit-design.md §A pass signed by the provider's key).
	Acceptance json.RawMessage `json:"acceptance,omitempty"`
	Signed     *Signed         `json:"signed,omitempty"`
}

// Signed is a pass's signature, as freechat's gate_pass::PassSigned reads
// it: the key's ID, when it was signed and stops holding, in seconds since
// 1970, and the Ed25519 signature in hex.
type Signed struct {
	KeyIdentifier string `json:"key_id"`
	IssuedAt      int64  `json:"issued_at"`
	ExpiresAt     int64  `json:"expires_at"`
	Signature     string `json:"signature"`
}

// ErrNotReady is an admission before the bot's account is known.
var ErrNotReady error = errors.New("gate: the bot is not running yet")

// Admitter lets a person who passed in, with the data the Validator gave.
type Admitter func(callContext context.Context, account string, data json.RawMessage) (Pass, error)

// Limits are the gate's caps (limits.Limits).
type Limits interface {
	MayChallenge(account string) bool
	TakePass() (limits.Place, bool)
	GiveBackPass(place limits.Place)
}

// Gate serves the two requests.
type Gate struct {
	Challenger Challenger
	Checker    Checker
	// LandingPage is the provider's landing page's URL; "" for none, when no
	// Validator is asked.
	LandingPage string
	Validate    Validator
	Admitter    Admitter
	Limits      Limits
	Log         *slog.Logger
}

// Handler serves POST /challenge and POST /answer.
func (gate Gate) Handler() http.Handler {
	var routes *http.ServeMux = http.NewServeMux()
	routes.HandleFunc("POST /challenge", gate.challenge)
	routes.HandleFunc("POST /answer", gate.answer)
	return routes
}

// challenge answers {"account"} with a sealed challenge.
func (gate Gate) challenge(writer http.ResponseWriter, request *http.Request) {
	var asked struct {
		Account string `json:"account"`
	}
	var err error = json.NewDecoder(io.LimitReader(request.Body, largestChallengeRequest)).Decode(&asked)
	if err != nil || !accountPattern.MatchString(asked.Account) {
		http.Error(writer, "give {\"account\"}, an account ID", http.StatusBadRequest)
		return
	}
	if !gate.Limits.MayChallenge(asked.Account) {
		http.Error(writer, "too many at once", http.StatusTooManyRequests)
		return
	}
	var challenge json.RawMessage
	if challenge, err = gate.Challenger.Challenge(request.Context(), asked.Account, gate.LandingPage); err != nil {
		gate.Log.Error("a challenge failed", "account", asked.Account, "error", err.Error())
		http.Error(writer, "no challenge now", http.StatusInternalServerError)
		return
	}
	writeJSON(writer, challenge)
}

// answer checks an answer, takes a place within the hourly cap, has the
// provider judge it, and lets its person in, all within AnswerWait; the
// place is given back when no one is let in.
func (gate Gate) answer(writer http.ResponseWriter, request *http.Request) {
	var bounded context.Context
	var cancel context.CancelFunc
	bounded, cancel = context.WithTimeout(request.Context(), AnswerWait)
	defer cancel()
	var body []byte
	var err error
	if body, err = io.ReadAll(io.LimitReader(request.Body, largestAnswer+1)); err != nil || int64(len(body)) > largestAnswer || len(body) == 0 {
		writeJSON(writer, refused)
		return
	}
	var checked botropolis.GateChecked
	if checked, err = gate.Checker.Check(bounded, body); err != nil {
		gate.Log.Error("a check failed", "error", err.Error())
		http.Error(writer, "no check now", http.StatusInternalServerError)
		return
	}
	if !checked.Passed || !accountPattern.MatchString(checked.Account) {
		gate.Log.Info("an answer refused", "check", checked.Refused)
		writeJSON(writer, refused)
		return
	}
	// `gate check` passes an answer to a challenge naming pages without
	// what they gathered as a JSON object: never what the app sends, so
	// refused here, before a place is taken.
	if gate.LandingPage != "" && !isObject(checked.Gathered) {
		gate.Log.Info("an answer without what the pages gathered refused", "account", checked.Account)
		writeJSON(writer, refused)
		return
	}
	var place limits.Place
	var room bool
	if place, room = gate.Limits.TakePass(); !room {
		http.Error(writer, "too many at once", http.StatusTooManyRequests)
		return
	}
	var data json.RawMessage
	if gate.LandingPage != "" {
		var let bool
		if let, data, err = gate.Validate(bounded, checked.Account, checked.Gathered); err != nil {
			gate.Limits.GiveBackPass(place)
			gate.Log.Error("the provider's validation failed", "account", checked.Account, "error", err.Error())
			http.Error(writer, "the provider could not judge the answer", http.StatusServiceUnavailable)
			return
		}
		if !let {
			gate.Limits.GiveBackPass(place)
			gate.Log.Info("the provider did not let a person in", "account", checked.Account)
			writeJSON(writer, refused)
			return
		}
	}
	var pass Pass
	if pass, err = gate.Admitter(bounded, checked.Account, data); err != nil {
		gate.Limits.GiveBackPass(place)
		gate.Log.Error("letting a person in failed", "account", checked.Account, "error", err.Error())
		http.Error(writer, "not let in now", http.StatusServiceUnavailable)
		return
	}
	gate.Log.Info("a person passed", "account", checked.Account)
	var said []byte
	if said, err = json.Marshal(struct {
		Passed bool `json:"passed"`
		Pass
	}{Passed: true, Pass: pass}); err != nil {
		http.Error(writer, "not let in now", http.StatusInternalServerError)
		return
	}
	writeJSON(writer, said)
}

// isObject says whether raw is a JSON object.
func isObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

// writeJSON writes body as JSON, status 200.
func writeJSON(writer http.ResponseWriter, body []byte) {
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write(body)
}
