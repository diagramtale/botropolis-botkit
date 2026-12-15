// Tests of noticing the plan's usage limit stopping a turn, on the
// rate_limit_event frames Claude Code 2.1.331 writes
// (BotDevTeam's docs/usage-limit-design.md).

package claudecode

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// A rejected rate_limit_event makes the turn end limited until its reset;
// an allowed or warning one does not.
func TestARejectedRateLimitEventEndsTheTurnLimitedUntilItsReset(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	session.askWaiting = true
	session.askOrigin = "person"
	session.readFrames(strings.NewReader(
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1795600000,"rateLimitType":"five_hour"}}` + "\n" +
			`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795640400,"rateLimitType":"five_hour"}}` + "\n" +
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"5-hour limit reached"}` + "\n"))
	var turn agent.Turn = <-session.turnEnded
	if !turn.Failed || !turn.LimitedUntil.Equal(time.Unix(1795640400, 0)) {
		test.Errorf("the turn is failed %v, limited until %v; want it failed, limited until the rejected event's reset",
			turn.Failed, turn.LimitedUntil)
	}
	session.askWaiting = true
	session.readFrames(strings.NewReader(
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1795640400,"rateLimitType":"seven_day"}}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"done"}` + "\n"))
	turn = <-session.turnEnded
	if !turn.LimitedUntil.IsZero() {
		test.Errorf("a turn with only an allowed event is limited until %v; want not limited", turn.LimitedUntil)
	}
}

// TestATurnsEndIsStampedAsItsResultIsRead checks a turns end is stamped as
// its result is read.
func TestATurnsEndIsStampedAsItsResultIsRead(test *testing.T) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	var handed chan agent.Turn = make(chan agent.Turn, 20)
	var hand func(origin string, turn agent.Turn) = func(origin string, turn agent.Turn) { handed <- turn }
	session.onUnaskedTurn = hand
	// Each stamp is the next tick, and must be taken under the session's
	// lock, as the reader handles the result: one taken where the turn is
	// handed over, off the lock, finds the lock free.
	var ticks int64
	var offTheLock int
	var tick func() time.Time = func() time.Time {
		if session.stateMutex.TryLock() {
			offTheLock++
			session.stateMutex.Unlock()
		}
		ticks++
		return time.Unix(0, ticks)
	}
	session.now = tick
	var lines strings.Builder
	for range 10 {
		lines.WriteString(`{"type":"result","subtype":"success","is_error":false,"result":"by itself"}` + "\n")
	}
	session.readFrames(strings.NewReader(lines.String()))
	session.askWaiting = true
	session.askOrigin = "person"
	session.readFrames(strings.NewReader(`{"type":"result","subtype":"success","is_error":false,"result":"asked"}` + "\n"))
	var asked agent.Turn = <-session.turnEnded
	var stamps []int64
	for range 10 {
		var turn agent.Turn = <-handed
		stamps = append(stamps, turn.EndedAt.UnixNano())
	}
	slices.Sort(stamps)
	if offTheLock != 0 {
		test.Errorf("%d turn ends were stamped off the session's lock; want each as its result is read", offTheLock)
	}
	if !slices.Equal(stamps, []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}) || asked.EndedAt.UnixNano() != 11 {
		test.Errorf("the turns by itself were stamped %v and the asked one %d; want 1 to 10, then 11, in the order read",
			stamps, asked.EndedAt.UnixNano())
	}
}
