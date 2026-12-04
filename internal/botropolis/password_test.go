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

// overlaps is what `account password` found still running when it ran:
// a `listen`, an `inbox --follow`, or a slow command; "" when nothing.
func overlaps() string {
	var read []byte
	read, _ = os.ReadFile(filepath.Join(os.Getenv("STAND_IN_RECORDS"), "overlaps"))
	return string(read)
}

// waitForStarts waits up to 5 seconds for the stand-in to have started
// long, "listen" or "inbox", count times, as its `<long>-processes`
// record says: written once its run is recorded.
func waitForStarts(test *testing.T, long string, count int) {
	test.Helper()
	var deadline time.Time = time.Now().Add(5 * time.Second)
	var started []byte
	for {
		started, _ = os.ReadFile(filepath.Join(os.Getenv("STAND_IN_RECORDS"), long+"-processes"))
		if strings.Count(string(started), "\n") >= count {
			return
		}
		if time.Now().After(deadline) {
			test.Fatalf("%s never started %d times", long, count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestAChangedPasswordRunsEveryLaterCommandAndTheLongRunsAgain changes the
// password while `listen` and `inbox --follow` run: both are stopped
// before `account password` runs, which runs with the current password
// and the new one; both are started again at once with the new one,
// reporting no failure; and every later command runs with it.
func TestAChangedPasswordRunsEveryLaterCommandAndTheLongRunsAgain(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	// a restart after a failure would wait an hour: one seen is the change's
	commandLine.restartDelay = time.Hour
	var events string = filepath.Join(test.TempDir(), "events")
	var err error
	if err = os.WriteFile(events, nil, 0o600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_EVENTS", events)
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
	var running sync.WaitGroup
	running.Add(2)
	var keepOnline func() = func() {
		defer running.Done()
		commandLine.KeepOnline(runContext, report)
	}
	var follow func() = func() {
		defer running.Done()
		commandLine.FollowEvents(runContext, func(InboxEvent) {}, report)
	}
	go keepOnline()
	go follow()
	waitForStarts(test, "listen", 1)
	waitForStarts(test, "inbox", 1)

	if err = commandLine.ChangePassword(context.Background(), "the-new"); err != nil {
		test.Fatal(err)
	}
	waitForStarts(test, "listen", 2)
	waitForStarts(test, "inbox", 2)
	if err = commandLine.Send(context.Background(), "person-1", "hello"); err != nil {
		test.Fatal(err)
	}
	stop()
	running.Wait()

	if overlaps() != "" {
		test.Errorf("account password ran beside: %q", overlaps())
	}
	var changes []string = runEnvironments(test, "account password --profile onboarding")
	if len(changes) != 1 || !strings.Contains(changes[0], "BOTROPOLIS_PASSWORD=the-old\n") || !strings.Contains(changes[0], "BOTROPOLIS_NEW_PASSWORD=the-new\n") {
		test.Fatalf("account password's environment: %q", changes)
	}
	var long string
	for _, long = range []string{"listen", "inbox --follow"} {
		var runs []string = runEnvironments(test, long)
		if len(runs) != 2 || !strings.Contains(runs[0], "BOTROPOLIS_PASSWORD=the-old\n") || !strings.Contains(runs[1], "BOTROPOLIS_PASSWORD=the-new\n") {
			test.Fatalf("%s's environments: %q", long, runs)
		}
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

// TestAChangeWaitsForACommandRunning has a change asked for while a
// command runs: `account password` runs once it has ended, never beside
// it.
func TestAChangeWaitsForACommandRunning(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	test.Setenv("STAND_IN_SLOW", "send")
	var sent chan error = make(chan error, 1)
	var send func() = func() {
		sent <- commandLine.Send(context.Background(), "person-1", "hello")
	}
	go send()
	var marked string = filepath.Join(os.Getenv("STAND_IN_RECORDS"), "slow-running")
	var deadline time.Time = time.Now().Add(5 * time.Second)
	var err error
	for {
		if _, err = os.Stat(marked); err == nil {
			break
		}
		if time.Now().After(deadline) {
			test.Fatal("the send never started")
		}
		time.Sleep(time.Millisecond)
	}
	if err = commandLine.ChangePassword(context.Background(), "the-new"); err != nil {
		test.Fatal(err)
	}
	if err = <-sent; err != nil {
		test.Fatal(err)
	}
	if overlaps() != "" {
		test.Errorf("account password ran beside: %q", overlaps())
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-old\n") {
		test.Fatalf("the send's environment: %q", sends)
	}
}

// TestAChangeFailingAfterItsWriteIsTakenAsMade has `account password`
// fail after writing the keys, as one whose Keychain update fails does:
// asked again with the new password as the current one, it holds, so the
// change is taken as made and later commands run with the new password.
func TestAChangeFailingAfterItsWriteIsTakenAsMade(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	test.Setenv("STAND_IN_WRITES_THEN_FAILS", "1")
	var err error
	if err = commandLine.ChangePassword(context.Background(), "the-new"); err != nil {
		test.Fatal(err)
	}
	if err = commandLine.Send(context.Background(), "person-1", "hello"); err != nil {
		test.Fatal(err)
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-new\n") {
		test.Fatalf("a later command's environment: %q", sends)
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
