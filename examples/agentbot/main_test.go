// Tests of the agent bot: each person answered by a session of their own,
// in a folder of their own, on each harness, its agent played by a
// stand-in (docs/botkit-design.md, acceptance criterion 25).

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/agent/harness"
	"github.com/diagramtale/botropolis-botkit/internal/agentfake"
)

// TestMain plays an agent when a harness started this test binary as one.
func TestMain(suite *testing.M) {
	var code int
	var played bool
	code, played = agentfake.Run(os.Args[1:])
	if played {
		os.Exit(code)
	}
	os.Exit(suite.Run())
}

// agentOf is the agent a stand-in plays for the harness name.
var agentOf map[string]string = map[string]string{harness.ClaudeCode: agentfake.ClaudeCode, harness.OpenCode: agentfake.OpenCode,
	harness.Codex: agentfake.Codex}

// TestTwoPeopleAreEachAnsweredFromAFolderOfTheirOwn asks for two people on
// each harness and checks each answer came from that person's folder, and
// that removing one deletes their folder alone.
func TestTwoPeopleAreEachAnsweredFromAFolderOfTheirOwn(test *testing.T) {
	var name string
	for _, name = range harness.Names() {
		var starter agent.Starter
		var err error
		starter, err = harness.New(name, harness.Options{Launchers: agentfake.Launchers{Agent: agentOf[name]}, Folder: test.TempDir()})
		if err != nil {
			test.Fatal(err)
		}
		var people string = test.TempDir()
		var answering *answerer = newAnswerer(starter, "", people)
		var account string
		for _, account = range []string{"a1a1", "b2b2"} {
			var answer string
			answer, err = answering.answer(account, "Who am I?")
			if err != nil {
				test.Fatalf("%s, %s: %v", name, account, err)
			}
			if answer != agentfake.Answer(filepath.Join(people, account), "Who am I?") {
				test.Errorf("%s answered %s with %q, not from their folder", name, account, answer)
			}
		}
		if err = answering.forget("a1a1"); err != nil {
			test.Fatal(err)
		}
		if _, err = os.Stat(filepath.Join(people, "a1a1")); !os.IsNotExist(err) {
			test.Errorf("%s: the removed person's folder is still there: %v", name, err)
		}
		if _, err = os.Stat(filepath.Join(people, "b2b2")); err != nil {
			test.Errorf("%s: the other person's folder: %v", name, err)
		}
		answering.stopAll()
	}
}

// TestAnAccountThatIsNoFolderNameIsRefused asks for an account that would
// name a folder outside the bot's.
func TestAnAccountThatIsNoFolderNameIsRefused(test *testing.T) {
	var answering *answerer = newAnswerer(nil, "", test.TempDir())
	var err error
	_, err = answering.answer("../escape", "hello")
	if err == nil {
		test.Error("an account naming a folder outside the bot's was taken")
	}
}
