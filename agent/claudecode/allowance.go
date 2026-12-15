// Reading a subscription's allowance for a usage widget: one
// get_usage control request on a locked-down session of a profile's
// launcher, and the limits /status draws from its answer
// (BotDevTeam's docs/subscription-allowance-widget-design.md).

package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// readUsageTimeout is how long a read waits for get_usage's answer. A
// variable only so the package's tests can shorten it.
var readUsageTimeout time.Duration = controlTimeout

// ReadUsage reads how much of its plan launcher's account has spent: it
// starts a locked-down session in folder, with no API key, sends it only
// get_usage, and stops it. A launcher that is not on this machine is
// agent.ErrLauncherMissing; no answer in time, agent.ErrNoAnswer. An
// answer with no limits, as on an API key or signed out, has none.
func ReadUsage(callContext context.Context, launchers agent.Launchers, launcher string, folder string) (agent.Usage, error) {
	var err error = os.MkdirAll(folder, 0o700)
	if err != nil {
		return agent.Usage{}, fmt.Errorf("claude: the allowance folder: %w", err)
	}
	var session *ClaudeSession
	launchers = agent.LaunchersOr(launchers)
	session, err = startSession(agent.SessionRequest{Launcher: launcher, WorkingFolder: folder, LockedDown: true}, "",
		LauncherPlugins{Launchers: launchers}, launchers)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return agent.Usage{}, fmt.Errorf("claude: %s: %w", launcher, agent.ErrLauncherMissing)
		}
		return agent.Usage{}, err
	}
	defer session.Stop()
	var answer controlResponse
	answer, err = session.controlWithin(callContext, map[string]any{"subtype": "get_usage"}, readUsageTimeout)
	if err != nil {
		return agent.Usage{}, err
	}
	return parseAllowance(answer.Response)
}

// allowanceWindows are the lengths of the limits the widget knows.
var allowanceWindows map[string]time.Duration = map[string]time.Duration{
	"session": 5 * time.Hour, "weekly_all": 7 * 24 * time.Hour, "weekly_scoped": 7 * 24 * time.Hour,
}

// parseAllowance reads get_usage's answer as /status draws it: the plan,
// and each entry of rate_limits.limits in its order; with no such list,
// five_hour and seven_day as the session and weekly limits. Nothing else
// of the answer is kept.
func parseAllowance(response json.RawMessage) (agent.Usage, error) {
	type namedLimit struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    string   `json:"resets_at"`
	}
	type listedLimit struct {
		Kind     string   `json:"kind"`
		Percent  *float64 `json:"percent"`
		ResetsAt string   `json:"resets_at"`
		Scope    *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	}
	type windowLimit struct {
		kind  string
		limit *namedLimit
	}
	var reported struct {
		SubscriptionType *string `json:"subscription_type"`
		RateLimits       *struct {
			FiveHour *namedLimit   `json:"five_hour"`
			SevenDay *namedLimit   `json:"seven_day"`
			Limits   []listedLimit `json:"limits"`
		} `json:"rate_limits"`
	}
	var err error = json.Unmarshal(response, &reported)
	if err != nil {
		return agent.Usage{}, fmt.Errorf("claude: reading get_usage's answer: %w", err)
	}
	var usage agent.Usage
	if reported.SubscriptionType != nil {
		usage.Plan = *reported.SubscriptionType
	}
	if reported.RateLimits == nil {
		return usage, nil
	}
	var resetTime func(text string) time.Time = func(text string) time.Time {
		var parsed time.Time
		parsed, _ = time.Parse(time.RFC3339Nano, text)
		return parsed
	}
	var entry struct {
		Kind     string   `json:"kind"`
		Percent  *float64 `json:"percent"`
		ResetsAt string   `json:"resets_at"`
		Scope    *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	}
	for _, entry = range reported.RateLimits.Limits {
		if entry.Percent == nil || entry.Kind == "" {
			continue
		}
		var limit agent.UsageLimit = agent.UsageLimit{Kind: entry.Kind, Window: allowanceWindows[entry.Kind],
			Percent: int(math.Round(*entry.Percent)), ResetsAt: resetTime(entry.ResetsAt)}
		if entry.Scope != nil && entry.Scope.Model != nil {
			limit.Model = entry.Scope.Model.DisplayName
		}
		usage.Limits = append(usage.Limits, limit)
	}
	if len(usage.Limits) > 0 {
		return usage, nil
	}
	var named []windowLimit = []windowLimit{{"session", reported.RateLimits.FiveHour}, {"weekly_all", reported.RateLimits.SevenDay}}
	var window windowLimit
	for _, window = range named {
		if window.limit == nil || window.limit.Utilization == nil {
			continue
		}
		usage.Limits = append(usage.Limits, agent.UsageLimit{Kind: window.kind, Window: allowanceWindows[window.kind],
			Percent: int(math.Round(*window.limit.Utilization)), ResetsAt: resetTime(window.limit.ResetsAt)})
	}
	return usage, nil
}
