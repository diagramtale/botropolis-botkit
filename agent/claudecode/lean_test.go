// Tests that a lean session (BotDevTeam's docs/token-efficiency-design.md §B) is launched
// with only the MCP servers devteam names, its profile's plugins, own
// CLAUDE.md and rules and auto memory turned off, and nothing else of its
// profile changed; and that a locked-down session stays as it was.

package claudecode

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// fakePlugins answers EnabledPlugins with plugins and err, counting calls.
type fakePlugins struct {
	plugins []string
	err     error
	calls   *int
}

// EnabledPlugins counts the call and answers what the fake was given.
func (fake fakePlugins) EnabledPlugins(launcher string, folder string, environment []string) ([]string, error) {
	*fake.calls++
	return fake.plugins, fake.err
}

// launchLean starts request with a launcher, named launcherName, that
// records its arguments, its plugins listed as plugins and err, and
// returns the arguments and how many times the plugins were listed.
func launchLean(test *testing.T, request agent.SessionRequest, launcherName string, plugins []string,
	err error) ([]string, int) {
	test.Helper()
	var folder string = test.TempDir()
	var launcherPath string = filepath.Join(folder, launcherName)
	var script string = "#!/bin/sh\nprintf '%s\\n' \"$@\" > launched-arguments\n"
	var writeError error
	if writeError = os.WriteFile(launcherPath, []byte(script), 0o700); writeError != nil {
		test.Fatalf("writing the launcher: %v", writeError)
	}
	var calls int
	request.Launcher = launcherPath
	request.WorkingFolder = folder
	var session *ClaudeSession
	var startError error
	session, startError = startSession(request, "", fakePlugins{plugins: plugins, err: err, calls: &calls}, agent.PlainLaunchers{})
	if startError != nil {
		test.Fatalf("startSession: %v", startError)
	}
	session.Stop()
	var launched []byte
	var readError error
	launched, readError = os.ReadFile(filepath.Join(folder, "launched-arguments"))
	if readError != nil {
		test.Fatalf("reading the launched arguments: %v", readError)
	}
	return strings.Split(strings.TrimSuffix(string(launched), "\n"), "\n"), calls
}

// settingsOf returns the --settings a launch was given, decoded; nil when none.
func settingsOf(test *testing.T, collected []string) map[string]any {
	test.Helper()
	var index int = slices.Index(collected, "--settings")
	if index < 0 || index+1 >= len(collected) {
		return nil
	}
	var settings map[string]any
	var err error
	if err = json.Unmarshal([]byte(collected[index+1]), &settings); err != nil {
		test.Fatalf("--settings %q is not JSON: %v", collected[index+1], err)
	}
	return settings
}

// TestALeanSessionTurnsOffItsProfilesPluginsRulesAndMemoryButNotItsMCPServers
// checks a lean session turns off its profiles plugins rules and memory but
// not its MCP servers.
func TestALeanSessionTurnsOffItsProfilesPluginsRulesAndMemoryButNotItsMCPServers(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "You are a bot.")
	request.Lean = true
	request.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/bin/devteam", Arguments: []string{"mcp"}}
	var collected []string
	var calls int
	collected, calls = launchLean(test, request, "launcher", []string{"agent-skills@addy-agent-skills", "figma@claude-plugins-official"},
		nil)
	if calls != 1 {
		test.Errorf("the plugins were listed %d times, want once", calls)
	}
	if slices.Contains(collected, "--strict-mcp-config") {
		test.Errorf("arguments %q have --strict-mcp-config: a lean session not StrictMCP loads every MCP server", collected)
	}
	if slices.Contains(collected, "--setting-sources") {
		test.Errorf("arguments %q drop setting sources: the profile's hooks and environment must stay", collected)
	}
	var settings map[string]any = settingsOf(test, collected)
	if settings == nil {
		test.Fatalf("arguments %q have no --settings", collected)
	}
	var wantedPlugins map[string]any = map[string]any{"agent-skills@addy-agent-skills": false, "figma@claude-plugins-official": false}
	var got map[string]any
	if got, _ = settings["enabledPlugins"].(map[string]any); !mapsEqual(got, wantedPlugins) {
		test.Errorf("enabledPlugins = %v, want %v", settings["enabledPlugins"], wantedPlugins)
	}
	if settings["autoMemoryEnabled"] != false {
		test.Errorf("autoMemoryEnabled = %v, want false", settings["autoMemoryEnabled"])
	}
	var home string
	home, _ = os.UserHomeDir()
	var excludes []any
	excludes, _ = settings["claudeMdExcludes"].([]any)
	if len(excludes) != 1 || excludes[0] != filepath.Join(home, ".claude*")+"/**" {
		test.Errorf("claudeMdExcludes = %v, want the profile folders under %s", settings["claudeMdExcludes"], home)
	}
}

// TestALeanSessionWhosePluginsCannotBeListedStillStartsLean checks a lean
// session whose plugins cannot be listed still starts lean.
func TestALeanSessionWhosePluginsCannotBeListedStillStartsLean(test *testing.T) {
	var request agent.SessionRequest = agentRequest(false, "You are a bot.")
	request.Lean = true
	var warnings []string
	var noteWarning func(string) = func(warning string) { warnings = append(warnings, warning) }
	request.OnWarning = noteWarning
	var collected []string
	collected, _ = launchLean(test, request, "launcher", nil, errors.New("no such command"))
	if len(warnings) != 1 || !strings.Contains(warnings[0], "plugins still on") || !strings.Contains(warnings[0], "no such command") {
		test.Errorf("warnings = %q, want one saying the plugins stay on, and why", warnings)
	}
	var settings map[string]any = settingsOf(test, collected)
	if settings == nil || settings["autoMemoryEnabled"] != false {
		test.Errorf("settings = %v, want auto memory off still", settings)
	}
	var got map[string]any
	if got, _ = settings["enabledPlugins"].(map[string]any); len(got) != 0 {
		test.Errorf("enabledPlugins = %v, want none turned off", got)
	}
}

// TestALeanSessionLoadsTheMCPServersConfiguredForBotsBesideItsToolServer
// checks a lean session loads the MCP servers configured for bots beside
// its tool server.
func TestALeanSessionLoadsTheMCPServersConfiguredForBotsBesideItsToolServer(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "You are a bot.")
	request.Lean = true
	request.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/bin/devteam", Arguments: []string{"mcp"}}
	request.MCPServers = map[string]map[string]any{"diagramtale": {"type": "http", "url": "https://example.test/mcp"}}
	var collected []string
	collected, _ = launchLean(test, request, "launcher", nil, nil)
	var index int = slices.Index(collected, "--mcp-config")
	if index < 0 {
		test.Fatalf("arguments %q have no --mcp-config", collected)
	}
	var wanted string = `{"mcpServers":{"devteam":{"args":["mcp"],"command":"/bin/devteam"},"diagramtale":{"type":"http","url":"https://example.test/mcp"}}}`
	if collected[index+1] != wanted {
		test.Errorf("--mcp-config = %s, want %s", collected[index+1], wanted)
	}
}

// TestALockedDownSessionIsNeverLeanNorGivenFurtherMCPServers checks a
// locked down session is never lean nor given further MCP servers.
func TestALockedDownSessionIsNeverLeanNorGivenFurtherMCPServers(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "Read your usage.")
	request.LockedDown = true
	request.Lean = true
	request.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/bin/devteam", Arguments: []string{"mcp"}}
	request.MCPServers = map[string]map[string]any{"diagramtale": {"type": "http", "url": "https://example.test/mcp"}}
	var collected []string
	var calls int
	collected, calls = launchLean(test, request, "launcher", nil, nil)
	if calls != 0 {
		test.Errorf("a locked-down session's plugins were listed %d times", calls)
	}
	if slices.Contains(collected, "--settings") {
		test.Errorf("a locked-down session got --settings: %q", collected)
	}
	if strings.Contains(strings.Join(collected, " "), "diagramtale") {
		test.Errorf("a locked-down session got a further MCP server: %q", collected)
	}
}

// TestASessionNotLeanKeepsItsProfileWholeAndLoadsNoFurtherMCPServers checks
// a session not lean keeps its profile whole and loads no further MCP
// servers.
func TestASessionNotLeanKeepsItsProfileWholeAndLoadsNoFurtherMCPServers(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "You are Kai.")
	request.MCPServers = map[string]map[string]any{"diagramtale": {"type": "http", "url": "https://example.test/mcp"}}
	var collected []string
	var calls int
	collected, calls = launchLean(test, request, "launcher", []string{"figma@claude-plugins-official"}, nil)
	if calls != 0 || slices.Contains(collected, "--settings") || slices.Contains(collected, "--strict-mcp-config") {
		test.Errorf("a session not lean was launched with %q, its plugins listed %d times", collected, calls)
	}
	if strings.Contains(strings.Join(collected, " "), "diagramtale") {
		test.Errorf("a session not lean got a further MCP server: %q", collected)
	}
}

// TestACodexSessionIsNeverLean checks a Codex session is never lean.
func TestACodexSessionIsNeverLean(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "You are a bot.")
	request.Lean = true
	request.MCPServers = map[string]map[string]any{"diagramtale": {"type": "http", "url": "https://example.test/mcp"}}
	var collected []string
	var calls int
	collected, calls = launchLean(test, request, "codex", nil, nil)
	if calls != 0 || slices.Contains(collected, "--settings") || slices.Contains(collected, "--strict-mcp-config") {
		test.Errorf("a Codex session was launched lean: %q, its plugins listed %d times", collected, calls)
	}
	if strings.Contains(strings.Join(collected, " "), "diagramtale") {
		test.Errorf("a Codex session got a further MCP server: %q", collected)
	}
}

// TestEnabledPluginsReadsOnlyThoseEnabled checks enabled plugins reads only
// those enabled.
func TestEnabledPluginsReadsOnlyThoseEnabled(test *testing.T) {
	var output []byte = []byte(`[{"id":"b@m","enabled":true,"scope":"user"},{"id":"a@m","enabled":true},{"id":"off@m","enabled":false}]`)
	var ids []string
	var err error
	ids, err = enabledPlugins(output)
	if err != nil {
		test.Fatalf("enabledPlugins: %v", err)
	}
	if !slices.Equal(ids, []string{"a@m", "b@m"}) {
		test.Errorf("enabledPlugins = %q, want [a@m b@m]", ids)
	}
	if _, err = enabledPlugins([]byte("not json")); err == nil {
		test.Error("enabledPlugins took output that is not JSON")
	}
}

func mapsEqual(got map[string]any, wanted map[string]any) bool {
	if len(got) != len(wanted) {
		return false
	}
	var key string
	var value any
	for key, value = range wanted {
		if got[key] != value {
			return false
		}
	}
	return true
}

// TestTheStarterListsPluginsWithTheLauncherWhenGivenNoLister checks the
// starter lists plugins with the launcher when given no lister.
func TestTheStarterListsPluginsWithTheLauncherWhenGivenNoLister(test *testing.T) {
	var folder string = test.TempDir()
	var launcherPath string = filepath.Join(folder, "launcher")
	var script string = "#!/bin/sh\nif [ \"$1\" = plugin ]; then echo '[{\"id\":\"figma@m\",\"enabled\":true}]'; exit 0; fi\n" +
		"printf '%s\\n' \"$@\" > launched-arguments\n"
	var err error
	if err = os.WriteFile(launcherPath, []byte(script), 0o700); err != nil {
		test.Fatalf("writing the launcher: %v", err)
	}
	var request agent.SessionRequest = agentRequest(false, "You are a bot.")
	request.Launcher = launcherPath
	request.WorkingFolder = folder
	request.Lean = true
	var session agent.Session
	session, err = ClaudeStarter{}.Start(request)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	session.Stop()
	var launched []byte
	launched, err = os.ReadFile(filepath.Join(folder, "launched-arguments"))
	if err != nil {
		test.Fatalf("reading the launched arguments: %v", err)
	}
	var settings map[string]any = settingsOf(test, strings.Split(strings.TrimSuffix(string(launched), "\n"), "\n"))
	var got map[string]any
	if got, _ = settings["enabledPlugins"].(map[string]any); !mapsEqual(got, map[string]any{"figma@m": false}) {
		test.Errorf("enabledPlugins = %v, want the launcher's figma@m turned off", settings["enabledPlugins"])
	}
}

// strictCount counts --strict-mcp-config in collected.
func strictCount(collected []string) int {
	var count int
	var argument string
	for _, argument = range collected {
		if argument == "--strict-mcp-config" {
			count++
		}
	}
	return count
}

// TestAStrictSessionLoadsOnlyDevteamsMCPServersLeanOrNot checks a strict
// session loads only devteams MCP servers lean or not.
func TestAStrictSessionLoadsOnlyDevteamsMCPServersLeanOrNot(test *testing.T) {
	var lean bool
	for _, lean = range []bool{true, false} {
		var request agent.SessionRequest = agentRequest(true, "You are a bot.")
		request.Lean = lean
		request.StrictMCP = true
		request.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/bin/devteam", Arguments: []string{"mcp"}}
		request.MCPServers = map[string]map[string]any{"diagramtale": {"type": "http", "url": "https://example.test/mcp"}}
		var collected []string
		collected, _ = launchLean(test, request, "launcher", nil, nil)
		if strictCount(collected) != 1 {
			test.Errorf("lean %v: arguments %q, want --strict-mcp-config once", lean, collected)
		}
		var index int = slices.Index(collected, "--mcp-config")
		if index < 0 {
			test.Fatalf("lean %v: arguments %q have no --mcp-config", lean, collected)
		}
		var wanted string = `{"mcpServers":{"devteam":{"args":["mcp"],"command":"/bin/devteam"},"diagramtale":{"type":"http","url":"https://example.test/mcp"}}}`
		if collected[index+1] != wanted {
			test.Errorf("lean %v: --mcp-config = %s, want %s", lean, collected[index+1], wanted)
		}
		if slices.Contains(collected, "--settings") != lean {
			test.Errorf("lean %v: arguments %q, want --settings only when lean", lean, collected)
		}
	}
}

// TestALockedDownSessionPassesStrictMCPConfigOnceStrictMCPOrNot checks a
// locked down session passes strict MCP config once strict MCP or not.
func TestALockedDownSessionPassesStrictMCPConfigOnceStrictMCPOrNot(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "Read your usage.")
	request.LockedDown = true
	request.StrictMCP = true
	var collected []string
	collected, _ = launchLean(test, request, "launcher", nil, nil)
	if strictCount(collected) != 1 {
		test.Errorf("arguments %q, want --strict-mcp-config once", collected)
	}
}

// TestACodexSessionIsNeverStrict checks a Codex session is never strict.
func TestACodexSessionIsNeverStrict(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "You are a bot.")
	request.StrictMCP = true
	var collected []string
	collected, _ = launchLean(test, request, "codex", nil, nil)
	if slices.Contains(collected, "--strict-mcp-config") {
		test.Errorf("a Codex session got --strict-mcp-config: %q", collected)
	}
}
