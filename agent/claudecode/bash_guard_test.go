// Tests that a session with a Bash guard is launched with it as a
// PreToolUse hook on Bash, beside lean's settings in one --settings, that
// the hook's command runs the guard as given, and that a locked-down or
// Codex session gets none (BotDevTeam's docs/github-watches-design.md §3).

package claudecode

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// guardCommandOf is the command of settings' one PreToolUse hook on Bash,
// failing the test when settings hold anything else.
func guardCommandOf(test *testing.T, settings map[string]any) string {
	test.Helper()
	var hooks map[string]any
	hooks, _ = settings["hooks"].(map[string]any)
	var preToolUse []any
	preToolUse, _ = hooks["PreToolUse"].([]any)
	if len(preToolUse) != 1 {
		test.Fatalf("hooks = %v, want one PreToolUse entry", settings["hooks"])
	}
	var entry map[string]any
	entry, _ = preToolUse[0].(map[string]any)
	var commands []any
	commands, _ = entry["hooks"].([]any)
	if entry["matcher"] != "Bash" || len(commands) != 1 {
		test.Fatalf("PreToolUse = %v, want one hook on Bash", preToolUse)
	}
	var command map[string]any
	command, _ = commands[0].(map[string]any)
	if command["type"] != "command" {
		test.Fatalf("the hook is %v, want a command", command)
	}
	var text string
	text, _ = command["command"].(string)
	return text
}

// TestABashGuardIsTheSessionsPreToolUseHookBesideLeansSettings checks a
// Bash guard is the sessions pre tool use hook beside leans settings.
func TestABashGuardIsTheSessionsPreToolUseHookBesideLeansSettings(test *testing.T) {
	var lean bool
	for _, lean = range []bool{true, false} {
		var request agent.SessionRequest = agentRequest(true, "You are a bot.")
		request.Lean = lean
		request.BashGuard = []string{"/opt/devteam/devteam", "hook", "bash-guard"}
		var collected []string
		collected, _ = launchLean(test, request, "launcher", []string{"figma@claude-plugins-official"}, nil)
		var count int
		var argument string
		for _, argument = range collected {
			if argument == "--settings" {
				count++
			}
		}
		if count != 1 {
			test.Fatalf("lean %v: arguments %q, want --settings once", lean, collected)
		}
		var settings map[string]any = settingsOf(test, collected)
		var got string
		if got = guardCommandOf(test, settings); got != "'/opt/devteam/devteam' 'hook' 'bash-guard'" {
			test.Errorf("lean %v: the hook's command = %q", lean, got)
		}
		var has bool
		if _, has = settings["enabledPlugins"]; has != lean {
			test.Errorf("lean %v: settings %v, want lean's only when lean", lean, settings)
		}
	}
}

// TestTheHooksCommandRunsTheGuardAsGivenThroughAShell checks the hooks
// command runs the guard as given through a shell.
func TestTheHooksCommandRunsTheGuardAsGivenThroughAShell(test *testing.T) {
	var folder string = filepath.Join(test.TempDir(), "dev team's")
	var err error
	if err = os.MkdirAll(folder, 0o700); err != nil {
		test.Fatal(err)
	}
	var guard string = filepath.Join(folder, "devteam")
	if err = os.WriteFile(guard, []byte("#!/bin/sh\nprintf '%s|' \"$@\"\n"), 0o700); err != nil {
		test.Fatal(err)
	}
	var command string = guardCommandOf(test, map[string]any{"hooks": jsonRoundTrip(test, bashGuardHooks([]string{guard, "hook", "bash-guard"}))})
	var output []byte
	output, err = exec.Command("sh", "-c", command).Output()
	if err != nil {
		test.Fatalf("running the hook's command %q: %v", command, err)
	}
	if string(output) != "hook|bash-guard|" {
		test.Errorf("the guard was run with %q, want hook and bash-guard", output)
	}
}

// TestALockedDownOrCodexSessionHasNoBashGuard checks a locked down or Codex
// session has no Bash guard.
func TestALockedDownOrCodexSessionHasNoBashGuard(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "Read your usage.")
	request.BashGuard = []string{"/opt/devteam/devteam", "hook", "bash-guard"}
	request.LockedDown = true
	var collected []string
	collected, _ = launchLean(test, request, "launcher", nil, nil)
	if slices.Contains(collected, "--settings") {
		test.Errorf("a locked-down session got --settings: %q", collected)
	}
	request.LockedDown = false
	collected, _ = launchLean(test, request, "codex-cobble", nil, nil)
	if strings.Contains(strings.Join(collected, " "), "bash-guard") {
		test.Errorf("a Codex session got the Bash guard: %q", collected)
	}
}

// jsonRoundTrip is value encoded and decoded again, as --settings gives it
// to Claude Code.
func jsonRoundTrip(test *testing.T, value any) any {
	test.Helper()
	var encoded []byte
	var err error
	encoded, err = json.Marshal(value)
	if err != nil {
		test.Fatal(err)
	}
	var decoded any
	err = json.Unmarshal(encoded, &decoded)
	if err != nil {
		test.Fatal(err)
	}
	return decoded
}
