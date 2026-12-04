// Tests of the limits against a clock of the test's.

package limits

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestTheHourlyCapAndThePerMinuteChallenges runs both limits across their
// windows.
func TestTheHourlyCapAndThePerMinuteChallenges(test *testing.T) {
	var now time.Time = time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	var limits *Limits = withClock(NewLimits(2, 3, 100, 10), &now)
	var round int
	for round = 0; round < 2; round++ {
		if !limits.TakePass() {
			test.Fatalf("pass %d refused", round)
		}
	}
	if limits.TakePass() {
		test.Error("a third pass of the hour had room")
	}
	limits.GiveBackPass()
	if !limits.TakePass() {
		test.Error("a place given back was not taken again")
	}
	now = now.Add(61 * time.Minute)
	if !limits.TakePass() {
		test.Error("a pass an hour later was refused")
	}
	for round = 0; round < 3; round++ {
		if !limits.MayChallenge("person-1") {
			test.Fatalf("challenge %d refused", round)
		}
	}
	if limits.MayChallenge("person-1") {
		test.Error("a fourth challenge in a minute was given")
	}
	if !limits.MayChallenge("person-2") {
		test.Error("another account's challenge was refused")
	}
	now = now.Add(61 * time.Second)
	if !limits.MayChallenge("person-1") {
		test.Error("a challenge a minute later was refused")
	}
	if len(limits.challengesFor) != 1 {
		test.Errorf("idle accounts are kept: %d", len(limits.challengesFor))
	}
}

// TestAPersonWhoLeavesIsForgotten counts a person's challenges and
// messages to their caps, forgets them, and lets them through again at
// once.
func TestAPersonWhoLeavesIsForgotten(test *testing.T) {
	var now time.Time = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var limits *Limits = withClock(NewLimits(10, 1, 100, 1), &now)
	if !limits.MayChallenge("person-1") || limits.MayChallenge("person-1") || !limits.MayTalk("person-1") || limits.MayTalk("person-1") || !limits.MayTalk("person-2") {
		test.Fatal("the caps were not reached")
	}
	limits.Forget("person-1")
	if len(limits.challengesFor) != 0 || len(limits.messagesFor) != 1 {
		test.Errorf("kept %d challengers and %d talkers", len(limits.challengesFor), len(limits.messagesFor))
	}
	if !limits.MayChallenge("person-1") || !limits.MayTalk("person-1") || limits.MayTalk("person-2") {
		test.Error("forgetting one person changed what is counted")
	}
}

// TestChallengesAreCappedForEveryoneAndMessagesForEachPerson gives many
// made-up accounts their challenge until everyone's cap, and one person
// their messages a minute.
func TestChallengesAreCappedForEveryoneAndMessagesForEachPerson(test *testing.T) {
	var now time.Time = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	var limits *Limits = withClock(NewLimits(2, 5, 3, 2), &now)
	var account string
	for _, account = range []string{"a", "b", "c"} {
		if !limits.MayChallenge(account) {
			test.Fatalf("%s refused", account)
		}
	}
	if limits.MayChallenge("d") {
		test.Error("a fourth account's challenge passed everyone's cap")
	}
	if !limits.MayTalk("person-1") || !limits.MayTalk("person-1") || limits.MayTalk("person-1") || !limits.MayTalk("person-2") {
		test.Error("messages were not counted per person, two a minute")
	}
	now = now.Add(61 * time.Second)
	if !limits.MayChallenge("d") || !limits.MayTalk("person-1") {
		test.Error("a minute later, still refused")
	}
}

// withClock is limits read against the time now points at.
func withClock(limits *Limits, now *time.Time) *Limits {
	limits.clock = func() time.Time { return *now }
	return limits
}

// TestPassesTakenAtOnceNeverPassTheCap takes places from many goroutines
// at once: no more than the cap are given.
func TestPassesTakenAtOnceNeverPassTheCap(test *testing.T) {
	var limits *Limits = NewLimits(5, 1, 1, 1)
	var taken atomic.Int32
	var group sync.WaitGroup
	var takeOne func() = func() {
		defer group.Done()
		if limits.TakePass() {
			taken.Add(1)
		}
	}
	var round int
	for round = 0; round < 50; round++ {
		group.Add(1)
		go takeOne()
	}
	group.Wait()
	if taken.Load() != 5 {
		test.Errorf("%d places taken of 5", taken.Load())
	}
}
