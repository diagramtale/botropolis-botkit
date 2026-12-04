// The gate's two HTTPS requests (freechat docs/human-gate-design.md §The
// provider's service): a sealed challenge, naming the provider's pages
// when it has them, and each answer checked, judged and let in.

// Package gate serves botkit's gating (docs/design.md §1, Gating): POST
// /challenge takes {"account"} and answers a sealed challenge, naming the
// provider's pages when it has them; POST /answer takes the answer as the
// app sends it, has `gate check` check it (the account's signature, the
// proof of work, App Attest, single use, expiry), and only then asks the
// provider's Validator to judge what the pages gathered, as the check
// gave it back, signed by the account. Both valid: the person is let in,
// answering {"passed": true, "bot", "contacts", "bundle": null}. Either
// not: {"passed": false}, its reason never said, which sends the app back
// to the pages with a fresh challenge. Status 429 is the limits'. Nothing
// about the person is logged but their account ID and the outcome.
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
}

// ErrNotReady is an admission before the bot's account is known.
var ErrNotReady error = errors.New("gate: the bot is not running yet")

// Admitter lets a person who passed in, with the data the Validator gave.
type Admitter interface {
	Admit(callContext context.Context, account string, data json.RawMessage) (Pass, error)
}

// Limits are the gate's caps (limits.Limits).
type Limits interface {
	MayChallenge(account string) bool
	RoomToPass() bool
	Passed()
}

// Gate serves the two requests.
type Gate struct {
	Challenger Challenger
	Checker    Checker
	// Pages is the provider's first page's URL; "" for none, when no
	// Validator is asked.
	Pages    string
	Validate Validator
	Admitter Admitter
	Limits   Limits
	Log      *slog.Logger
	// AnswerWithin bounds an answer; AnswerWait when 0.
	AnswerWithin time.Duration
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
	if challenge, err = gate.Challenger.Challenge(request.Context(), asked.Account, gate.Pages); err != nil {
		gate.Log.Error("a challenge failed", "account", asked.Account, "error", err.Error())
		http.Error(writer, "no challenge now", http.StatusInternalServerError)
		return
	}
	writeJSON(writer, challenge)
}

// answer checks an answer, has the provider judge it, and lets its person
// in, all within AnswerWithin.
func (gate Gate) answer(writer http.ResponseWriter, request *http.Request) {
	var within time.Duration = gate.AnswerWithin
	if within <= 0 {
		within = AnswerWait
	}
	var bounded context.Context
	var cancel context.CancelFunc
	bounded, cancel = context.WithTimeout(request.Context(), within)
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
	var data json.RawMessage
	if gate.Pages != "" {
		var let bool
		if let, data, err = gate.Validate(bounded, checked.Account, checked.Gathered); err != nil {
			gate.Log.Error("the provider's validation failed", "account", checked.Account, "error", err.Error())
			http.Error(writer, "too many at once", http.StatusTooManyRequests)
			return
		}
		if !let {
			gate.Log.Info("the provider did not let a person in", "account", checked.Account)
			writeJSON(writer, refused)
			return
		}
	}
	if !gate.Limits.RoomToPass() {
		http.Error(writer, "too many at once", http.StatusTooManyRequests)
		return
	}
	var pass Pass
	if pass, err = gate.Admitter.Admit(bounded, checked.Account, data); err != nil {
		gate.Log.Error("letting a person in failed", "account", checked.Account, "error", err.Error())
		http.Error(writer, "not let in now", http.StatusServiceUnavailable)
		return
	}
	gate.Limits.Passed()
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

// writeJSON writes body as JSON, status 200.
func writeJSON(writer http.ResponseWriter, body []byte) {
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write(body)
}
