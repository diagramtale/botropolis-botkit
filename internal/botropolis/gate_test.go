// Tests of the gate's commands against the stand-in program: the seal key
// only in the environment, one check process for every answer, and an
// answer that is no JSON refused without it.

package botropolis

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sealKey is a seal key for the tests, 64 hex digits, no secret.
const sealKey string = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestAChallengeNamesTheProviderAndAccountTheSealKeyOnlyInTheEnvironment
// asks for one challenge with no pages.
func TestAChallengeNamesTheProviderAndAccountTheSealKeyOnlyInTheEnvironment(test *testing.T) {
	var gate GateCommandLine = NewGateCommandLine(standIn(test), "https://example.test/gate", sealKey)
	var challenge json.RawMessage
	var err error
	if challenge, err = gate.Challenge(context.Background(), "person-1", ""); err != nil {
		test.Fatal(err)
	}
	if string(challenge) != `{"sealed":"challenge-for-person-1"}` {
		test.Errorf("the challenge: %s", challenge)
	}
	var arguments string = recorded(test, "arguments")
	if arguments != "gate challenge --provider https://example.test/gate --account person-1\n" {
		test.Errorf("the arguments: %q", arguments)
	}
	if strings.Contains(arguments, sealKey) || !strings.Contains(recorded(test, "environment"), sealKeyVariable+"="+sealKey) {
		test.Error("the seal key is not in the environment alone")
	}
}

// TestAChallengeWithPagesNamesThem asks for a challenge naming the
// provider's pages.
func TestAChallengeWithPagesNamesThem(test *testing.T) {
	var gate GateCommandLine = NewGateCommandLine(standIn(test), "https://example.test/gate", sealKey)
	var err error
	if _, err = gate.Challenge(context.Background(), "person-1", "https://example.test/start"); err != nil {
		test.Fatal(err)
	}
	var arguments string = recorded(test, "arguments")
	if arguments != "gate challenge --provider https://example.test/gate --account person-1 --pages https://example.test/start\n" {
		test.Errorf("the arguments: %q", arguments)
	}
}

// TestAnswersGoThroughOneCheckOneLineEach checks two answers, written over
// two lines, and one that is no JSON.
func TestAnswersGoThroughOneCheckOneLineEach(test *testing.T) {
	var gate GateCommandLine = NewGateCommandLine(standIn(test), "https://example.test/gate", sealKey)
	defer gate.Stop()
	var checked GateChecked
	var err error
	if checked, err = gate.Check(context.Background(), []byte("{\n \"answer\": 1\n}")); err != nil {
		test.Fatal(err)
	}
	if checked.Passed || checked.Refused != "seal" {
		test.Errorf("refused: %+v", checked)
	}
	var passes string = filepath.Join(test.TempDir(), "checked")
	if err = os.WriteFile(passes, []byte(`{"ok":true,"account":"person-1","gathered":{"plan":"pro"}}`+"\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_CHECKED", passes)
	endTheCheck(gate)
	if checked, err = gate.Check(context.Background(), []byte(`{"answer": 2}`)); err != nil {
		test.Fatal(err)
	}
	if !checked.Passed || checked.Account != "person-1" || string(checked.Gathered) != `{"plan":"pro"}` {
		test.Errorf("passed: %+v", checked)
	}
	if checked, err = gate.Check(context.Background(), []byte("not json")); err != nil || checked.Refused != "unreadable" {
		test.Errorf("no JSON: %+v %v", checked, err)
	}
	if recorded(test, "input") != "{\"answer\":1}\n--\n{\"answer\":2}\n--\n" {
		test.Errorf("the lines written: %q", recorded(test, "input"))
	}
	if strings.Count(recorded(test, "arguments"), "gate check --serve") != 2 {
		test.Errorf("the checks started: %q", recorded(test, "arguments"))
	}
}

// endTheCheck stops the running check, as one failing is, so the next
// answer starts it afresh.
func endTheCheck(gate GateCommandLine) {
	gate.checking.turn <- struct{}{}
	defer func() { <-gate.checking.turn }()
	gate.checking.stop()
}

// TestAStoppedCheckStartsNoneAgain stops the gate, as a seal key's
// retirement does, then has an answer that raced it arrive: it fails with
// ErrCheckStopped, and no `gate check --serve` starts again.
func TestAStoppedCheckStartsNoneAgain(test *testing.T) {
	var gate GateCommandLine = NewGateCommandLine(standIn(test), "https://example.test/gate", sealKey)
	var err error
	if _, err = gate.Check(context.Background(), []byte(`{"answer": 1}`)); err != nil {
		test.Fatal(err)
	}
	gate.Stop()
	if _, err = gate.Check(context.Background(), []byte(`{"answer": 2}`)); !errors.Is(err, ErrCheckStopped) {
		test.Errorf("an answer after Stop: %v", err)
	}
	if strings.Count(recorded(test, "arguments"), "gate check --serve") != 1 {
		test.Errorf("the checks started: %q", recorded(test, "arguments"))
	}
}

// TestACheckThatHangsIsStoppedAndHoldsNoOtherAnswer has the check never
// answer: the answer fails within its deadline, and the next answer
// starts a fresh check, answered.
func TestACheckThatHangsIsStoppedAndHoldsNoOtherAnswer(test *testing.T) {
	var gate GateCommandLine = NewGateCommandLine(standIn(test), "https://example.test/gate", sealKey)
	defer gate.Stop()
	test.Setenv("STAND_IN_CHECK_HANGS", "1")
	var started time.Time = time.Now()
	var hanging context.Context
	var stopHanging context.CancelFunc
	hanging, stopHanging = context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer stopHanging()
	var err error
	if _, err = gate.Check(hanging, []byte(`{"answer": 1}`)); err == nil {
		test.Fatal("a check that hangs answered")
	}
	var waited time.Duration = time.Since(started)
	if waited > 5*time.Second {
		test.Errorf("waited %s", waited)
	}
	if err = os.Unsetenv("STAND_IN_CHECK_HANGS"); err != nil {
		test.Fatal(err)
	}
	var checked GateChecked
	if checked, err = gate.Check(context.Background(), []byte(`{"answer": 2}`)); err != nil || checked.Refused != "seal" {
		test.Errorf("the next answer: %+v %v", checked, err)
	}
	if strings.Count(recorded(test, "arguments"), "gate check --serve") != 2 {
		test.Errorf("the checks started: %q", recorded(test, "arguments"))
	}
}

// TestAnAnswerWaitsForTheCheckNoLongerThanItsDeadline holds the check on
// one answer that hangs: a second answer, behind it, fails once its own
// deadline passes, not when the first one's does.
func TestAnAnswerWaitsForTheCheckNoLongerThanItsDeadline(test *testing.T) {
	var gate GateCommandLine = NewGateCommandLine(standIn(test), "https://example.test/gate", sealKey)
	defer gate.Stop()
	test.Setenv("STAND_IN_CHECK_HANGS", "1")
	var first chan error = make(chan error, 1)
	var checkFirst func() = func() {
		var firstContext context.Context
		var cancelFirst context.CancelFunc
		firstContext, cancelFirst = context.WithTimeout(context.Background(), 3*time.Second)
		defer cancelFirst()
		var err error
		_, err = gate.Check(firstContext, []byte(`{"answer": 1}`))
		first <- err
	}
	go checkFirst()
	// the first answer takes the check's turn
	var deadline time.Time = time.Now().Add(2 * time.Second)
	for len(gate.checking.turn) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	var bounded context.Context
	var cancel context.CancelFunc
	bounded, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var started time.Time = time.Now()
	var err error
	if _, err = gate.Check(bounded, []byte(`{"answer": 2}`)); err == nil {
		test.Fatal("an answer behind a hung check answered")
	}
	var waited time.Duration = time.Since(started)
	if waited > time.Second {
		test.Errorf("the second answer waited %s", waited)
	}
	if err = <-first; err == nil {
		test.Error("the hung check answered")
	}
}
