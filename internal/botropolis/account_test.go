// Tests of making the bot's account, once, in its Botropolis home, and
// keeping it online.

package botropolis

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTheBotIsMadeOnceInItsHome makes an account in the Botropolis home
// the environment names, marks it a bot, and makes it again:
// ErrAccountExists, as the CLI refuses a second.
func TestTheBotIsMadeOnceInItsHome(test *testing.T) {
	var home string = test.TempDir()
	test.Setenv("BOTROPOLIS_HOME", home)
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "bot", "runner-password")
	var callContext context.Context = context.Background()
	var identifier string
	var err error
	if identifier, err = commandLine.CreateAccount(callContext); err != nil || identifier != strings.Repeat("b", 40) {
		test.Fatalf("account %q, %v", identifier, err)
	}
	if _, err = os.Stat(filepath.Join(home, "made")); err != nil {
		test.Errorf("the account was not made in the bot's home: %v", err)
	}
	if err = commandLine.MarkBot(callContext); err != nil {
		test.Fatal(err)
	}
	if _, err = commandLine.CreateAccount(callContext); !errors.Is(err, ErrAccountExists) {
		test.Errorf("a second account: %v", err)
	}
	var arguments string = recorded(test, "arguments")
	var wanted string = "account create --profile bot\n" +
		"profile set --bot true --profile bot\n" +
		"account create --profile bot\n"
	if arguments != wanted {
		test.Errorf("arguments:\n%s\nwanted:\n%s", arguments, wanted)
	}
	var environment string = recorded(test, "environment")
	if !strings.Contains(environment, "BOTROPOLIS_HOME="+home+"\n") || !strings.Contains(environment, "BOTROPOLIS_PASSWORD=runner-password\n") {
		test.Error("the bot's home or password is not in the environment")
	}
	test.Setenv("STAND_IN_FAIL", "account create")
	test.Setenv("BOTROPOLIS_HOME", test.TempDir())
	if _, err = commandLine.CreateAccount(callContext); err == nil || errors.Is(err, ErrAccountExists) {
		test.Errorf("another failure: %v", err)
	}
}

// TestTheBotIsKeptOnline runs `listen` that ends at once: it is started
// again each time, until the run ends.
func TestTheBotIsKeptOnline(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "bot", "p")
	commandLine.restartDelay = time.Millisecond
	test.Setenv("STAND_IN_LISTEN_ENDS", "1")
	var runContext context.Context
	var stop context.CancelFunc
	runContext, stop = context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	var reported int
	var report func(error) = func(problem error) {
		reported++
		if reported == 3 {
			stop()
		}
	}
	commandLine.KeepOnline(runContext, report)
	if strings.Count(recorded(test, "arguments"), "listen --profile bot\n") < 3 {
		test.Errorf("listen was not started again:\n%s", recorded(test, "arguments"))
	}
}
