// Tests of changing the bot's password while it runs, against the
// stand-in program (testdata/botropolis-stand-in.sh).

package botropolis

import (
	"context"
	"errors"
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
// write the keys and then fail, as one whose time ran out does: asked
// again with the new password as the current one, it holds, so the
// change is taken as made and later commands run with the new password.
func TestAChangeFailingAfterItsWriteIsTakenAsMade(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	test.Setenv("STAND_IN_TIMES_OUT_ONCE", "1")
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

// TestAKeychainRefusingTheNewPasswordFailsTheChange has `account
// password` write the keys and then fail on every run, as the CLI does
// while the Keychain refuses the new password: asking again fails too,
// so the error is returned, though the keys are under the new password,
// and later commands still run with the old one until the provider calls
// it again or restarts with the new one.
func TestAKeychainRefusingTheNewPasswordFailsTheChange(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	test.Setenv("STAND_IN_KEYCHAIN_REFUSES", "1")
	var err error = commandLine.ChangePassword(context.Background(), "the-new")
	if err == nil || !strings.Contains(err.Error(), "the Keychain refused") {
		test.Fatalf("error %v", err)
	}
	if recorded(test, "keys-under") != "the-new" {
		test.Fatalf("the keys are under %q", recorded(test, "keys-under"))
	}
	var changes []string = runEnvironments(test, "account password")
	if len(changes) != 2 || !strings.Contains(changes[1], "BOTROPOLIS_PASSWORD=the-new\n") {
		test.Fatalf("not asked again with the new password: %q", changes)
	}
	if err = commandLine.Send(context.Background(), "person-1", "hello"); err != nil {
		test.Fatal(err)
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-old\n") {
		test.Fatalf("a later command's environment: %q", sends)
	}
}

// TestAChangeWhileAHandlerSendsEndsWithBoth changes the password while
// `inbox --follow`'s handler is handling an event and sends once the
// change has started, as a handler answering a person does: the send
// runs, the handler returns, and the change is made after it, neither
// waiting on the other for ever.
func TestAChangeWhileAHandlerSendsEndsWithBoth(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	commandLine.restartDelay = time.Hour
	var events string = filepath.Join(test.TempDir(), "events")
	var err error
	if err = os.WriteFile(events, []byte(`{"id":3,"type":"contact_removed","contact":"p"}`+"\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_EVENTS", events)
	var runContext context.Context
	var stop context.CancelFunc
	runContext, stop = context.WithCancel(context.Background())
	defer stop()
	var handling chan struct{} = make(chan struct{})
	var changing chan struct{} = make(chan struct{})
	var sent chan error = make(chan error, 1)
	var once sync.Once
	var answer func() = func() {
		close(handling)
		<-changing
		// the change has reached its wait for `inbox --follow` to end
		time.Sleep(100 * time.Millisecond)
		sent <- commandLine.Send(context.Background(), "p", "hello")
	}
	var handle func(InboxEvent) = func(InboxEvent) { once.Do(answer) }
	var followed chan struct{} = make(chan struct{})
	var follow func() = func() {
		defer close(followed)
		commandLine.FollowEvents(runContext, handle, func(error) {})
	}
	go follow()
	<-handling
	var changed chan error = make(chan error, 1)
	var change func() = func() {
		changed <- commandLine.ChangePassword(context.Background(), "the-new")
	}
	go change()
	close(changing)
	select {
	case err = <-changed:
	case <-time.After(5 * time.Second):
		test.Fatal("the change and the handler wait on each other")
	}
	if err != nil {
		test.Fatal(err)
	}
	if err = <-sent; err != nil {
		test.Fatal(err)
	}
	stop()
	<-followed
	if overlaps() != "" {
		test.Errorf("account password ran beside: %q", overlaps())
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-old\n") {
		test.Fatalf("the handler's send's environment: %q", sends)
	}
}

// TestAChangeRelocksOnlyOnceTheLongRunsHaveEnded holds a long run
// started: a change ends its context at once, but relocks only once the
// run has said it ended.
func TestAChangeRelocksOnlyOnceTheLongRunsHaveEnded(test *testing.T) {
	var held *password = newPassword("the-old")
	var runContext context.Context
	var stop func()
	var err error
	if runContext, _, stop, err = held.forLongRun(context.Background()); err != nil {
		test.Fatal(err)
	}
	var relocked chan string = make(chan string, 1)
	var relock func(current string) error = func(current string) error {
		relocked <- current
		return nil
	}
	var changed chan error = make(chan error, 1)
	var change func() = func() {
		changed <- held.change(context.Background(), "the-new", relock)
	}
	go change()
	<-runContext.Done()
	if !changedDuring(runContext) {
		test.Fatalf("the long run ended with %v", context.Cause(runContext))
	}
	select {
	case <-relocked:
		test.Fatal("relocked while the long run had not ended")
	case <-time.After(100 * time.Millisecond):
	}
	stop()
	var current string = <-relocked
	if current != "the-old" {
		test.Fatalf("relocked with %q", current)
	}
	if err = <-changed; err != nil {
		test.Fatal(err)
	}
	var value string
	if _, value, stop, err = held.forLongRun(context.Background()); err != nil || value != "the-new" {
		test.Fatalf("the next long run starts with %q, %v", value, err)
	}
	stop()
}

// TestAChangeGivesUpWhenItsContextEnds holds a long run that never
// ends: the change gives up when its context ends, relocking nothing,
// and long runs start again with the password before.
func TestAChangeGivesUpWhenItsContextEnds(test *testing.T) {
	var held *password = newPassword("the-old")
	var stop func()
	var err error
	if _, _, stop, err = held.forLongRun(context.Background()); err != nil {
		test.Fatal(err)
	}
	defer stop()
	var relock func(current string) error = func(string) error {
		test.Error("relocked while a long run ran")
		return nil
	}
	var changeContext context.Context
	var cancel context.CancelFunc
	changeContext, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err = held.change(changeContext, "the-new", relock); !errors.Is(err, context.DeadlineExceeded) {
		test.Fatalf("error %v", err)
	}
	var value string
	var again func()
	if _, value, again, err = held.forLongRun(context.Background()); err != nil || value != "the-old" {
		test.Fatalf("the next long run starts with %q, %v", value, err)
	}
	again()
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

// TestAChangeThroughTheCommandLineGivesUpWhenItsContextEnds calls
// ChangePassword while a long run never ends: it gives up with its
// context's cause, `account password` never run, and fails within 5
// seconds should it wait on.
func TestAChangeThroughTheCommandLineGivesUpWhenItsContextEnds(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	var stop func()
	var err error
	if _, _, stop, err = commandLine.password.forLongRun(context.Background()); err != nil {
		test.Fatal(err)
	}
	defer stop()
	var changeContext context.Context
	var cancel context.CancelFunc
	changeContext, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var changed chan error = make(chan error, 1)
	var change func() = func() { changed <- commandLine.ChangePassword(changeContext, "the-new") }
	go change()
	select {
	case err = <-changed:
	case <-time.After(5 * time.Second):
		test.Fatal("the change never gave up")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		test.Fatalf("error %v", err)
	}
	if _, err = os.Stat(filepath.Join(os.Getenv("STAND_IN_RECORDS"), "arguments")); !errors.Is(err, os.ErrNotExist) {
		test.Fatalf("a command ran: %v", err)
	}
}

// TestTwoChangesAtOnceRunOneAfterTheOther starts two changes while a long
// run holds them back: once it ends, both are made, one relocking after
// the other, the second from the first's new password.
func TestTwoChangesAtOnceRunOneAfterTheOther(test *testing.T) {
	var held *password = newPassword("the-old")
	var stop func()
	var err error
	if _, _, stop, err = held.forLongRun(context.Background()); err != nil {
		test.Fatal(err)
	}
	var lock sync.Mutex
	var relocking int
	var currents []string
	var relock func(current string) error = func(current string) error {
		lock.Lock()
		relocking++
		var overlapped bool = relocking > 1
		currents = append(currents, current)
		lock.Unlock()
		time.Sleep(20 * time.Millisecond)
		lock.Lock()
		relocking--
		lock.Unlock()
		if overlapped {
			return errors.New("two relocks at once")
		}
		return nil
	}
	var changeContext context.Context
	var cancel context.CancelFunc
	changeContext, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var changes sync.WaitGroup
	var failures [2]error
	var values [2]string = [2]string{"the-first", "the-second"}
	var changeTo func(index int) = func(index int) {
		defer changes.Done()
		failures[index] = held.change(changeContext, values[index], relock)
	}
	changes.Add(2)
	go changeTo(0)
	go changeTo(1)
	time.Sleep(50 * time.Millisecond)
	stop()
	changes.Wait()
	if failures[0] != nil || failures[1] != nil {
		test.Fatalf("errors %v", failures)
	}
	held.state.Lock()
	var final string = held.value
	held.state.Unlock()
	if len(currents) != 2 || currents[0] != "the-old" || (currents[1] != "the-first" && currents[1] != "the-second") || currents[1] == final {
		test.Fatalf("relocked from %q, the password now %q", currents, final)
	}
}

// TestAWrongCurrentPasswordFailsTheChange has the keys under a password
// botkit does not run with: `account password` fails, asked again with
// the new one too, the keys are left as they were, and later commands
// still run with the password before.
func TestAWrongCurrentPasswordFailsTheChange(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-old")
	var err error
	if err = os.WriteFile(filepath.Join(os.Getenv("STAND_IN_RECORDS"), "keys-under"), []byte("another"), 0o600); err != nil {
		test.Fatal(err)
	}
	if err = commandLine.ChangePassword(context.Background(), "the-new"); err == nil || !strings.Contains(err.Error(), "wrong password") {
		test.Fatalf("error %v", err)
	}
	if recorded(test, "keys-under") != "another" {
		test.Fatalf("the keys are under %q", recorded(test, "keys-under"))
	}
	if err = commandLine.Send(context.Background(), "person-1", "hello"); err != nil {
		test.Fatal(err)
	}
	var sends []string = runEnvironments(test, "send")
	if len(sends) != 1 || !strings.Contains(sends[0], "BOTROPOLIS_PASSWORD=the-old\n") {
		test.Fatalf("a later command's environment: %q", sends)
	}
}
