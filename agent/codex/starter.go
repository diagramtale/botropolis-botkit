// The Codex starter: one `codex app-server` per session, started with the
// request's MCP servers as configuration overrides, its thread started or
// resumed.

// Package codex runs Codex behind the agent contract: one `codex
// app-server` per session, driven over its JSON-RPC on standard input and
// output (docs/botkit-design.md §Agent harnesses, Codex). A session is one
// thread: started with the request's instructions as its developer
// instructions, or, on Continue, the working folder's newest thread
// resumed. Each question is a turn, whose items become the turn's steps.
// Every approval the server asks for is refused, as a bot has no one to
// ask.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/internal/subprocess"
)

// defaultProgram is the program a request naming no launcher runs.
const defaultProgram string = "codex"

// startTimeout bounds the handshake and the thread's start.
var startTimeout time.Duration = 60 * time.Second

// stopGrace is how long a stopped server has to exit before it is killed.
const stopGrace time.Duration = 5 * time.Second

// CodexStarter starts Codex sessions.
type CodexStarter struct {
	// Launchers resolves a request's Launcher into its command and
	// environment; nil is agent.PlainLaunchers.
	Launchers agent.Launchers
	// AutoReview asks Codex to review eligible actions for the bot.
	// Locked-down sessions always keep approvals disabled.
	AutoReview bool
	// Unattended requests full filesystem and network access without
	// approvals. LockedDown takes precedence.
	Unattended bool
	// launch starts the server; nil starts the command through
	// subprocess.Start. Tests replace it with a fake app-server.
	launch launchServer
}

// serverProcess is the app-server's process, as a session ends it.
type serverProcess interface {
	// Exited is closed once the process has ended.
	Exited() <-chan struct{}
	// Stop ends the process and everything it started.
	Stop(grace time.Duration)
	// Wait waits for the process's end and says how it failed, if it did.
	Wait() error
}

// launchedServer is a started app-server: its input, its output and its
// process.
type launchedServer struct {
	input   io.WriteCloser
	output  io.ReadCloser
	process serverProcess
}

// launchServer starts command as an app-server.
type launchServer func(command *exec.Cmd) (launchedServer, error)

// Start starts `codex app-server` in the request's folder, and starts the
// session's thread, or resumes the folder's newest on Continue.
func (starter CodexStarter) Start(request agent.SessionRequest) (agent.Session, error) {
	if starter.Unattended && starter.AutoReview && !request.LockedDown {
		return nil, errors.New("codex: unattended sessions cannot use automatic review")
	}
	var validation error = validateResume(&request)
	if validation != nil {
		return nil, validation
	}
	var launchers agent.Launchers = agent.LaunchersOr(starter.Launchers)
	var provider string = launchers.Provider(request.Launcher)
	if provider == agent.ProviderOpenCode || provider == agent.ProviderClaude {
		return nil, fmt.Errorf("codex: %s is not a Codex launcher", request.Launcher)
	}
	var program string = launchers.Command(request.Launcher)
	if program == "" {
		program = defaultProgram
	}
	var command *exec.Cmd = exec.Command(program, arguments(request)...)
	command.Dir = request.WorkingFolder
	command.Env = launchers.Environment(request.Launcher, append(os.Environ(), request.Environment...))
	var launch launchServer = starter.launch
	if launch == nil {
		launch = launchProcess
	}
	var server launchedServer
	var err error
	server, err = launch(command)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("codex: %s: %w", program, agent.ErrLauncherMissing)
		}
		return nil, fmt.Errorf("codex: starting %s: %w", program, err)
	}
	var session *CodexSession = newSession(request, server)
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	err = session.open(callContext, request, starter)
	if err != nil {
		session.Stop()
		var ended error = server.process.Wait()
		if ended != nil {
			return nil, fmt.Errorf("%w (%v)", err, ended)
		}
		return nil, err
	}
	return session, nil
}

// launchProcess starts command through subprocess.Start, its input and
// output piped.
func launchProcess(command *exec.Cmd) (launchedServer, error) {
	var input io.WriteCloser
	var err error
	input, err = command.StdinPipe()
	if err != nil {
		return launchedServer{}, err
	}
	var outputReader *os.File
	var outputWriter *os.File
	outputReader, outputWriter, err = os.Pipe()
	if err != nil {
		return launchedServer{}, err
	}
	command.Stdout = outputWriter
	var process *subprocess.OwnedProcess
	process, err = subprocess.Start(command)
	outputWriter.Close()
	if err != nil {
		outputReader.Close()
		return launchedServer{}, err
	}
	return launchedServer{input: input, output: outputReader, process: process}, nil
}

// arguments are app-server's arguments for request: its configuration
// overrides. Every session gets the tool server; a Lean or StrictMCP one,
// not locked down, gets MCPServers too. A locked-down session also turns
// off Codex's apps, web search and browser and computer use. The MCP
// servers of Codex's own configuration are turned off for the thread
// instead (session.go, checkConfiguration), as an override cannot remove them.
func arguments(request agent.SessionRequest) []string {
	var collected []string = []string{"app-server"}
	var override func(key string, value any) = func(key string, value any) {
		collected = append(collected, "-c", key+"="+tomlValue(value))
	}
	if request.LockedDown {
		override("features.apps", false)
		override("features.browser_use", false)
		override("features.computer_use", false)
		override("features.image_generation", false)
		override("web_search", "disabled")
	}
	if request.ToolServer != nil && request.ToolServer.Name != "" {
		var prefix string = "mcp_servers." + request.ToolServer.Name
		override(prefix+".command", request.ToolServer.Command)
		override(prefix+".args", request.ToolServer.Arguments)
		var names []string = variableNames(request.Environment)
		if len(names) > 0 {
			override(prefix+".env_vars", names)
		}
	}
	if !request.LockedDown && (request.Lean || request.StrictMCP) {
		var names []string
		var name string
		for name = range request.MCPServers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name = range names {
			collected = append(collected, serverOverrides(name, request.MCPServers[name], request.OnWarning)...)
		}
	}
	return collected
}

// serverOverrides are the overrides for one of MCPServers, read as Claude
// Code configures it: a url is a streamable HTTP server, a command a
// local one; one with neither is left out, and onWarning told.
func serverOverrides(name string, configuration map[string]any, onWarning func(warning string)) []string {
	var collected []string
	var prefix string = "mcp_servers." + name
	var add func(key string, value any) = func(key string, value any) {
		collected = append(collected, "-c", prefix+"."+key+"="+tomlValue(value))
	}
	var address string
	var command string
	address, _ = configuration["url"].(string)
	command, _ = configuration["command"].(string)
	switch {
	case address != "":
		add("url", address)
	case command != "":
		add("command", command)
		if configuration["args"] != nil {
			add("args", configuration["args"])
		}
		if configuration["env"] != nil {
			add("env", configuration["env"])
		}
	default:
		if onWarning != nil {
			onWarning(fmt.Sprintf("the MCP server %s has neither url nor command, so it is left out", name))
		}
	}
	return collected
}

// variableNames are the names of environment's "NAME=value" variables.
func variableNames(environment []string) []string {
	var names []string
	var variable string
	for _, variable = range environment {
		var name string
		name, _, _ = strings.Cut(variable, "=")
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// tomlValue writes value as TOML, as `-c` reads it: a string quoted as
// JSON, which TOML's basic strings read alike; a list or table inline.
func tomlValue(value any) string {
	// type inferred: a type switch's variable takes each case's type
	switch typed := value.(type) {
	case string:
		var quoted []byte
		quoted, _ = json.Marshal(typed)
		return string(quoted)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case []string:
		var items []string
		var item string
		for _, item = range typed {
			items = append(items, tomlValue(item))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case []any:
		var items []string
		var item any
		for _, item = range typed {
			items = append(items, tomlValue(item))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case map[string]any:
		var keys []string
		var key string
		for key = range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var pairs []string
		for _, key = range keys {
			pairs = append(pairs, tomlValue(key)+" = "+tomlValue(typed[key]))
		}
		return "{" + strings.Join(pairs, ", ") + "}"
	case nil:
		return `""`
	}
	var encoded []byte
	encoded, _ = json.Marshal(value)
	return string(encoded)
}
