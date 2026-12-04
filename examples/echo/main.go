// The echo bot, botkit's example provider.

// The echo bot: botkit's smallest provider. Its pages, when it has them,
// gather a name; it lets in anyone who gave one, greets them by it, and
// echoes what they write.
//
// Run it with the bot's settings in the environment:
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
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	botkit "github.com/diagramtale/botropolis-botkit"
)

// echo is the echo bot's Handler.
type echo struct{}

// Validate lets in a person whose pages gathered a name, keeping it.
func (echo) Validate(_ context.Context, _ string, gathered json.RawMessage) (botkit.Verdict, error) {
	var read struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(gathered, &read) != nil || strings.TrimSpace(read.Name) == "" {
		return botkit.Verdict{}, nil
	}
	var data []byte
	var err error
	if data, err = json.Marshal(read); err != nil {
		return botkit.Verdict{}, err
	}
	return botkit.Verdict{Pass: true, Data: data}, nil
}

// Admitted greets the person, by name when their pages gave one.
func (echo) Admitted(callContext context.Context, session *botkit.Session) error {
	var read struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(session.Data(), &read)
	if read.Name == "" {
		return session.Send(callContext, "Hello! I echo what you write.")
	}
	return session.Send(callContext, "Hello, "+read.Name+"! I echo what you write.")
}

// Messages echoes each text.
func (echo) Messages(callContext context.Context, session *botkit.Session, messages []botkit.Message) error {
	var each botkit.Message
	for _, each = range messages {
		if each.Type != botkit.MessageText || each.Text == "" {
			continue
		}
		var err error = session.Send(callContext, each.Text)
		if err != nil {
			return err
		}
	}
	return nil
}

// Removed has nothing of the person's to delete.
func (echo) Removed(context.Context, string) error {
	return nil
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
	var kit *botkit.Kit
	var err error
	kit, err = botkit.New(botkit.Config{
		Profile:     os.Getenv("BOTKIT_PROFILE"),
		CLI:         orDefault("BOTKIT_CLI", "botropolis"),
		Password:    os.Getenv("BOTKIT_PASSWORD"),
		Gate:        os.Getenv("BOTKIT_GATE"),
		SealKey:     os.Getenv("BOTKIT_SEAL_KEY"),
		LandingPage: os.Getenv("BOTKIT_LANDING_PAGE"),
	}, echo{})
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
		log.Fatal(err)
	}
	_ = server.Shutdown(context.Background())
}
