// Tests of reading a profile's allowance, on the get_usage answers
// recorded in testdata and a fake launcher
// (BotDevTeam's docs/subscription-allowance-widget-design.md, criteria 3, 4, 8 and 9).

package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// recordedAnswer is a get_usage answer recorded in testdata.
func recordedAnswer(test *testing.T, name string) map[string]any {
	test.Helper()
	var content []byte
	var err error
	content, err = os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		test.Fatalf("reading %s: %v", name, err)
	}
	var answer map[string]any
	err = json.Unmarshal(content, &answer)
	if err != nil {
		test.Fatalf("decoding %s: %v", name, err)
	}
	return answer
}

// encoded is value as JSON.
func encoded(test *testing.T, value any) json.RawMessage {
	test.Helper()
	var content []byte
	var err error
	content, err = json.Marshal(value)
	if err != nil {
		test.Fatalf("encoding: %v", err)
	}
	return content
}

// fakeUsageLauncher writes a launcher into a new folder that records its
// arguments, environment and standard input there, then runs answering,
// shell lines writing its output; it returns the launcher and the folder.
func fakeUsageLauncher(test *testing.T, answering string) (string, string) {
	test.Helper()
	var folder string = test.TempDir()
	var launcher string = filepath.Join(folder, "claude-fake")
	var err error = os.WriteFile(launcher, []byte(usageLauncherScript(answering)), 0o700)
	if err != nil {
		test.Fatalf("writing the launcher: %v", err)
	}
	return launcher, folder
}

// usageLauncherScript is the fake launcher's script, answering with
// answering's shell lines.
func usageLauncherScript(answering string) string {
	return "#!/bin/sh\nprintf '%s\\n' \"$@\" > arguments\nenv > environment\n" +
		"IFS= read -r line\nprintf '%s\\n' \"$line\" > input\n" + answering + "\ncat >> input\n"
}

// answerWith is a launcher's shell line answering get_usage with
// response, a get_usage answer, or refusing it when subtype is error.
func answerWith(test *testing.T, folder string, subtype string, response any) string {
	test.Helper()
	var line json.RawMessage = encoded(test, map[string]any{"type": "control_response",
		"response": map[string]any{"subtype": subtype, "request_id": "devteam-1", "error": "refused", "response": response}})
	var err error = os.WriteFile(filepath.Join(folder, "answer"), append(line, '\n'), 0o600)
	if err != nil {
		test.Fatalf("writing the answer: %v", err)
	}
	return "cat answer"
}

// TestAllowanceIsReadFromTheRecordedAnswer checks allowance is read from
// the recorded answer.
func TestAllowanceIsReadFromTheRecordedAnswer(test *testing.T) {
	var usage agent.Usage
	var err error
	usage, err = parseAllowance(encoded(test, recordedAnswer(test, "get_usage_subscription.json")))
	if err != nil {
		test.Fatalf("parseAllowance: %v", err)
	}
	var resets func(text string) time.Time = func(text string) time.Time {
		var parsed time.Time
		parsed, _ = time.Parse(time.RFC3339Nano, text)
		return parsed
	}
	var wanted agent.Usage = agent.Usage{Plan: "max", Limits: []agent.UsageLimit{
		{Kind: "session", Window: 5 * time.Hour, Percent: 36, ResetsAt: resets("2026-12-07T17:19:59.795307+00:00")},
		{Kind: "weekly_all", Window: 7 * 24 * time.Hour, Percent: 43, ResetsAt: resets("2026-12-10T03:59:59.795331+00:00")},
		{Kind: "weekly_scoped", Model: "Fable", Window: 7 * 24 * time.Hour, Percent: 0,
			ResetsAt: resets("2026-12-10T03:59:59.795489+00:00")},
	}}
	var sameLimit func(first agent.UsageLimit, second agent.UsageLimit) bool = func(first agent.UsageLimit, second agent.UsageLimit) bool {
		return first.Kind == second.Kind && first.Model == second.Model && first.Window == second.Window && first.Percent == second.Percent && first.ResetsAt.Equal(second.ResetsAt)
	}
	if usage.Plan != wanted.Plan || !slices.EqualFunc(usage.Limits, wanted.Limits, sameLimit) {
		test.Errorf("read %+v, want %+v", usage, wanted)
	}
}

// TestAllowanceFallsBackToTheNamedFields checks allowance falls back to the
// named fields.
func TestAllowanceFallsBackToTheNamedFields(test *testing.T) {
	var answer map[string]any = recordedAnswer(test, "get_usage_subscription.json")
	delete(answer["rate_limits"].(map[string]any), "limits")
	var usage agent.Usage
	var err error
	usage, err = parseAllowance(encoded(test, answer))
	if err != nil {
		test.Fatalf("parseAllowance: %v", err)
	}
	if len(usage.Limits) != 2 || usage.Limits[0].Kind != "session" || usage.Limits[0].Percent != 36 ||
		usage.Limits[1].Kind != "weekly_all" || usage.Limits[1].Percent != 43 || usage.Limits[1].ResetsAt.IsZero() {
		test.Errorf("read %+v, want the session at 36%% and the week at 43%%", usage.Limits)
	}
}

// TestAnUnknownKindIsKeptUnderItsName checks an unknown kind is kept under
// its name.
func TestAnUnknownKindIsKeptUnderItsName(test *testing.T) {
	var answer map[string]any = recordedAnswer(test, "get_usage_subscription.json")
	var rateLimits map[string]any = answer["rate_limits"].(map[string]any)
	rateLimits["limits"] = append(rateLimits["limits"].([]any), map[string]any{"kind": "monthly", "percent": 12.6})
	var usage agent.Usage
	var err error
	usage, err = parseAllowance(encoded(test, answer))
	if err != nil {
		test.Fatalf("parseAllowance: %v", err)
	}
	if len(usage.Limits) != 4 || usage.Limits[3].Kind != "monthly" || usage.Limits[3].Percent != 13 {
		test.Errorf("read %+v, want monthly at 13%% last", usage.Limits)
	}
}

// TestParseAllowanceKeepsOnlyPlanAndRows checks parse allowance keeps only
// plan and rows.
func TestParseAllowanceKeepsOnlyPlanAndRows(test *testing.T) {
	var answer map[string]any = recordedAnswer(test, "get_usage_subscription.json")
	answer["email"] = "someone@example.com"
	answer["session"].(map[string]any)["total_cost_usd"] = 987.65
	answer["extra_usage"] = map[string]any{"credits": 4321, "spent_usd": 55.5}
	answer["behaviors"] = map[string]any{"requests": 7777, "recommendation": "use-less-Fable-now"}
	answer["usage_breakdown"] = map[string]any{"claude_code": 0.8642}
	var usage agent.Usage
	var err error
	usage, err = parseAllowance(encoded(test, answer))
	if err != nil {
		test.Fatalf("parseAllowance: %v", err)
	}
	var kept string = fmt.Sprintf("%+v %s", usage, encoded(test, usage))
	var value string
	for _, value = range []string{"someone@example.com", "987.65", "4321", "55.5", "7777", "use-less-Fable-now", "0.8642", "8642"} {
		if strings.Contains(kept, value) {
			test.Errorf("the reading holds %q: %s", value, kept)
		}
	}
}

// TestReadUsageSendsOnlyGetUsage checks read usage sends only get usage.
func TestReadUsageSendsOnlyGetUsage(test *testing.T) {
	var launcher, folder string
	launcher, folder = fakeUsageLauncher(test, "")
	rewriteAnswering(test, launcher, answerWith(test, folder, "success", recordedAnswer(test, "get_usage_subscription.json")))
	test.Setenv(secretKeyVariable, "sk-from-devteams-environment")
	var usage agent.Usage
	var err error
	usage, err = ReadUsage(context.Background(), nil, launcher, folder)
	if err != nil {
		test.Fatalf("ReadUsage: %v", err)
	}
	if usage.Plan != "max" || len(usage.Limits) != 3 {
		test.Errorf("read %+v, want the max plan's three limits", usage)
	}
	var input []byte
	input, err = os.ReadFile(filepath.Join(folder, "input"))
	if err != nil {
		test.Fatalf("reading what the launcher was sent: %v", err)
	}
	var lines [][]byte = bytes.Split(bytes.TrimSpace(input), []byte("\n"))
	if len(lines) != 1 {
		test.Fatalf("the launcher was sent %d lines, want only get_usage: %s", len(lines), input)
	}
	var sent struct {
		Type    string `json:"type"`
		Request struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	err = json.Unmarshal(lines[0], &sent)
	if err != nil || sent.Type != "control_request" || sent.Request.Subtype != "get_usage" {
		test.Errorf("the launcher was sent %s, want the get_usage control request", lines[0])
	}
	var arguments []byte
	arguments, err = os.ReadFile(filepath.Join(folder, "arguments"))
	if err != nil {
		test.Fatalf("reading the launcher's arguments: %v", err)
	}
	var launched []string = strings.Split(strings.TrimSuffix(string(arguments), "\n"), "\n")
	if !containsInOrder(launched, "--tools", "", "--strict-mcp-config", "--setting-sources", "") {
		test.Errorf("the launcher got %q, want a locked-down session", launched)
	}
	var environment []byte
	environment, err = os.ReadFile(filepath.Join(folder, "environment"))
	if err != nil {
		test.Fatalf("reading the launcher's environment: %v", err)
	}
	if strings.Contains(string(environment), secretKeyVariable+"=") {
		test.Errorf("the read was given an API key")
	}
}

// rewriteAnswering writes launcher again with answering as its answer.
func rewriteAnswering(test *testing.T, launcher string, answering string) {
	test.Helper()
	var err error = os.WriteFile(launcher, []byte(usageLauncherScript(answering)), 0o700)
	if err != nil {
		test.Fatalf("writing the launcher: %v", err)
	}
}

// usageCase is one way reading the allowance can go: what the stand-in
// launcher answers, or the launcher named, and what is wanted of it.
type usageCase struct {
	name      string
	answering func(test *testing.T, folder string) string
	launcher  string
	wanted    error
	noLimits  bool
}

// TestAllowanceReadErrors checks allowance read errors.
func TestAllowanceReadErrors(test *testing.T) {
	var shortened time.Duration = readUsageTimeout
	readUsageTimeout = 300 * time.Millisecond
	var restoreTimeout func() = func() { readUsageTimeout = shortened }
	test.Cleanup(restoreTimeout)
	var noSubscription func(test *testing.T, folder string) string = func(test *testing.T, folder string) string {
		return answerWith(test, folder, "success", recordedAnswer(test, "get_usage_no_subscription.json"))
	}
	var silent func(test *testing.T, folder string) string = func(test *testing.T, folder string) string { return "" }
	var exiting func(test *testing.T, folder string) string = func(test *testing.T, folder string) string { return "exit 3" }
	var refusing func(test *testing.T, folder string) string = func(test *testing.T, folder string) string {
		return answerWith(test, folder, "error", nil)
	}
	var cases []usageCase = []usageCase{
		{name: "no subscription", noLimits: true, answering: noSubscription},
		{name: "no answer in time", wanted: agent.ErrNoAnswer, answering: silent},
		{name: "launcher missing by path", wanted: agent.ErrLauncherMissing, launcher: "/nonexistent/claude-gone"},
		{name: "launcher missing by name", wanted: agent.ErrLauncherMissing, launcher: "claude-not-on-this-machine-164"},
		{name: "exits without an answer", answering: exiting},
		{name: "refused", answering: refusing},
	}
	var testCase usageCase
	for _, testCase = range cases {
		var run func(test *testing.T) = func(test *testing.T) {
			var launcher, folder string
			launcher, folder = fakeUsageLauncher(test, "")
			if testCase.launcher != "" {
				launcher = testCase.launcher
			} else {
				rewriteAnswering(test, launcher, testCase.answering(test, folder))
			}
			var usage agent.Usage
			var err error
			usage, err = ReadUsage(context.Background(), nil, launcher, folder)
			if testCase.noLimits {
				if err != nil || len(usage.Limits) != 0 {
					test.Errorf("read %+v, %v, want no limits and no error", usage, err)
				}
				return
			}
			if err == nil {
				test.Fatalf("read %+v, want an error", usage)
			}
			if testCase.wanted != nil && !errors.Is(err, testCase.wanted) {
				test.Errorf("the error is %v, want %v", err, testCase.wanted)
			}
			if testCase.wanted == nil && (errors.Is(err, agent.ErrNoAnswer) || errors.Is(err, agent.ErrLauncherMissing)) {
				test.Errorf("the error is %v, want neither a timeout nor a missing launcher", err)
			}
		}
		test.Run(testCase.name, run)
	}
}
