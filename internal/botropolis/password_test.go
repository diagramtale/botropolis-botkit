// Tests of changing the bot's password while it runs, against the
// stand-in program (testdata/botropolis-stand-in.sh).

package botropolis

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// runEnvironments are the environments the stand-in recorded of each run
// whose arguments begin with command, in order.
func runEnvironments(test *testing.T, command string) []string {
	var found []string
	var block string
	for _, block = range strings.Split(recorded(test, "environment"), "== ")[1:] {
		if strings.HasPrefix(block, command) {
			found = append(found, block)
		}
	}
	return found
}

// waitForRuns waits up to 5 seconds for the stand-in to have run command
// count times.
func waitForRuns(test *testing.T, command string, count int) {
	test.Helper()
	var deadline time.Time = time.Now().Add(5 * time.Second)
	var runs []byte
	for {
		runs, _ = os.ReadFile(filepath.Join(os.Getenv("STAND_IN_RECORDS"), "arguments"))
		if strings.Count(string(runs), command) >= count {
			return
		}
		if time.Now().After(deadline) {
			test.Fatalf("%s never ran %d times:\n%s", command, count, runs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestAChangedPasswordRunsEveryLaterCommandAndListenAgain changes the
// password while `listen` runs: `account password` runs with the current
// password and the new one; `listen` is started again at once with the
// new one, reporting no failure; and every later command runs with it.
func TestAChangedPasswordRunsEveryLaterCommandAndListenAgain(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	// a restart after a failure would wait an hour: one seen is the change's
	commandLine.restartDelay = time.Hour
	var runContext context.Context
	var stop context.CancelFunc
	runContext, stop = context.WithCancel(context.Background())
	var lock sync.Mutex
	var problems []error
	var report func(error) = func(problem error) {
		lock.Lock()
		defer lock.Unlock()
		problems = append(problems, problem)
	}
	var stopped chan struct{} = make(chan struct{})
	var keepOnline func() = func() {
		defer close(stopped)
		commandLine.KeepOnline(runContext, report)
	}
	go keepOnline()
	waitForRuns(test, "listen", 1)

	var err error = commandLine.ChangePassword(context.Background(), "the-new")
	if err != nil {
		test.Fatal(err)
	}
	waitForRuns(test, "listen", 2)
	if err = commandLine.Send(context.Background(), "person-1", "hello"); err != nil {
		test.Fatal(err)
	}
	stop()
	<-stopped

	var changes []string = runEnvironments(test, "account password --profile onboarding")
	if len(changes) != 1 || !strings.Contains(changes[0], "BOTROPOLIS_PASSWORD=the-old\n") || !strings.Contains(changes[0], "BOTROPOLIS_NEW_PASSWORD=the-new\n") {
		test.Fatalf("account password's environment: %q", changes)
	}
	var listens []string = runEnvironments(test, "listen")
	if len(listens) != 2 || !strings.Contains(listens[0], "BOTROPOLIS_PASSWORD=the-old\n") || !strings.Contains(listens[1], "BOTROPOLIS_PASSWORD=the-new\n") {
		test.Fatalf("listen's environments: %q", listens)
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-new\n") {
		test.Fatalf("a later command's environment: %q", sends)
	}
	if strings.Contains(recorded(test, "arguments"), "the-new") {
		test.Error("the new password is in the arguments")
	}
	lock.Lock()
	defer lock.Unlock()
	if len(problems) != 0 {
		test.Errorf("a change reported as a failure: %v", problems)
	}
}

// TestAFailedChangeKeepsThePassword has `account password` fail: the
// error is returned, and later commands still run with the password
// before.
func TestAFailedChangeKeepsThePassword(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	test.Setenv("STAND_IN_FAIL", "account password")
	var err error = commandLine.ChangePassword(context.Background(), "the-new")
	if err == nil || !strings.Contains(err.Error(), "stand-in failure") {
		test.Fatalf("error %v", err)
	}
	if err = commandLine.Send(context.Background(), "person-1", "hello"); err != nil {
		test.Fatal(err)
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-old\n") {
		test.Fatalf("a later command's environment: %q", sends)
	}
}
