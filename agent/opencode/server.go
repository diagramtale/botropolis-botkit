// One session's `opencode serve`: its command, environment, port,
// password and configuration, and its end.

// Package opencode runs OpenCode behind the agent contract: one `opencode serve` per
// session, on a loopback port of its own, behind a per-session
// password, reading a configuration the starter writes for the bot
// (BotDevTeam's docs/opencode-harness-design.md).
//
// The package owns the server process to the end, as subprocess does: stop
// ends the whole process group, gracefully first, and removes the
// configuration. Its tests run against a fake OpenCode HTTP server, so
// `make check` needs no `opencode` binary installed (AC11).
package opencode

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/internal/subprocess"
)

// The bounds of a server's start, its requests, and its end.
const (
	// serverHostname is the loopback address every server binds to: no
	// other machine reaches it.
	serverHostname string = "127.0.0.1"
	// serverUsername is the user the server's basic authentication expects,
	// with the per-session password as its password.
	serverUsername string = "opencode"
	// passwordVariable is the variable OpenCode reads the server's password
	// from (v2.5.1; BotDevTeam's docs/opencode-harness-design.md §Checked on v2.5.1).
	passwordVariable string = "OPENCODE_PASSWORD"
	// apiTimeout bounds one request other than the event stream.
	serverTimeout time.Duration = 5 * time.Second
	// startTimeout is how long a started server is given to answer.
	startTimeout time.Duration = 30 * time.Second
	// startPollInterval is how often the API is asked whether it is up.
	startPollInterval time.Duration = 100 * time.Millisecond
	// stopGrace is how long a stopping server is given to end by itself.
	stopGrace time.Duration = 10 * time.Second
)

// ErrServerEnded is returned when the session's server has ended.
var ErrServerEnded error = errors.New("the OpenCode server has ended")

// serverProcess is a started server, owned to the end.
type serverProcess interface {
	// Exited is closed once the server has exited.
	Exited() <-chan struct{}
	// Wait returns the server's failure once it has exited.
	Wait() error
	// Stop ends the server, gracefully first.
	Stop(grace time.Duration)
}

// launchedServer is a started server and the URL its API answers on.
type launchedServer struct {
	process     serverProcess
	baseAddress string
}

// launchServer starts command, whose API is expected at baseAddress. Tests
// supply a fake server in its place; the real one is startServerProcess.
type launchServer func(command *exec.Cmd, baseAddress string) (launchedServer, error)

// runningServer is one session's `opencode serve`, answering its API, and
// the configuration folder it reads.
type runningServer struct {
	client  *openCodeClient
	process serverProcess
	folder  string
}

// startServer writes request's configuration under rootFolder, starts
// `opencode serve` through the request's launcher in its working folder,
// and waits until its API answers. launch nil starts the real process.
func startServer(rootFolder string, request agent.SessionRequest, launchers agent.Launchers,
	launch launchServer) (*runningServer, error) {
	if strings.TrimSpace(rootFolder) == "" {
		return nil, errors.New("opencode: no configuration folder")
	}
	if strings.TrimSpace(request.WorkingFolder) == "" {
		return nil, errors.New("opencode: the request has no working folder")
	}
	if request.ToolServer != nil &&
		(strings.TrimSpace(request.ToolServer.Name) == "" || strings.TrimSpace(request.ToolServer.Command) == "") {
		return nil, errors.New("opencode: the tool server has no name or command")
	}
	var port int
	var err error
	port, err = freePort()
	if err != nil {
		return nil, err
	}
	var password string
	password, err = serverPassword()
	if err != nil {
		return nil, err
	}
	var written writtenConfiguration
	written, err = writeConfiguration(rootFolder, request)
	if err != nil {
		return nil, err
	}
	var folder string = filepath.Dir(written.Path)
	var baseAddress string = "http://" + net.JoinHostPort(serverHostname, strconv.Itoa(port))
	// The launcher's command, as launchers resolves it; OpenCode's own
	// program when it names none.
	var program string = launchers.Command(request.Launcher)
	if program == "" {
		program = defaultProgram
	}
	var command *exec.Cmd = exec.Command(program,
		"serve", "--hostname", serverHostname, "--port", strconv.Itoa(port))
	command.Dir = request.WorkingFolder
	command.Env = serverEnvironment(request, written, password, launchers)
	if launch == nil {
		launch = startServerProcess
	}
	var launched launchedServer
	launched, err = launch(command, baseAddress)
	if err != nil {
		removeConfigurationFolder(folder)
		return nil, fmt.Errorf("opencode: starting %s: %w", request.Launcher, err)
	}
	var server *runningServer = &runningServer{
		client:  newOpenCodeClient(launched.baseAddress, password),
		process: launched.process,
		folder:  folder,
	}
	err = server.client.waitForServer(server.process)
	if err != nil {
		server.stop()
		return nil, err
	}
	return server, nil
}

// stop ends the server's whole process group, gracefully first, and removes
// its configuration.
func (server *runningServer) stop() {
	server.process.Stop(stopGrace)
	removeConfigurationFolder(server.folder)
}

// freePort asks the system for an unused loopback port.
func freePort() (int, error) {
	var listener net.Listener
	var err error
	listener, err = net.Listen("tcp", serverHostname+":0")
	if err != nil {
		return 0, fmt.Errorf("opencode: finding a free port: %w", err)
	}
	defer listener.Close()
	var address *net.TCPAddr
	var isTCP bool
	address, isTCP = listener.Addr().(*net.TCPAddr)
	if !isTCP {
		return 0, errors.New("opencode: the free port is not a TCP address")
	}
	return address.Port, nil
}

// serverPassword returns the per-session password the server requires, so
// that only this process can drive it.
func serverPassword() (string, error) {
	var buffer []byte = make([]byte, 32)
	var err error
	_, err = rand.Read(buffer)
	if err != nil {
		return "", fmt.Errorf("opencode: making a server password: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}

// startServerProcess is the real launchServer: it starts the command in a
// process group of its own.
func startServerProcess(command *exec.Cmd, baseAddress string) (launchedServer, error) {
	var process *subprocess.OwnedProcess
	var err error
	process, err = subprocess.Start(command)
	if err != nil {
		return launchedServer{}, err
	}
	return launchedServer{process: process, baseAddress: baseAddress}, nil
}

// serverEnvironment is the provider's environment as the request's launcher runs
// in it, a kept one's own sign-ins and configuration folders set, without
// any OpenCode variable that would take the server elsewhere, then the
// configuration, the empty configuration directory and the password this
// session runs with.
//
// The empty configuration directory keeps the machine's global
// configuration and its MCP servers from loading, for every session. The
// worktree's own opencode.json does load unless project configuration is
// turned off (checked on v2.5.1), so a StrictMCP or LockedDown session
// turns it off: its MCP servers are the request's and its MCPServers alone. A
// LockedDown session also skips any CLAUDE.md and the .claude skills.
//
// The request's environment is not added here: it is given to the tool
// server alone (serversFor), so only the tool server reads the bot's token.
// A variable the request names is left out of the provider's own environment
// too, so an inherited one never reaches the server either.
func serverEnvironment(request agent.SessionRequest, written writtenConfiguration, password string,
	launchers agent.Launchers) []string {
	var toolServerOnly map[string]string = environmentVariables(request.Environment)
	var environment []string
	// the launcher's own environment, as launchers resolves it, such as a
	// profile's own sign-ins and configuration folders
	var entry string
	for _, entry = range launchers.Environment(request.Launcher, os.Environ()) {
		var name string
		name, _, _ = strings.Cut(entry, "=")
		var forToolServer bool
		_, forToolServer = toolServerOnly[name]
		if isOpenCodeVariable(name) || forToolServer {
			continue
		}
		environment = append(environment, entry)
	}
	environment = append(environment,
		"OPENCODE_CONFIG="+written.Path,
		"OPENCODE_CONFIG_DIR="+written.ConfigDir,
		passwordVariable+"="+password)
	if request.StrictMCP || request.LockedDown {
		environment = append(environment, "OPENCODE_DISABLE_PROJECT_CONFIG=1")
	}
	if request.LockedDown {
		environment = append(environment, "OPENCODE_DISABLE_CLAUDE_CODE=1")
	}
	return environment
}

// isOpenCodeVariable reports whether name is one this package sets for the
// server, or one that would otherwise override it.
func isOpenCodeVariable(name string) bool {
	switch name {
	case "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT", "OPENCODE_CONFIG_DIR",
		"OPENCODE_CLI_CONFIG_CONTENT", "OPENCODE_SERVER_PASSWORD",
		"OPENCODE_PASSWORD", "OPENCODE_DISABLE_PROJECT_CONFIG",
		"OPENCODE_CONFIG_PROJECT_DISABLE", "OPENCODE_DISABLE_CLAUDE_CODE_PROMPT",
		"OPENCODE_DISABLE_CLAUDE_CODE", "OPENCODE_DISABLE_CLAUDE_CODE_SKILLS":
		return true
	}
	return false
}
