// A lean session (BotDevTeam's docs/token-efficiency-design.md §B): a bot's
// Claude Code session starts without what its launcher
// profile loads that a bot never uses — its plugins with their skills and
// hooks, its own CLAUDE.md and rules, and auto memory — while the
// profile's other settings, hooks, environment and MCP servers, and the
// working folder's CLAUDE.md, still load. Which MCP servers load is the
// session's StrictMCP (BotDevTeam's docs/session-mcp-config-design.md).

package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// pluginListTimeout bounds `<launcher> plugin list --json`, run at each
// lean session's start.
const pluginListTimeout time.Duration = 30 * time.Second

// PluginLister lists the plugins a launcher's profile turns on.
type PluginLister interface {
	// EnabledPlugins returns the ids of the plugins launcher's profile
	// turns on, sorted, listed in folder with environment.
	EnabledPlugins(launcher string, folder string, environment []string) ([]string, error)
}

// LauncherPlugins lists them with `<launcher> plugin list --json`, the
// launcher resolved by Launchers (nil is agent.PlainLaunchers).
type LauncherPlugins struct {
	Launchers agent.Launchers
}

// EnabledPlugins runs `<launcher> plugin list --json` in folder and returns
// the ids of the plugins it reports enabled, sorted.
func (plugins LauncherPlugins) EnabledPlugins(launcherName string, folder string, environment []string) ([]string, error) {
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), pluginListTimeout)
	defer cancel()
	var program string = programOf(agent.LaunchersOr(plugins.Launchers), launcherName)
	var command *exec.Cmd = exec.CommandContext(callContext, program, "plugin", "list", "--json")
	command.Dir = folder
	command.Env = environment
	var output []byte
	var err error
	output, err = command.Output()
	if err != nil {
		return nil, fmt.Errorf("running %s plugin list --json: %w", launcherName, err)
	}
	return enabledPlugins(output)
}

// isStrict tells whether request starts with --strict-mcp-config of its
// own: StrictMCP, not LockedDown (which passes it itself), and on a
// launcher that is not a Codex one.
func isStrict(request agent.SessionRequest, launchers agent.Launchers) bool {
	return request.StrictMCP && !request.LockedDown && !(launchers.Provider(request.Launcher) == agent.ProviderCodex)
}

// isLean tells whether request starts lean: Lean, not LockedDown, and on
// a launcher that is not a Codex one.
func isLean(request agent.SessionRequest, launchers agent.Launchers) bool {
	return request.Lean && !request.LockedDown && !(launchers.Provider(request.Launcher) == agent.ProviderCodex)
}

// leanSessionSettings are a lean session's settings: those that turn off the
// profile's plugins, its own CLAUDE.md and rules, and auto memory. When
// its plugins cannot be listed they stay on, and request's OnWarning is
// told so; the rest still applies.
func leanSessionSettings(request agent.SessionRequest, environment []string, plugins PluginLister) (map[string]any, error) {
	var enabled []string
	var err error
	enabled, err = plugins.EnabledPlugins(request.Launcher, request.WorkingFolder, environment)
	if err != nil {
		var warning string = fmt.Sprintf("This session started with its Claude profile's plugins still on, "+
			"as they could not be listed them to turn them off: %v", err)
		log.Printf("claude: %s", warning)
		if request.OnWarning != nil {
			request.OnWarning(warning)
		}
		enabled = nil
	}
	var home string
	home, err = os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("claude: the home folder, for a lean session's settings: %w", err)
	}
	return leanSettings(enabled, home), nil
}

// leanSettings is the --settings of a lean session: each of plugins turned
// off, auto memory off, and every CLAUDE.md and rule under a profile
// folder in home (~/.claude, ~/.claude-cobble and the like) left out.
func leanSettings(plugins []string, home string) map[string]any {
	var enabled map[string]bool = map[string]bool{}
	var plugin string
	for _, plugin = range plugins {
		enabled[plugin] = false
	}
	return map[string]any{
		"enabledPlugins":    enabled,
		"autoMemoryEnabled": false,
		"claudeMdExcludes":  []string{filepath.Join(home, ".claude*") + "/**"},
	}
}

// hasBashGuard tells whether request's session runs its BashGuard: one
// set, on a session not LockedDown, on a launcher that is not a Codex one.
func hasBashGuard(request agent.SessionRequest, launchers agent.Launchers) bool {
	return len(request.BashGuard) > 0 && !request.LockedDown && !(launchers.Provider(request.Launcher) == agent.ProviderCodex)
}

// bashGuardHooks is the hooks setting that runs guard, a command line, as
// a PreToolUse hook on every Bash call (BotDevTeam's docs/github-watches-design.md §3).
func bashGuardHooks(guard []string) map[string]any {
	var quoted []string = make([]string, 0, len(guard))
	var word string
	for _, word = range guard {
		quoted = append(quoted, shellQuoted(word))
	}
	return map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": "Bash",
		"hooks":   []any{map[string]any{"type": "command", "command": strings.Join(quoted, " ")}},
	}}}
}

// shellQuoted is word quoted for sh, as a hook's command is run by a shell.
func shellQuoted(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// settingsArguments are the session's --settings: lean's, when lean, and
// the BashGuard's hook, when it has one; none when neither.
func settingsArguments(request agent.SessionRequest, environment []string, plugins PluginLister,
	launchers agent.Launchers) ([]string, error) {
	var settings map[string]any = map[string]any{}
	if isLean(request, launchers) {
		var lean map[string]any
		var err error
		lean, err = leanSessionSettings(request, environment, plugins)
		if err != nil {
			return nil, err
		}
		var key string
		var value any
		for key, value = range lean {
			settings[key] = value
		}
	}
	if hasBashGuard(request, launchers) {
		settings["hooks"] = bashGuardHooks(request.BashGuard)
	}
	if len(settings) == 0 {
		return nil, nil
	}
	var encoded []byte
	var err error
	encoded, err = json.Marshal(settings)
	if err != nil {
		return nil, fmt.Errorf("claude: encoding the session's settings: %w", err)
	}
	return []string{"--settings", string(encoded)}, nil
}

// enabledPlugins reads `plugin list --json`'s output: the ids of the
// plugins enabled, sorted.
func enabledPlugins(output []byte) ([]string, error) {
	var listed []struct {
		Identifier string `json:"id"`
		Enabled    bool   `json:"enabled"`
	}
	var err error = json.Unmarshal(output, &listed)
	if err != nil {
		return nil, fmt.Errorf("reading plugin list --json: %w", err)
	}
	var ids []string
	var plugin struct {
		Identifier string `json:"id"`
		Enabled    bool   `json:"enabled"`
	}
	for _, plugin = range listed {
		if plugin.Enabled && plugin.Identifier != "" {
			ids = append(ids, plugin.Identifier)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
