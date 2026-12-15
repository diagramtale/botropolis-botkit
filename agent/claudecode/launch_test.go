// Tests that a session is launched with exactly the arguments the
// claude package's README lists, fresh, continued or locked down (the
// Allowance widget's, BotDevTeam's docs/subscription-allowance-widget-design.md),
// and an environment that adds and overrides nothing about loading
// tools, neither `--system-prompt-snapshot` nor `ENABLE_TOOL_SEARCH`
// (BotDevTeam's docs/compaction-design.md, acceptance criterion 6).

package claudecode

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestASessionIsLaunchedWithExactlyTheseArgumentsFreshOrContinued checks a
// session is launched with exactly these arguments fresh or continued.
func TestASessionIsLaunchedWithExactlyTheseArgumentsFreshOrContinued(test *testing.T) {
	var server *agent.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/bin/devteam", Arguments: []string{"mcp"}}
	var configuration string = `{"mcpServers":{"devteam":{"args":["mcp"],"command":"/bin/devteam"}}}`
	var base []string = []string{"--print", "--output-format", "stream-json", "--verbose", "--input-format", "stream-json", "--replay-user-messages",
		"--dangerously-skip-permissions"}
	var continuing bool
	for _, continuing = range []bool{false, true} {
		var request agent.SessionRequest = agentRequest(continuing, "You are Kai.")
		request.ToolServer = server
		var wanted []string = slices.Clone(base)
		if continuing {
			wanted = append(wanted, "--continue")
		}
		wanted = append(wanted, "--append-system-prompt", "You are Kai.", "--mcp-config", configuration)
		var collected []string
		var err error
		collected, err = arguments(request, agent.PlainLaunchers{})
		if err != nil {
			test.Fatalf("arguments: %v", err)
		}
		if !slices.Equal(collected, wanted) {
			test.Errorf("continuing %v: arguments = %q, want %q", continuing, collected, wanted)
		}
	}
}

// TestALockedDownSessionIsLaunchedWithNoBuiltInToolsOnlyItsToolServerAndNoSettingsOfItsProfile
// checks a locked down session is launched with no built in tools only its
// tool server and no settings of its profile.
func TestALockedDownSessionIsLaunchedWithNoBuiltInToolsOnlyItsToolServerAndNoSettingsOfItsProfile(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "Read your usage.")
	request.ToolServer = &agent.ToolServer{Name: "devteam", Command: "/bin/devteam", Arguments: []string{"mcp"}}
	request.LockedDown = true
	var wanted []string = []string{"--print", "--output-format", "stream-json", "--verbose", "--input-format", "stream-json", "--replay-user-messages",
		"--dangerously-skip-permissions", "--continue", "--append-system-prompt", "Read your usage.",
		"--mcp-config", `{"mcpServers":{"devteam":{"args":["mcp"],"command":"/bin/devteam"}}}`,
		"--tools", "", "--strict-mcp-config", "--setting-sources", ""}
	var collected []string
	var err error
	collected, err = arguments(request, agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("arguments: %v", err)
	}
	if !slices.Equal(collected, wanted) {
		test.Errorf("arguments = %q, want %q", collected, wanted)
	}
}

// TestASessionsEnvironmentSetsNothingAboutLoadingTools checks a sessions
// environment sets nothing about loading tools.
func TestASessionsEnvironmentSetsNothingAboutLoadingTools(test *testing.T) {
	var folder string = test.TempDir()
	var launcher string = filepath.Join(folder, "launcher")
	var script string = "#!/bin/sh\nprintf '%s\\n' \"$@\" > launched-arguments\nenv > launched-environment\n"
	var err error = os.WriteFile(launcher, []byte(script), 0o700)
	if err != nil {
		test.Fatalf("writing the launcher: %v", err)
	}
	var request agent.SessionRequest = agentRequest(true, "You are Kai.")
	request.Launcher = launcher
	request.WorkingFolder = folder
	request.Environment = []string{"DEVTEAM_BOT_TOKEN=token"}
	var session *ClaudeSession
	session, err = startSession(request, "", LauncherPlugins{}, agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("startSession: %v", err)
	}
	// Stop waits for the launcher to exit, so both files are written.
	session.Stop()

	var launchedArguments []byte
	launchedArguments, err = os.ReadFile(filepath.Join(folder, "launched-arguments"))
	if err != nil {
		test.Fatalf("reading the launched arguments: %v", err)
	}
	if strings.Contains(string(launchedArguments), "--system-prompt-snapshot") {
		test.Errorf("the session was launched with %q", launchedArguments)
	}
	var launchedEnvironment []byte
	launchedEnvironment, err = os.ReadFile(filepath.Join(folder, "launched-environment"))
	if err != nil {
		test.Fatalf("reading the launched environment: %v", err)
	}
	var launched []string = strings.Split(strings.TrimSpace(string(launchedEnvironment)), "\n")
	var toolSearch func(environment []string) []string = func(environment []string) []string {
		var found []string
		var entry string
		for _, entry = range environment {
			if strings.HasPrefix(entry, "ENABLE_TOOL_SEARCH=") {
				found = append(found, entry)
			}
		}
		return found
	}
	if !slices.Equal(toolSearch(launched), toolSearch(os.Environ())) {
		test.Errorf("the session got %q of ENABLE_TOOL_SEARCH, want what devteam inherited, %q",
			toolSearch(launched), toolSearch(os.Environ()))
	}
	if !slices.Contains(launched, "DEVTEAM_BOT_TOKEN=token") {
		test.Errorf("the session's environment lost the requested variable: %q", launched)
	}
}

// TestASessionGetsTheSecretKeyOnlyFromClaudeAuthAndOnlyForAClaudeLauncher
// checks a session gets the secret key only from Claude auth and only for a
// Claude launcher.
func TestASessionGetsTheSecretKeyOnlyFromClaudeAuthAndOnlyForAClaudeLauncher(test *testing.T) {
	test.Setenv("ANTHROPIC_API_KEY", "sk-ant-inherited")
	var cases map[string]struct {
		launcher  string
		secretKey string
		want      []string
	} = map[string]struct {
		launcher  string
		secretKey string
		want      []string
	}{
		"sign_in drops an inherited key":      {"claude-cobble", "", nil},
		"api_key gives a Claude launcher it":  {"/home/me/.local/bin/claude-hai", "sk-ant-stored", []string{"ANTHROPIC_API_KEY=sk-ant-stored"}},
		"api_key gives a Codex launcher none": {"codex-cobble", "sk-ant-stored", nil},
	}
	var name string
	var given struct {
		launcher  string
		secretKey string
		want      []string
	}
	for name, given = range cases {
		var request agent.SessionRequest = agentRequest(false, "You are Kai.")
		request.Launcher = given.launcher
		request.Environment = []string{"DEVTEAM_BOT_TOKEN=token"}
		var keys []string
		var entry string
		for _, entry = range sessionEnvironment(request, given.secretKey, agent.PlainLaunchers{}) {
			if strings.HasPrefix(entry, "ANTHROPIC_API_KEY=") {
				keys = append(keys, entry)
			}
		}
		if !slices.Equal(keys, given.want) {
			test.Errorf("%s: the session's ANTHROPIC_API_KEY entries are %q, want %q", name, keys, given.want)
		}
	}
}

// TestTheStartersKeyReachesTheLaunchedSession checks the starters key
// reaches the launched session.
func TestTheStartersKeyReachesTheLaunchedSession(test *testing.T) {
	var folder string = test.TempDir()
	var launcher string = filepath.Join(folder, "claude-fake")
	var err error = os.WriteFile(launcher, []byte("#!/bin/sh\nenv > launched-environment\n"), 0o700)
	if err != nil {
		test.Fatalf("writing the launcher: %v", err)
	}
	var request agent.SessionRequest = agentRequest(false, "You are Kai.")
	request.Launcher = launcher
	request.WorkingFolder = folder
	var session agent.Session
	session, err = ClaudeStarter{SecretKey: "sk-ant-stored"}.Start(request)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	// Stop waits for the launcher to exit, so the file is written.
	session.Stop()
	var launched []byte
	launched, err = os.ReadFile(filepath.Join(folder, "launched-environment"))
	if err != nil {
		test.Fatalf("reading the launched environment: %v", err)
	}
	if !slices.Contains(strings.Split(string(launched), "\n"), "ANTHROPIC_API_KEY=sk-ant-stored") {
		test.Error("the session started by a starter with a key did not get it as ANTHROPIC_API_KEY")
	}
}

// TestASessionIsLaunchedWithItsModelAndEffort checks a session is launched
// with its model and effort.
func TestASessionIsLaunchedWithItsModelAndEffort(test *testing.T) {
	var request agent.SessionRequest = agentRequest(true, "You are Kai.")
	request.Launcher = "claude-cobble"
	request.Model = "claude-opus-5-5"
	request.Effort = "medium"
	var wanted []string = []string{"--print", "--output-format", "stream-json", "--verbose", "--input-format", "stream-json", "--replay-user-messages",
		"--dangerously-skip-permissions", "--continue", "--append-system-prompt", "You are Kai.", "--model", "claude-opus-5-5", "--effort", "medium"}
	var collected []string
	var err error
	collected, err = arguments(request, agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("arguments: %v", err)
	}
	if !slices.Equal(collected, wanted) {
		test.Errorf("arguments = %q, want %q", collected, wanted)
	}
	request.LockedDown = true
	collected, err = arguments(request, agent.PlainLaunchers{})
	if err != nil {
		test.Fatalf("arguments: %v", err)
	}
	if !slices.Equal(collected[:len(wanted)], wanted) {
		test.Errorf("a locked-down session's arguments = %q, want them to start %q", collected, wanted)
	}
}

// TestACodexLauncherGetsNoModelNorEffort checks a Codex launcher gets no
// model nor effort.
func TestACodexLauncherGetsNoModelNorEffort(test *testing.T) {
	var codex string
	for _, codex = range []string{"codex", "codex-cobble"} {
		var request agent.SessionRequest = agentRequest(true, "You are Kai.")
		request.Launcher = codex
		request.Model = "claude-opus-5-5"
		request.Effort = "medium"
		var collected []string
		var err error
		collected, err = arguments(request, agent.PlainLaunchers{})
		if err != nil {
			test.Fatalf("arguments: %v", err)
		}
		if slices.Contains(collected, "--model") || slices.Contains(collected, "--effort") {
			test.Errorf("%s: arguments = %q, want no --model or --effort", codex, collected)
		}
	}
}

// TestClaudeCodeDoesNotRunAnOpenCodeLauncher checks Claude Code does not
// run an OpenCode launcher.
func TestClaudeCodeDoesNotRunAnOpenCodeLauncher(test *testing.T) {
	var err error
	_, err = ClaudeStarter{}.Start(agent.SessionRequest{Launcher: "opencode", WorkingFolder: test.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "an OpenCode launcher") {
		test.Errorf("Start on opencode = %v, want it refused as an OpenCode launcher", err)
	}
}

// resolvingLaunchers resolves every launcher into program, adding one
// variable to the environment.
type resolvingLaunchers struct {
	program string
}

// Command is the program the fake was given, whatever the launcher.
func (launchers resolvingLaunchers) Command(launcher string) string { return launchers.program }

// Environment is base with RESOLVED_BY_LAUNCHERS set.
func (launchers resolvingLaunchers) Environment(launcher string, base []string) []string {
	return append(append([]string(nil), base...), "RESOLVED_BY_LAUNCHERS=yes")
}

// Provider is always Claude Code.
func (launchers resolvingLaunchers) Provider(launcher string) string { return agent.ProviderClaude }

// TestALauncherRunsAsLaunchersResolveIt: a starter given no Launchers runs
// a request's launcher as a program, and Claude Code's own for a request
// naming none; one given Launchers runs the command and environment they
// answer (docs/botkit-design.md, acceptance criterion 22).
func TestALauncherRunsAsLaunchersResolveIt(test *testing.T) {
	var launcher string
	var want string
	for launcher, want = range map[string]string{"": "claude", "claude-work": "claude-work", "/opt/claude": "/opt/claude"} {
		var program string = programOf(agent.LaunchersOr(nil), launcher)
		if program != want {
			test.Errorf("launcher %q ran %q, want %q", launcher, program, want)
		}
	}
	var folder string = test.TempDir()
	var script string = filepath.Join(folder, "resolved-claude")
	var err error = os.WriteFile(script, []byte("#!/bin/sh\nenv > launched-environment\n"), 0o700)
	if err != nil {
		test.Fatalf("writing the launcher: %v", err)
	}
	var request agent.SessionRequest = agentRequest(true, "You are a bot.")
	request.Launcher = "work"
	request.WorkingFolder = folder
	var session agent.Session
	session, err = ClaudeStarter{Launchers: resolvingLaunchers{program: script}}.Start(request)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	// Stop waits for the launcher to exit, so the file is written.
	session.Stop()
	var launched []byte
	launched, err = os.ReadFile(filepath.Join(folder, "launched-environment"))
	if err != nil {
		test.Fatalf("the resolved command did not run: %v", err)
	}
	if !slices.Contains(strings.Split(string(launched), "\n"), "RESOLVED_BY_LAUNCHERS=yes") {
		test.Error("the session did not run in the environment Launchers answered")
	}
}
