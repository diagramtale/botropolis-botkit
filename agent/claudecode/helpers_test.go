// Helpers shared by this package's tests.

package claudecode

import "github.com/diagramtale/botropolis-botkit/agent"

// agentRequest is a session request with only what the arguments depend on.
func agentRequest(continuing bool, instructions string) agent.SessionRequest {
	return agent.SessionRequest{Launcher: "claude-cobble", Continue: continuing, Instructions: instructions}
}

// containsInOrder reports whether wanted appears in collected as a run of
// adjacent elements.
func containsInOrder(collected []string, wanted ...string) bool {
	var start int
	for start = 0; start+len(wanted) <= len(collected); start++ {
		var matched bool = true
		var offset int
		var element string
		for offset, element = range wanted {
			if collected[start+offset] != element {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
