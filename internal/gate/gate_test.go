// Tests of the gate (docs/design.md, acceptance criterion 2), with
// stand-ins of the check, the provider's Validator, the admission and the
// limits. The checks themselves (the account's signature over the
// challenge, the proof and the gathered information, App Attest, single
// use, expiry) are `botropolis gate check`'s, tested in freechat; here,
// every refusal it gives keeps the person out and never reaches the
// provider, and what the provider judges is what the check gave back.

package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
	"github.com/diagramtale/botropolis-botkit/internal/limits"
)

// person is an account ID.
const person string = "1111111111111111111111111111111111111111"

// bot is the bot's account ID.
const bot string = "2222222222222222222222222222222222222222"

// challenges records each challenge asked for.
type challenges struct {
	lock  sync.Mutex
	asked []string
}

// Challenge records the account and the pages.
func (recorded *challenges) Challenge(_ context.Context, account string, pages string) (json.RawMessage, error) {
	recorded.lock.Lock()
	defer recorded.lock.Unlock()
	recorded.asked = append(recorded.asked, account+" "+pages)
	return json.RawMessage(`{"sealed":"challenge"}`), nil
}

// checks answers each answer by its body: {"refused": "<check>"} is
// refused for that check, any other passes for person, with the body's
// "gathered" given back as the check signed it.
type checks struct{}

// Check answers the answer.
func (checks) Check(_ context.Context, answer []byte) (botropolis.GateChecked, error) {
	var read struct {
		Refused  string          `json:"refused"`
		Gathered json.RawMessage `json:"gathered"`
	}
	if json.Unmarshal(answer, &read) != nil {
		return botropolis.GateChecked{Refused: "unreadable"}, nil
	}
	if read.Refused != "" {
		return botropolis.GateChecked{Refused: read.Refused}, nil
	}
	return botropolis.GateChecked{Passed: true, Account: person, Gathered: read.Gathered}, nil
}

// judge is the provider's Validator: it lets in what gathered `{"ok":
// true}`, keeping data, and records what it was asked.
type judge struct {
	lock  sync.Mutex
	asked []string
}

// validate judges gathered.
func (provider *judge) validate(_ context.Context, account string, gathered json.RawMessage) (bool, json.RawMessage, error) {
	provider.lock.Lock()
	provider.asked = append(provider.asked, account+" "+string(gathered))
	provider.lock.Unlock()
	var read struct {
		Ok bool `json:"ok"`
	}
	_ = json.Unmarshal(gathered, &read)
	return read.Ok, json.RawMessage(`{"user":7}`), nil
}

// admissions records each person let in.
type admissions struct {
	lock     sync.Mutex
	admitted []string
}

// Admit records the account and its data.
func (recorded *admissions) Admit(_ context.Context, account string, data json.RawMessage) (Pass, error) {
	recorded.lock.Lock()
	defer recorded.lock.Unlock()
	recorded.admitted = append(recorded.admitted, account+" "+string(data))
	return Pass{Bot: bot, Contacts: []string{bot}}, nil
}

// fixture is a gate with its stand-ins.
type fixture struct {
	gate       Gate
	challenges *challenges
	judge      *judge
	admissions *admissions
}

// newFixture is a gate with pages, or none, and limits of admissions an
// hour and challenges a minute.
func newFixture(pages string, admissionsAnHour int, challengesAMinute int) fixture {
	var made fixture = fixture{challenges: &challenges{}, judge: &judge{}, admissions: &admissions{}}
	made.gate = Gate{
		Challenger: made.challenges,
		Checker:    checks{},
		Pages:      pages,
		Validate:   made.judge.validate,
		Admitter:   made.admissions,
		Limits:     limits.NewLimits(admissionsAnHour, challengesAMinute, 1000, 10),
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return made
}

// post posts body to path, answering its status and body.
func (made fixture) post(test *testing.T, path string, body string) (int, string) {
	test.Helper()
	var recorder *httptest.ResponseRecorder = httptest.NewRecorder()
	made.gate.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body)))
	return recorder.Code, strings.TrimSpace(recorder.Body.String())
}

// TestEveryRefusedAnswerKeepsThePersonOutAndNeverReachesTheProvider
// answers with nothing, and with each refusal the check gives: a forged
// signature, a reused or expired challenge, gathered information changed
// after signing, and no JSON. Each answers {"passed": false}, sending the
// app back to the pages, and the provider is never asked.
func TestEveryRefusedAnswerKeepsThePersonOutAndNeverReachesTheProvider(test *testing.T) {
	var made fixture = newFixture("https://provider.test/start", 10, 10)
	var answers []string = []string{
		``,
		`{"refused":"signature"}`,
		`{"refused":"used"}`,
		`{"refused":"expired"}`,
		`{"refused":"signature","gathered":{"ok":true}}`,
		`not json`,
	}
	var answer string
	for _, answer = range answers {
		var status int
		var said string
		status, said = made.post(test, "/answer", answer)
		if status != http.StatusOK || said != `{"passed":false}` {
			test.Errorf("answer %q: %d %s", answer, status, said)
		}
	}
	if len(made.judge.asked) != 0 || len(made.admissions.admitted) != 0 {
		test.Errorf("asked %v, admitted %v", made.judge.asked, made.admissions.admitted)
	}
}

// TestAValidAnswerPassesOnlyWhenTheProviderLetsItIn answers validly
// twice: gathered information the provider refuses sends the app back to
// the pages; what it lets in is admitted with its data, and the pass
// names the bot.
func TestAValidAnswerPassesOnlyWhenTheProviderLetsItIn(test *testing.T) {
	var made fixture = newFixture("https://provider.test/start", 10, 10)
	var status int
	var said string
	status, said = made.post(test, "/answer", `{"gathered":{"ok":false}}`)
	if status != http.StatusOK || said != `{"passed":false}` || len(made.admissions.admitted) != 0 {
		test.Errorf("refused by the provider: %d %s %v", status, said, made.admissions.admitted)
	}
	status, said = made.post(test, "/answer", `{"gathered":{"ok":true}}`)
	if status != http.StatusOK || said != `{"passed":true,"bot":"`+bot+`","contacts":["`+bot+`"],"bundle":null}` {
		test.Errorf("let in: %d %s", status, said)
	}
	if len(made.judge.asked) != 2 || made.judge.asked[1] != person+` {"ok":true}` {
		test.Errorf("the provider was asked %v", made.judge.asked)
	}
	if len(made.admissions.admitted) != 1 || made.admissions.admitted[0] != person+` {"user":7}` {
		test.Errorf("admitted %v", made.admissions.admitted)
	}
}

// TestWithNoPagesBotkitsCheckAloneDecides has no pages: the challenge
// names none, and a valid answer lets the person in without asking the
// provider.
func TestWithNoPagesBotkitsCheckAloneDecides(test *testing.T) {
	var made fixture = newFixture("", 10, 10)
	var status int
	var said string
	status, _ = made.post(test, "/challenge", `{"account":"`+person+`"}`)
	if status != http.StatusOK || made.challenges.asked[0] != person+" " {
		test.Errorf("the challenge: %d %v", status, made.challenges.asked)
	}
	status, said = made.post(test, "/answer", `{}`)
	if status != http.StatusOK || !strings.HasPrefix(said, `{"passed":true`) {
		test.Errorf("let in: %d %s", status, said)
	}
	if len(made.judge.asked) != 0 || len(made.admissions.admitted) != 1 || made.admissions.admitted[0] != person+" " {
		test.Errorf("asked %v, admitted %v", made.judge.asked, made.admissions.admitted)
	}
}

// TestAChallengeNamesThePages asks for a challenge with pages, and with
// no account ID.
func TestAChallengeNamesThePages(test *testing.T) {
	var made fixture = newFixture("https://provider.test/start", 10, 10)
	var status int
	var said string
	status, said = made.post(test, "/challenge", `{"account":"`+person+`"}`)
	if status != http.StatusOK || said != `{"sealed":"challenge"}` || made.challenges.asked[0] != person+" https://provider.test/start" {
		test.Errorf("the challenge: %d %s %v", status, said, made.challenges.asked)
	}
	if status, _ = made.post(test, "/challenge", `{"account":"me"}`); status != http.StatusBadRequest {
		test.Errorf("no account ID: %d", status)
	}
}

// TestTheLimitsAreKept asks for challenges past the minute's few, and
// passes past the hour's cap: each answered 429, the second person never
// admitted.
func TestTheLimitsAreKept(test *testing.T) {
	var made fixture = newFixture("https://provider.test/start", 1, 2)
	var status int
	var round int
	for round = 0; round < 2; round++ {
		if status, _ = made.post(test, "/challenge", `{"account":"`+person+`"}`); status != http.StatusOK {
			test.Fatalf("challenge %d: %d", round, status)
		}
	}
	if status, _ = made.post(test, "/challenge", `{"account":"`+person+`"}`); status != http.StatusTooManyRequests {
		test.Errorf("a challenge past the minute's few: %d", status)
	}
	if status, _ = made.post(test, "/answer", `{"gathered":{"ok":true}}`); status != http.StatusOK {
		test.Fatalf("the first pass: %d", status)
	}
	if status, _ = made.post(test, "/answer", `{"gathered":{"ok":true}}`); status != http.StatusTooManyRequests {
		test.Errorf("a pass past the hour's cap: %d", status)
	}
	if len(made.admissions.admitted) != 1 {
		test.Errorf("admitted %v", made.admissions.admitted)
	}
}
