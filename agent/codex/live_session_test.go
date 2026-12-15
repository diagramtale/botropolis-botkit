// A test against real Codex, run only when BOTKIT_LIVE_CODEX names a
// launcher: it spends the account's usage, so it is not part of `make
// check`.
//
//	BOTKIT_LIVE_CODEX=codex go test ./agent/codex -run Live

package codex

import (
	"os"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestLiveASessionAnswersOneQuestion asks a real, locked-down Codex
// session one question.
func TestLiveASessionAnswersOneQuestion(test *testing.T) {
	var launcher string = os.Getenv("BOTKIT_LIVE_CODEX")
	if launcher == "" {
		test.Skip("BOTKIT_LIVE_CODEX names no launcher")
	}
	var session agent.Session
	var err error
	session, err = CodexStarter{}.Start(agent.SessionRequest{
		Launcher:      launcher,
		WorkingFolder: test.TempDir(),
		Instructions:  "You are a terse bot.",
		LockedDown:    true,
	})
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	defer session.Stop()
	var turn agent.Turn
	turn, err = session.Ask("live", "Reply with the single word PONG and nothing else.", nil)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	if turn.Failed || !strings.Contains(strings.ToUpper(turn.Text), "PONG") {
		test.Errorf("the turn is %+v", turn)
	}
	var status agent.Status = session.Status()
	if status.SessionIdentifier == "" || status.Model == "" {
		test.Errorf("the status is %+v", status)
	}
	test.Logf("answered %q on %s, %d of %d context tokens", turn.Text, status.Model, status.ContextTokens, status.ContextWindow)
}
