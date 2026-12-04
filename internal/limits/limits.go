// botkit's limits, kept in memory: the hourly cap on people let through
// the gate, a few challenges a minute per account, and a person's
// messages a minute.

// Package limits holds gating's and isolation's limits in memory only
// (docs/botkit-design.md §The four parts): nothing about a person is
// written; a restart forgets them.
package limits

import (
	"sync"
	"time"
)

// Limits counts what the service gave, against its caps.
type Limits struct {
	lock          sync.Mutex
	hourlyPasses  int
	perMinute     int
	overall       int
	messages      int
	clock         func() time.Time
	passes        []Place
	placesTaken   uint64
	challenges    []time.Time
	challengesFor map[string][]time.Time
	messagesFor   map[string][]time.Time
}

// Place is one of the hourly cap's places, as TakePass took it.
type Place struct {
	at     time.Time
	number uint64
}

// NewLimits returns limits of hourlyPasses new people let through an
// hour, overall; perMinute challenges a minute for one account; overall
// challenges a minute for everyone together, as the account a challenge
// names is the asker's to choose; and messages a minute from one person.
func NewLimits(hourlyPasses int, perMinute int, overall int, messages int) *Limits {
	return &Limits{hourlyPasses: hourlyPasses, perMinute: perMinute, overall: overall, messages: messages, clock: time.Now, challengesFor: map[string][]time.Time{}, messagesFor: map[string][]time.Time{}}
}

// within keeps those of times after since.
func within(times []time.Time, since time.Time) []time.Time {
	var kept []time.Time
	var each time.Time
	for _, each = range times {
		if each.After(since) {
			kept = append(kept, each)
		}
	}
	return kept
}

// MayChallenge counts a challenge for account, and says whether it is
// within its few a minute and everyone's a minute together.
func (limits *Limits) MayChallenge(account string) bool {
	limits.lock.Lock()
	var now time.Time = limits.clock()
	limits.challenges = within(limits.challenges, now.Add(-time.Minute))
	var full bool = len(limits.challenges) >= limits.overall
	limits.lock.Unlock()
	if full || !limits.mayAgain(limits.challengesFor, account, limits.perMinute) {
		return false
	}
	limits.lock.Lock()
	limits.challenges = append(limits.challenges, now)
	limits.lock.Unlock()
	return true
}

// MayTalk counts a message from account, and says whether it is within
// its messages a minute.
func (limits *Limits) MayTalk(account string) bool {
	return limits.mayAgain(limits.messagesFor, account, limits.messages)
}

// Forget drops what is counted for account, as they were removed.
func (limits *Limits) Forget(account string) {
	limits.lock.Lock()
	defer limits.lock.Unlock()
	delete(limits.challengesFor, account)
	delete(limits.messagesFor, account)
}

// mayAgain counts one more for account in counted, and says whether it
// is within most a minute.
func (limits *Limits) mayAgain(counted map[string][]time.Time, account string, most int) bool {
	limits.lock.Lock()
	defer limits.lock.Unlock()
	var now time.Time = limits.clock()
	var recent []time.Time = within(counted[account], now.Add(-time.Minute))
	if len(recent) >= most {
		counted[account] = recent
		return false
	}
	counted[account] = append(recent, now)
	forgetIdle(counted, now)
	return true
}

// forgetIdle drops the accounts with nothing counted in the last minute,
// so the map holds only those asking now.
func forgetIdle(counted map[string][]time.Time, now time.Time) {
	var account string
	var times []time.Time
	for account, times = range counted {
		if len(within(times, now.Add(-time.Minute))) == 0 {
			delete(counted, account)
		}
	}
}

// TakePass takes one of the hourly cap's places for a new person, in
// one step, so answers checked at once never take more than the cap: the
// place, and whether there was one. A place whose answer let its person
// in is kept for the hour; one that let no one in is given back with
// GiveBackPass.
func (limits *Limits) TakePass() (Place, bool) {
	limits.lock.Lock()
	defer limits.lock.Unlock()
	var now time.Time = limits.clock()
	var kept []Place
	var each Place
	for _, each = range limits.passes {
		if each.at.After(now.Add(-time.Hour)) {
			kept = append(kept, each)
		}
	}
	limits.passes = kept
	if len(limits.passes) >= limits.hourlyPasses {
		return Place{}, false
	}
	limits.placesTaken++
	var place Place = Place{at: now, number: limits.placesTaken}
	limits.passes = append(limits.passes, place)
	return place, true
}

// GiveBackPass gives back place, as TakePass took it: its answer let no
// one in.
func (limits *Limits) GiveBackPass(place Place) {
	limits.lock.Lock()
	defer limits.lock.Unlock()
	var kept []Place
	var each Place
	for _, each = range limits.passes {
		if each != place {
			kept = append(kept, each)
		}
	}
	limits.passes = kept
}
