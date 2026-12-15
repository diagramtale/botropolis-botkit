// Which turn Claude Code ran by itself takes up which background task's
// report, so each report belongs to one turn and goes where its work began.

package claudecode

import (
	"slices"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// taskReport is a background task's report that came while no question
// waited, with the origin of the turn that started the task.
type taskReport struct {
	origin string
	task   agent.BackgroundTask
	// wakes is true for a report that came while no turn ran, for which
	// Claude Code certainly runs a turn of its own; false for one that came
	// during a turn Claude Code ran by itself, which may be folded into it.
	wakes bool
}

// wakesATurn reports whether the report certainly wakes a turn of its own.
func (report taskReport) wakesATurn() bool {
	return report.wakes
}

// claimReports takes from unclaimed the reports a turn Claude Code ran by
// itself answers, returning its origin, the reports left, and the tasks it
// takes up. The turn is the oldest waking report's, or, with none, the
// oldest report's that came during an earlier such turn and was not folded
// into it; it also takes up every report of its origin that may have been
// folded into it. Reports of other origins are left for turns of their own.
func claimReports(unclaimed []taskReport) (string, []taskReport, []agent.BackgroundTask) {
	if len(unclaimed) == 0 {
		return "", nil, nil
	}
	var chosen int = slices.IndexFunc(unclaimed, taskReport.wakesATurn)
	if chosen < 0 {
		chosen = 0
	}
	var origin string = unclaimed[chosen].origin
	var left []taskReport
	var claimed []agent.BackgroundTask
	var index int
	var report taskReport
	for index, report = range unclaimed {
		if index == chosen || (report.origin == origin && !report.wakes) {
			claimed = append(claimed, report.task)
			continue
		}
		left = append(left, report)
	}
	return origin, left, claimed
}
