// The per-bot OpenCode configuration: the tool server with the bot's
// environment, the bot's further MCP servers, the model, the bot's
// instructions, and the permissions that auto-approve a bot's tools, refuse
// what its BashGuard refuses, or lock a session down. It is written under
// the provider's folder, never in the bot's worktree (AC7, AC8, AC16;
// BotDevTeam's docs/opencode-harness-design.md §The bot's tools).

package opencode

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// The names inside a session's configuration folder.
const (
	// configurationFolderName is the folder under the provider's folder that
	// holds every session's configuration.
	configurationFolderName string = "opencode"
	// configurationFileName is the configuration's name in that folder.
	configurationFileName string = "opencode.json"
	// instructionsFileName is the bot's instructions in that folder.
	instructionsFileName string = "instructions.md"
	// configurationDirectoryName is the empty folder every session reads
	// as its configuration directory, so the machine's global
	// configuration and its MCP servers do not load.
	configurationDirectoryName string = "config"
	// configurationSchema is the schema the written file names.
	configurationSchema string = "https://opencode.ai/config.json"
	// shellAction is the permission action of OpenCode's shell tool.
	shellAction string = "bash"
)

// guardedCommands are the shell commands a BashGuard refuses, as OpenCode
// permission resources matched on the command's text: watching a GitHub
// run or a pull request's checks, and detaching a process
// (BotDevTeam's docs/github-watches-design.md §3). Each is matched anywhere in the
// command, so one inside a pipeline is refused too.
var guardedCommands []string = []string{
	"*gh run watch*",
	"*gh pr checks*--watch*",
	"*nohup *",
	"*disown*",
	"*setsid *",
}

// writtenConfiguration is a session's configuration file, and the empty
// folder the session reads as its configuration directory.
type writtenConfiguration struct {
	Path      string
	ConfigDir string
}

// openCodeConfiguration is the configuration file the provider writes for one
// session.
type openCodeConfiguration struct {
	Schema       string            `json:"$schema"`
	Model        string            `json:"model,omitempty"`
	Instructions []string          `json:"instructions,omitempty"`
	Permissions  []permissionRule  `json:"permissions"`
	MCP          *mcpConfiguration `json:"mcp,omitempty"`
}

// permissionRule is one ordered permission: the last rule matching an
// action and resource decides it.
type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// mcpConfiguration names the session's MCP servers.
type mcpConfiguration struct {
	Servers map[string]mcpServer `json:"servers"`
}

// mcpServer is one MCP server of the session: a local one OpenCode spawns,
// or a remote one it reaches by URL.
type mcpServer struct {
	Type        string            `json:"type"`
	Command     []string          `json:"command,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	Address     string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

// writeConfiguration writes request's configuration in a new folder under
// the provider's folder, and returns the configuration file's path and the empty
// configuration directory the session reads, so the machine's global
// configuration and its MCP servers never load.
func writeConfiguration(rootFolder string, request agent.SessionRequest) (writtenConfiguration, error) {
	var base string = filepath.Join(rootFolder, configurationFolderName)
	var err error
	err = os.MkdirAll(base, 0o700)
	if err != nil {
		return writtenConfiguration{}, fmt.Errorf("opencode: making %s: %w", base, err)
	}
	var folder string
	folder, err = os.MkdirTemp(base, "session-")
	if err != nil {
		return writtenConfiguration{}, fmt.Errorf("opencode: making a configuration folder: %w", err)
	}
	var removeFolder func() = func() {
		removeConfigurationFolder(folder)
	}
	var configDir string = filepath.Join(folder, configurationDirectoryName)
	err = os.Mkdir(configDir, 0o700)
	if err != nil {
		removeFolder()
		return writtenConfiguration{}, fmt.Errorf("opencode: making %s: %w", configDir, err)
	}
	var configuration openCodeConfiguration = openCodeConfiguration{
		Schema:      configurationSchema,
		Model:       request.Model,
		Permissions: permissionsFor(request),
	}
	if strings.TrimSpace(request.Instructions) != "" {
		var instructionsPath string = filepath.Join(folder, instructionsFileName)
		err = os.WriteFile(instructionsPath, []byte(request.Instructions), 0o600)
		if err != nil {
			removeFolder()
			return writtenConfiguration{}, fmt.Errorf("opencode: writing %s: %w", instructionsPath, err)
		}
		configuration.Instructions = []string{instructionsPath}
	}
	var servers map[string]mcpServer = serversFor(request)
	if len(servers) > 0 {
		configuration.MCP = &mcpConfiguration{Servers: servers}
	}
	var encoded []byte
	encoded, err = json.MarshalIndent(configuration, "", "  ")
	if err != nil {
		removeFolder()
		return writtenConfiguration{}, fmt.Errorf("opencode: encoding the configuration: %w", err)
	}
	var path string = filepath.Join(folder, configurationFileName)
	err = os.WriteFile(path, append(encoded, '\n'), 0o600)
	if err != nil {
		removeFolder()
		return writtenConfiguration{}, fmt.Errorf("opencode: writing %s: %w", path, err)
	}
	return writtenConfiguration{Path: path, ConfigDir: configDir}, nil
}

// removeConfigurationFolder removes a session's configuration folder,
// logging what it could not remove.
func removeConfigurationFolder(folder string) {
	var err error = os.RemoveAll(folder)
	if err != nil {
		log.Printf("opencode: removing %s: %v", folder, err)
	}
}

// permissionsFor is the session's permission rules, in order, the last
// matching rule deciding: everything allowed, then the shell commands its
// BashGuard refuses denied; or, locked down, everything denied but the tool
// server's own tools.
func permissionsFor(request agent.SessionRequest) []permissionRule {
	if request.LockedDown {
		var rules []permissionRule = []permissionRule{{Action: "*", Resource: "*", Effect: "deny"}}
		if request.ToolServer != nil && request.ToolServer.Name != "" {
			rules = append(rules, permissionRule{
				Action: request.ToolServer.Name + "_*", Resource: "*", Effect: "allow",
			})
		}
		return rules
	}
	var rules []permissionRule = []permissionRule{{Action: "*", Resource: "*", Effect: "allow"}}
	if len(request.BashGuard) > 0 {
		var command string
		for _, command = range guardedCommands {
			rules = append(rules, permissionRule{Action: shellAction, Resource: command, Effect: "deny"})
		}
	}
	return rules
}

// serversFor is the session's MCP servers: the tool server, spawned with
// the environment the request names so it reads the bot's token, and,
// unless the session is locked down, the request's further servers.
func serversFor(request agent.SessionRequest) map[string]mcpServer {
	var servers map[string]mcpServer = map[string]mcpServer{}
	if !request.LockedDown {
		var names []string
		var name string
		for name = range request.MCPServers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name = range names {
			var server mcpServer
			var err error
			server, err = mcpServerFrom(request.MCPServers[name])
			if err != nil {
				warn(request, fmt.Sprintf("the MCP server %s is left out: %v", name, err))
				continue
			}
			servers[name] = server
		}
	}
	if request.ToolServer != nil {
		var command []string = append([]string{request.ToolServer.Command}, request.ToolServer.Arguments...)
		servers[request.ToolServer.Name] = mcpServer{
			Type:        "local",
			Command:     command,
			Environment: environmentVariables(request.Environment),
			Cwd:         request.WorkingFolder,
		}
	}
	return servers
}

// claudeMCPServer is one MCP server as Claude Code configures it, as
// config.toml's bot_mcp_servers gives it.
type claudeMCPServer struct {
	Address string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

// mcpServerFrom reads one server as Claude Code configures it: one with a
// url is remote, with its headers; one with a command is local, its args
// after it and its env as its environment.
func mcpServerFrom(configured map[string]any) (mcpServer, error) {
	var encoded []byte
	var err error
	encoded, err = json.Marshal(configured)
	if err != nil {
		return mcpServer{}, fmt.Errorf("reading it: %w", err)
	}
	var read claudeMCPServer
	err = json.Unmarshal(encoded, &read)
	if err != nil {
		return mcpServer{}, fmt.Errorf("reading it: %w", err)
	}
	if strings.TrimSpace(read.Address) != "" {
		return mcpServer{Type: "remote", Address: strings.TrimSpace(read.Address), Headers: read.Headers}, nil
	}
	if strings.TrimSpace(read.Command) == "" {
		return mcpServer{}, fmt.Errorf("it has neither a url nor a command")
	}
	var commandLine []string = append([]string{read.Command}, read.Args...)
	return mcpServer{Type: "local", Command: commandLine, Environment: read.Env}, nil
}

// warn tells the request's OnWarning what starting could not do as asked.
func warn(request agent.SessionRequest, warning string) {
	if request.OnWarning != nil {
		request.OnWarning(warning)
		return
	}
	log.Printf("opencode: %s", warning)
}

// environmentVariables reads NAME=value entries into a map, leaving out an
// entry with no name.
func environmentVariables(entries []string) map[string]string {
	var variables map[string]string = map[string]string{}
	var entry string
	for _, entry = range entries {
		var name string
		var value string
		var found bool
		name, value, found = strings.Cut(entry, "=")
		if !found || name == "" {
			continue
		}
		variables[name] = value
	}
	return variables
}
