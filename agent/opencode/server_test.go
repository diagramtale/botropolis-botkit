// Tests of one session's OpenCode server against a fake OpenCode HTTP
// server: the command and environment it is started with, the
// configuration written for it, read back by its raw keys, its password,
// and its end (AC7, AC8, AC16; BotDevTeam's docs/opencode-harness-design.md
// §Acceptance criteria).

package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// deliveryBotRequest is a delivery bot's request: its role, its tool server
// with its token, and the given working folder.
func deliveryBotRequest(workingFolder string) agent.SessionRequest {
	return agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Model:         "anthropic/claude-opus-5-5",
		Instructions:  "You are Cobble, a delivery bot.",
		ToolServer: &agent.ToolServer{
			Name:      "devteam",
			Command:   "/opt/devteam",
			Arguments: []string{"mcp", "-socket", "/run/devteam.sock"},
		},
		Environment: []string{"DEVTEAM_BOT_TOKEN=token-1"},
	}
}

// startFakeServer starts request's server on a new fake, stopping it when
// the test ends.
func startFakeServer(test *testing.T, devteamFolder string, request agent.SessionRequest) (*runningServer, *fakeOpenCode) {
	test.Helper()
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_test")
	var server *runningServer
	var err error
	server, err = startServer(devteamFolder, request, agent.PlainLaunchers{}, fake.launch)
	if err != nil {
		test.Fatalf("starting the server: %v", err)
	}
	test.Cleanup(server.stop)
	return server, fake
}

// readRawConfiguration reads the written configuration as raw JSON keys.
func readRawConfiguration(test *testing.T, path string) map[string]any {
	test.Helper()
	var content []byte
	var err error
	content, err = os.ReadFile(path)
	if err != nil {
		test.Fatalf("reading %s: %v", path, err)
	}
	var raw map[string]any
	err = json.Unmarshal(content, &raw)
	if err != nil {
		test.Fatalf("reading %s as JSON: %v", path, err)
	}
	return raw
}

// object is value as a JSON object, failing the test when it is not one.
func object(test *testing.T, value any, what string) map[string]any {
	test.Helper()
	var read map[string]any
	var isObject bool
	read, isObject = value.(map[string]any)
	if !isObject {
		test.Fatalf("%s is %v, want an object", what, value)
	}
	return read
}

// list is value as a JSON list, failing the test when it is not one.
func list(test *testing.T, value any, what string) []any {
	test.Helper()
	var read []any
	var isList bool
	read, isList = value.([]any)
	if !isList {
		test.Fatalf("%s is %v, want a list", what, value)
	}
	return read
}

// texts is a JSON list of text as Go strings.
func texts(test *testing.T, value any, what string) []string {
	test.Helper()
	var read []string
	var entry any
	for _, entry = range list(test, value, what) {
		var text string
		var isText bool
		text, isText = entry.(string)
		if !isText {
			test.Fatalf("%s holds %v, want text", what, entry)
		}
		read = append(read, text)
	}
	return read
}

// rules is the configuration's permission rules as action/resource/effect.
func rules(test *testing.T, raw map[string]any) []string {
	test.Helper()
	var read []string
	var index int
	var entry any
	for index, entry = range list(test, raw["permissions"], "permissions") {
		var rule map[string]any = object(test, entry, "a permission rule")
		if len(rule) != 3 {
			test.Errorf("permission rule %d has keys %v, want action, resource and effect", index, rule)
		}
		read = append(read, rule["action"].(string)+" "+rule["resource"].(string)+" "+rule["effect"].(string))
	}
	return read
}

// TestStartingAServerWritesTheBotsConfigurationUnderDevteamsFolder starts a
// delivery bot's server and reads back the command, its environment and the
// written configuration by its raw keys: the devteam server with the bot's
// token, every permission allowed, the bot's role, all under devteam's
// folder, and the token not in the server's own environment, even one
// devteam inherited (AC7).
func TestStartingAServerWritesTheBotsConfigurationUnderDevteamsFolder(test *testing.T) {
	test.Setenv("DEVTEAM_BOT_TOKEN", "inherited")
	var devteamFolder string = test.TempDir()
	var workingFolder string = test.TempDir()
	var server *runningServer
	var fake *fakeOpenCode
	server, fake = startFakeServer(test, devteamFolder, deliveryBotRequest(workingFolder))

	var command *exec.Cmd = fake.launchedCommand()
	if command.Args[0] != "opencode" {
		test.Errorf("the server is %q, want the launcher opencode", command.Args[0])
	}
	var wantStart []string = []string{"serve", "--hostname", "127.0.0.1", "--port"}
	if len(command.Args) != 6 || !slices.Equal(command.Args[1:5], wantStart) {
		test.Errorf("the server's arguments are %q, want %q and a port", command.Args[1:], wantStart)
	}
	if command.Dir != workingFolder {
		test.Errorf("the server runs in %q, want %q", command.Dir, workingFolder)
	}
	var environment map[string]string = environmentVariables(command.Env)
	if len(environment["OPENCODE_PASSWORD"]) < 32 {
		test.Errorf("the server's password is %q, want a generated one", environment["OPENCODE_PASSWORD"])
	}
	var found bool
	if _, found = environment["DEVTEAM_BOT_TOKEN"]; found {
		test.Error("the server process holds the bot's token")
	}
	var entry string
	for _, entry = range command.Env {
		if strings.Contains(entry, "token-1") || strings.Contains(entry, "inherited") {
			test.Errorf("the server's environment holds the bot's token: %q", entry)
		}
	}
	if _, found = environment["OPENCODE_DISABLE_PROJECT_CONFIG"]; found {
		test.Error("a session not strict skips the worktree's configuration")
	}

	var path string = environment["OPENCODE_CONFIG"]
	if filepath.Dir(filepath.Dir(path)) != filepath.Join(devteamFolder, "opencode") {
		test.Errorf("the configuration is %q, want one under %q", path, filepath.Join(devteamFolder, "opencode"))
	}
	if strings.HasPrefix(path, workingFolder) {
		test.Errorf("the configuration is in the bot's worktree: %q", path)
	}
	var info os.FileInfo
	var err error
	info, err = os.Stat(path)
	if err != nil {
		test.Fatalf("reading %s: %v", path, err)
	}
	if info.Mode().Perm() != 0o600 {
		test.Errorf("the configuration is %v, want 0600", info.Mode().Perm())
	}
	var configDir string = environment["OPENCODE_CONFIG_DIR"]
	if filepath.Dir(configDir) != filepath.Dir(path) {
		test.Errorf("the configuration directory is %q, want one beside %q", configDir, path)
	}
	var entries []os.DirEntry
	entries, err = os.ReadDir(configDir)
	if err != nil || len(entries) != 0 {
		test.Errorf("the configuration directory holds %d entries (%v), want none", len(entries), err)
	}

	var raw map[string]any = readRawConfiguration(test, path)
	if raw["$schema"] != "https://opencode.ai/config.json" {
		test.Errorf("$schema is %v", raw["$schema"])
	}
	if raw["model"] != "anthropic/claude-opus-5-5" {
		test.Errorf("model is %v, want anthropic/claude-opus-5-5", raw["model"])
	}
	if !slices.Equal(rules(test, raw), []string{"* * allow"}) {
		test.Errorf("permissions are %q, want every action allowed", rules(test, raw))
	}
	var servers map[string]any = object(test, object(test, raw["mcp"], "mcp")["servers"], "mcp.servers")
	if len(servers) != 1 {
		test.Errorf("mcp.servers is %v, want devteam alone", servers)
	}
	var devteam map[string]any = object(test, servers["devteam"], "mcp.servers.devteam")
	if devteam["type"] != "local" {
		test.Errorf("devteam's type is %v, want local", devteam["type"])
	}
	var wantCommand []string = []string{"/opt/devteam", "mcp", "-socket", "/run/devteam.sock"}
	var got []string
	if got = texts(test, devteam["command"], "devteam's command"); !slices.Equal(got, wantCommand) {
		test.Errorf("devteam's command is %q, want %q", got, wantCommand)
	}
	if object(test, devteam["environment"], "devteam's environment")["DEVTEAM_BOT_TOKEN"] != "token-1" {
		test.Errorf("devteam's environment is %v, want the bot's token", devteam["environment"])
	}
	if devteam["cwd"] != workingFolder {
		test.Errorf("devteam runs in %v, want %q", devteam["cwd"], workingFolder)
	}
	var instructions []string = texts(test, raw["instructions"], "instructions")
	if len(instructions) != 1 || filepath.Dir(instructions[0]) != filepath.Dir(path) {
		test.Fatalf("instructions are %q, want one file beside the configuration", instructions)
	}
	var role []byte
	role, err = os.ReadFile(instructions[0])
	if err != nil || string(role) != "You are Cobble, a delivery bot." {
		test.Errorf("the instructions are %q (%v), want the bot's role", role, err)
	}

	server.stop()
	_, err = os.Stat(filepath.Dir(path))
	if !errors.Is(err, fs.ErrNotExist) {
		test.Errorf("the configuration survives stop: %v", err)
	}
	if !fake.process.wasStopped() {
		test.Error("stop did not stop the server")
	}
}

// TestALockedDownServerDeniesEveryToolButItsToolServers starts a locked-down
// session and reads back its configuration: everything denied, the devteam
// tools alone allowed, no MCP server but devteam even when others are
// asked, and the project's configuration, CLAUDE.md and .claude skills
// skipped (AC8).
func TestALockedDownServerDeniesEveryToolButItsToolServers(test *testing.T) {
	var request agent.SessionRequest = deliveryBotRequest(test.TempDir())
	request.LockedDown = true
	request.MCPServers = map[string]map[string]any{"diagramtale": {"type": "http", "url": "https://example.com/mcp"}}
	request.BashGuard = []string{"/opt/devteam", "hook", "bash-guard"}
	var fake *fakeOpenCode
	_, fake = startFakeServer(test, test.TempDir(), request)

	var environment map[string]string = environmentVariables(fake.launchedCommand().Env)
	var raw map[string]any = readRawConfiguration(test, environment["OPENCODE_CONFIG"])
	if !slices.Equal(rules(test, raw), []string{"* * deny", "devteam_* * allow"}) {
		test.Errorf("permissions are %q, want everything denied but devteam's tools", rules(test, raw))
	}
	var servers map[string]any = object(test, object(test, raw["mcp"], "mcp")["servers"], "mcp.servers")
	if len(servers) != 1 || servers["devteam"] == nil {
		test.Errorf("mcp.servers is %v, want devteam alone", servers)
	}
	if environment["OPENCODE_DISABLE_PROJECT_CONFIG"] != "1" {
		test.Error("a locked-down session reads the worktree's configuration")
	}
	if environment["OPENCODE_DISABLE_CLAUDE_CODE"] != "1" {
		test.Error("a locked-down session reads CLAUDE.md and the .claude skills")
	}
	if environment["OPENCODE_CONFIG_DIR"] == "" {
		test.Error("a locked-down session reads the machine's configuration directory")
	}
}

// TestADeliveryBotsServerHoldsItsMCPServersAndItsGuardRules starts a strict
// delivery bot's session with further MCP servers and a BashGuard, and reads
// back its configuration: each server beside devteam, local or remote as
// configured, the guarded commands denied after everything is allowed, and
// the worktree's own configuration skipped, its CLAUDE.md not (AC16).
func TestADeliveryBotsServerHoldsItsMCPServersAndItsGuardRules(test *testing.T) {
	var request agent.SessionRequest = deliveryBotRequest(test.TempDir())
	request.StrictMCP = true
	request.MCPServers = map[string]map[string]any{
		"diagramtale": {"type": "http", "url": "https://example.com/mcp", "headers": map[string]any{"X-Key": "k"}},
		"files":       {"command": "/usr/bin/files-mcp", "args": []any{"--root", "/srv"}, "env": map[string]any{"LEVEL": "2"}},
	}
	request.BashGuard = []string{"/opt/devteam", "hook", "bash-guard", "--profile", "cobble"}
	var fake *fakeOpenCode
	_, fake = startFakeServer(test, test.TempDir(), request)

	var environment map[string]string = environmentVariables(fake.launchedCommand().Env)
	var raw map[string]any = readRawConfiguration(test, environment["OPENCODE_CONFIG"])
	var servers map[string]any = object(test, object(test, raw["mcp"], "mcp")["servers"], "mcp.servers")
	if len(servers) != 3 || servers["devteam"] == nil {
		test.Errorf("mcp.servers is %v, want devteam, diagramtale and files", servers)
	}
	var remote map[string]any = object(test, servers["diagramtale"], "mcp.servers.diagramtale")
	if remote["type"] != "remote" || remote["url"] != "https://example.com/mcp" {
		test.Errorf("diagramtale is %v, want remote at its url", remote)
	}
	if object(test, remote["headers"], "diagramtale's headers")["X-Key"] != "k" {
		test.Errorf("diagramtale's headers are %v", remote["headers"])
	}
	var local map[string]any = object(test, servers["files"], "mcp.servers.files")
	if local["type"] != "local" {
		test.Errorf("files' type is %v, want local", local["type"])
	}
	var wantCommand []string = []string{"/usr/bin/files-mcp", "--root", "/srv"}
	var got []string
	if got = texts(test, local["command"], "files' command"); !slices.Equal(got, wantCommand) {
		test.Errorf("files' command is %q, want %q", got, wantCommand)
	}
	if object(test, local["environment"], "files' environment")["LEVEL"] != "2" {
		test.Errorf("files' environment is %v", local["environment"])
	}
	var wantRules []string = []string{
		"* * allow",
		"bash *gh run watch* deny",
		"bash *gh pr checks*--watch* deny",
		"bash *nohup * deny",
		"bash *disown* deny",
		"bash *setsid * deny",
	}
	if got = rules(test, raw); !slices.Equal(got, wantRules) {
		test.Errorf("permissions are %q, want %q", got, wantRules)
	}
	if environment["OPENCODE_DISABLE_PROJECT_CONFIG"] != "1" {
		test.Error("a strict session reads the worktree's own configuration and its MCP servers")
	}
	var found bool
	if _, found = environment["OPENCODE_DISABLE_CLAUDE_CODE"]; found {
		test.Error("a delivery bot's session skips the worktree's CLAUDE.md")
	}
}

// TestAnMCPServerWithNeitherURLNorCommandIsLeftOutWithAWarning starts a
// session one of whose servers cannot be read: it starts without it, and
// says so.
func TestAnMCPServerWithNeitherAddressNorCommandIsLeftOutWithAWarning(test *testing.T) {
	var warnings []string
	var request agent.SessionRequest = deliveryBotRequest(test.TempDir())
	request.MCPServers = map[string]map[string]any{"broken": {"type": "stdio"}}
	request.OnWarning = func(warning string) { warnings = append(warnings, warning) }
	var fake *fakeOpenCode
	_, fake = startFakeServer(test, test.TempDir(), request)

	var raw map[string]any = readRawConfiguration(test, environmentVariables(fake.launchedCommand().Env)["OPENCODE_CONFIG"])
	var servers map[string]any = object(test, object(test, raw["mcp"], "mcp")["servers"], "mcp.servers")
	if servers["broken"] != nil {
		test.Errorf("mcp.servers is %v, want broken left out", servers)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "broken") {
		test.Errorf("the warnings are %q, want one naming broken", warnings)
	}
}

// TestTheMachinesOpenCodeVariablesAreNotPassedOn sets OpenCode variables in
// devteam's own environment: none reaches the server but those devteam
// sets.
func TestTheMachinesOpenCodeVariablesAreNotPassedOn(test *testing.T) {
	test.Setenv("OPENCODE_CONFIG_CONTENT", `{"mcp":{}}`)
	test.Setenv("OPENCODE_SERVER_PASSWORD", "machine")
	test.Setenv("OPENCODE_PASSWORD", "machine")
	test.Setenv("OPENCODE_CONFIG_DIR", "/home/someone/.config/opencode")
	var fake *fakeOpenCode
	_, fake = startFakeServer(test, test.TempDir(), deliveryBotRequest(test.TempDir()))

	var command *exec.Cmd = fake.launchedCommand()
	var environment map[string]string = environmentVariables(command.Env)
	var name string
	for _, name = range []string{"OPENCODE_CONFIG_CONTENT", "OPENCODE_SERVER_PASSWORD"} {
		var found bool
		if _, found = environment[name]; found {
			test.Errorf("%s reaches the server", name)
		}
	}
	if environment["OPENCODE_PASSWORD"] == "machine" || environment["OPENCODE_CONFIG_DIR"] == "/home/someone/.config/opencode" {
		test.Errorf("the machine's values reach the server: %v", environment)
	}
	var count int
	var entry string
	for _, entry = range command.Env {
		if strings.HasPrefix(entry, "OPENCODE_PASSWORD=") {
			count++
		}
	}
	if count != 1 {
		test.Errorf("OPENCODE_PASSWORD is set %d times, want once", count)
	}
}

// TestTheServerAnswersOnlyItsPassword asks a started server with its
// password and without it: only the first is answered.
func TestTheServerAnswersOnlyItsPassword(test *testing.T) {
	var server *runningServer
	var fake *fakeOpenCode
	server, fake = startFakeServer(test, test.TempDir(), deliveryBotRequest(test.TempDir()))

	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), serverTimeout)
	defer cancel()
	var err error = server.client.do(callContext, http.MethodGet, "/api/info", nil, nil)
	if err != nil {
		test.Errorf("asking with the password: %v", err)
	}
	var stranger *openCodeClient = newOpenCodeClient(server.client.baseAddress, "guessed")
	err = stranger.do(callContext, http.MethodGet, "/api/info", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "401") {
		test.Errorf("asking with another password answered %v, want 401", err)
	}
	if fake.refusedRequests() != 1 {
		test.Errorf("the server refused %d requests, want 1", fake.refusedRequests())
	}
}

// exitedProcess is a server that exited at once, answering nothing.
type exitedProcess struct {
	exited chan struct{}
}

// Exited is closed already.
func (process exitedProcess) Exited() <-chan struct{} { return process.exited }

// Wait reports the server's failure.
func (process exitedProcess) Wait() error { return errors.New("exit status 1") }

// Stop does nothing: the server has exited.
func (process exitedProcess) Stop(grace time.Duration) {}

// TestAServerThatExitsBeforeAnsweringIsReported starts a server that exits
// at once: the start fails with its failure, and its configuration is
// removed.
func TestAServerThatExitsBeforeAnsweringIsReported(test *testing.T) {
	var devteamFolder string = test.TempDir()
	var launch launchServer = func(command *exec.Cmd, baseAddress string) (launchedServer, error) {
		var exited chan struct{} = make(chan struct{})
		close(exited)
		return launchedServer{process: exitedProcess{exited: exited}, baseAddress: baseAddress}, nil
	}
	var err error
	_, err = startServer(devteamFolder, deliveryBotRequest(test.TempDir()), agent.PlainLaunchers{}, launch)
	if err == nil || !strings.Contains(err.Error(), "exit status 1") {
		test.Errorf("starting answered %v, want the server's failure", err)
	}
	var entries []os.DirEntry
	entries, _ = os.ReadDir(filepath.Join(devteamFolder, "opencode"))
	if len(entries) != 0 {
		test.Errorf("the configuration survives a failed start: %d folders", len(entries))
	}
}

// TestARequestWithoutWhatTheServerNeedsIsRefused starts servers with no
// configuration folder, working folder, or a nameless tool server: each
// is refused before anything is written.
func TestARequestWithoutWhatTheServerNeedsIsRefused(test *testing.T) {
	var noFolder agent.SessionRequest = deliveryBotRequest("")
	var namelessTools agent.SessionRequest = deliveryBotRequest(test.TempDir())
	namelessTools.ToolServer = &agent.ToolServer{Command: "/opt/devteam"}
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_test")
	var err error
	_, err = startServer("", deliveryBotRequest(test.TempDir()), agent.PlainLaunchers{}, fake.launch)
	if err == nil {
		test.Error("a server with no devteam folder started")
	}
	var name string
	var request agent.SessionRequest
	for name, request = range map[string]agent.SessionRequest{
		"no working folder": noFolder, "a nameless tool server": namelessTools,
	} {
		_, err = startServer(test.TempDir(), request, agent.PlainLaunchers{}, fake.launch)
		if err == nil {
			test.Errorf("a server with %s started", name)
		}
	}
	if fake.launchedCommand() != nil {
		test.Error("a refused request started a server")
	}
}

// fakeLaunchers resolves every launcher into command and environment.
type fakeLaunchers struct {
	command     string
	environment []string
}

// Command is the command the fake was given, whatever the launcher.
func (launchers fakeLaunchers) Command(launcher string) string { return launchers.command }

// Environment is the base with the fake's variables added.
func (launchers fakeLaunchers) Environment(launcher string, base []string) []string {
	return launchers.environment
}

// Provider is always OpenCode.
func (launchers fakeLaunchers) Provider(launcher string) string { return agent.ProviderOpenCode }

// TestALauncherRunsAsLaunchersResolveIt: a starter given Launchers runs
// the command and environment they answer for the request's launcher, but
// for OpenCode's own variables; a starter given none runs the launcher itself,
// and OpenCode's own program for a request naming none.
func TestALauncherRunsAsLaunchersResolveIt(test *testing.T) {
	var request agent.SessionRequest = deliveryBotRequest(test.TempDir())
	request.Launcher = "work"
	var launchers fakeLaunchers = fakeLaunchers{command: "/opt/opencode/bin/opencode",
		environment: []string{"XDG_DATA_HOME=/profiles/work/data", "OPENCODE_CONFIG=/elsewhere"}}
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_test")
	var server *runningServer
	var err error
	server, err = startServer(test.TempDir(), request, launchers, fake.launch)
	if err != nil {
		test.Fatalf("startServer: %v", err)
	}
	server.stop()
	var command *exec.Cmd = fake.launchedCommand()
	if command.Args[0] != launchers.command {
		test.Errorf("the launcher ran %q, want %q", command.Args[0], launchers.command)
	}
	var variables map[string]string = environmentVariables(command.Env)
	if variables["XDG_DATA_HOME"] != "/profiles/work/data" || variables["OPENCODE_CONFIG"] == "/elsewhere" {
		test.Errorf("the server ran with %v, want the launcher's environment without its OpenCode variables", command.Env)
	}

	var launcher string
	var want string
	for launcher, want = range map[string]string{"opencode-work": "opencode-work", "": "opencode"} {
		request = deliveryBotRequest(test.TempDir())
		request.Launcher = launcher
		fake = newFakeOpenCode(test, "ses_test", readTestdata(test, "text-turn.events"))
		var session agent.Session
		session, err = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}.Start(request)
		if err != nil {
			test.Fatalf("a starter with no Launchers, launcher %q: %v", launcher, err)
		}
		session.Stop()
		if fake.launchedCommand().Args[0] != want {
			test.Errorf("launcher %q ran %q, want %q", launcher, fake.launchedCommand().Args[0], want)
		}
	}
}
