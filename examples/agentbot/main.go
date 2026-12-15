// The agent bot, botkit's example of a bot whose mind is an AI coding
// agent.

// The agent bot answers each person through an AI coding agent: Claude
// Code, OpenCode or Codex, whichever its -harness flag names, one
// locked-down session per person, in a folder of their own, so one
// person's conversation never reaches another's
// (docs/botkit-design.md §Agent harnesses). It lets in anyone.
//
// Run it with the bot's settings in the environment, as the echo bot's,
// and its agent's in flags:
//
//	agentbot -harness opencode -model anthropic/claude-sonnet-4-5 -folder /var/lib/agentbot
//
//	BOTKIT_PROFILE      the bot's Botropolis profile
//	BOTKIT_CLI          the `botropolis` program (botropolis on PATH when unset)
//	BOTKIT_PASSWORD     the profile's password
//	BOTKIT_GATE         the gate's HTTPS address, served here at /gate/
//	BOTKIT_SEAL_KEY     the seal key, 64 hex digits
//	BOTKIT_LANDING_PAGE the landing page's HTTPS address, or unset for none
//	BOTKIT_LISTEN       the address to serve on (:8080 when unset)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"

	botkit "github.com/diagramtale/botropolis-botkit"
	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/agent/harness"
)

// instructions are what every person's session is told it is.
const instructions string = "You are a helpful assistant in a chat app. Answer briefly, in plain text."

// accountPattern is what an account's ID is made of, so it can name a
// folder and nothing outside it.
var accountPattern *regexp.Regexp = regexp.MustCompile(`^[0-9a-f]{1,128}$`)

// answerer keeps one agent session per person, each in a folder of its
// own under folder, started on their first message.
type answerer struct {
	starter agent.Starter
	model   string
	folder  string
	// mutex guards sessions.
	mutex    sync.Mutex
	sessions map[string]*personSession
}

// personSession is one person's session; its mutex keeps their questions
// one at a time, as a session takes them.
type personSession struct {
	mutex   sync.Mutex
	session agent.Session
	folder  string
}

// newAnswerer is an answerer starting sessions on starter, in folders
// under folder.
func newAnswerer(starter agent.Starter, model string, folder string) *answerer {
	return &answerer{starter: starter, model: model, folder: folder, sessions: map[string]*personSession{}}
}

// sessionOf is account's session, started in their folder when they have
// none yet.
func (answering *answerer) sessionOf(account string) (*personSession, error) {
	if !accountPattern.MatchString(account) {
		return nil, fmt.Errorf("%q is no account", account)
	}
	answering.mutex.Lock()
	defer answering.mutex.Unlock()
	var person *personSession = answering.sessions[account]
	if person != nil {
		return person, nil
	}
	var folder string = filepath.Join(answering.folder, account)
	var err error = os.MkdirAll(folder, 0o700)
	if err != nil {
		return nil, err
	}
	var session agent.Session
	session, err = answering.starter.Start(agent.SessionRequest{
		WorkingFolder: folder,
		Instructions:  instructions,
		Model:         answering.model,
		LockedDown:    true,
	})
	if err != nil {
		return nil, err
	}
	person = &personSession{session: session, folder: folder}
	answering.sessions[account] = person
	return person, nil
}

// answer asks account's session question and is its answer.
func (answering *answerer) answer(account string, question string) (string, error) {
	var person *personSession
	var err error
	person, err = answering.sessionOf(account)
	if err != nil {
		return "", err
	}
	person.mutex.Lock()
	defer person.mutex.Unlock()
	var turn agent.Turn
	turn, err = person.session.Ask(account, question, nil)
	if err != nil {
		return "", err
	}
	if turn.Failed {
		return "", errors.New("the agent's turn failed")
	}
	return turn.Text, nil
}

// forget stops account's session and deletes their folder.
func (answering *answerer) forget(account string) error {
	if !accountPattern.MatchString(account) {
		return nil
	}
	answering.mutex.Lock()
	var person *personSession = answering.sessions[account]
	delete(answering.sessions, account)
	answering.mutex.Unlock()
	if person != nil {
		person.session.Stop()
	}
	return os.RemoveAll(filepath.Join(answering.folder, account))
}

// stopAll stops every session, keeping their folders.
func (answering *answerer) stopAll() {
	answering.mutex.Lock()
	defer answering.mutex.Unlock()
	var person *personSession
	for _, person = range answering.sessions {
		person.session.Stop()
	}
	answering.sessions = map[string]*personSession{}
}

// agentBot is the agent bot's Handler.
type agentBot struct {
	answering *answerer
}

// Validate lets in anyone.
func (agentBot) Validate(context.Context, string, json.RawMessage) (botkit.Verdict, error) {
	return botkit.Verdict{Pass: true}, nil
}

// Admitted greets the person.
func (agentBot) Admitted(callContext context.Context, session *botkit.Session) error {
	return session.Send(callContext, "Hello! Ask me anything.")
}

// Messages answers each text through the person's agent session.
func (bot agentBot) Messages(callContext context.Context, session *botkit.Session, messages []botkit.Message) error {
	var each botkit.Message
	for _, each = range messages {
		if each.Type != botkit.MessageText || each.Text == "" {
			continue
		}
		var answer string
		var err error
		answer, err = bot.answering.answer(session.Account(), each.Text)
		if err != nil {
			log.Printf("agentbot: answering %s: %v", session.Account(), err)
			answer = "Sorry, I could not answer that."
		}
		err = session.Send(callContext, answer)
		if err != nil {
			return err
		}
	}
	return nil
}

// Removed stops the person's session and deletes their folder.
func (bot agentBot) Removed(_ context.Context, account string) error {
	return bot.answering.forget(account)
}

// orDefault is the environment's value of name, or fallback.
func orDefault(name string, fallback string) string {
	var value string = os.Getenv(name)
	if value != "" {
		return value
	}
	return fallback
}

func main() {
	var harnessName *string = flag.String("harness", harness.ClaudeCode, fmt.Sprintf("the agent harness, one of %v", harness.Names()))
	var model *string = flag.String("model", "", "the model, in the harness's own naming; empty is its default")
	var folder *string = flag.String("folder", "agentbot-people", "the folder holding each person's folder")
	flag.Parse()
	var starter agent.Starter
	var err error
	starter, err = harness.New(*harnessName, harness.Options{})
	if err != nil {
		log.Fatal(err)
	}
	var answering *answerer = newAnswerer(starter, *model, *folder)
	defer answering.stopAll()
	var kit *botkit.Kit
	kit, err = botkit.New(botkit.Config{
		Profile:     os.Getenv("BOTKIT_PROFILE"),
		CLI:         orDefault("BOTKIT_CLI", "botropolis"),
		Password:    os.Getenv("BOTKIT_PASSWORD"),
		Gate:        os.Getenv("BOTKIT_GATE"),
		SealKey:     os.Getenv("BOTKIT_SEAL_KEY"),
		LandingPage: os.Getenv("BOTKIT_LANDING_PAGE"),
	}, agentBot{answering: answering})
	if err != nil {
		log.Fatal(err)
	}
	var callContext context.Context
	var stop context.CancelFunc
	callContext, stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var routes *http.ServeMux = http.NewServeMux()
	routes.Handle("/gate/", http.StripPrefix("/gate", kit.GateHandler()))
	var server *http.Server = &http.Server{Addr: orDefault("BOTKIT_LISTEN", ":8080"), Handler: routes}
	var serve func() = func() {
		var failure error = server.ListenAndServe()
		if failure != nil && !errors.Is(failure, http.ErrServerClosed) {
			log.Fatal(failure)
		}
	}
	go serve()
	if err = kit.Run(callContext); err != nil {
		log.Print(err)
	}
	_ = server.Shutdown(context.Background())
}
