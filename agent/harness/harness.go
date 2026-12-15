// The switch between harnesses: a harness's name, as a bot's
// configuration gives it, turned into its starter.

// Package harness picks the agent harness a bot runs on by its name, so a
// bot's code names no harness and its configuration switches between them
// (docs/botkit-design.md §Agent harnesses, Switching):
//
//	var starter agent.Starter
//	starter, err = harness.New(configuration.Harness, harness.Options{})
//
// It is the one package that names the harnesses.
package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/agent/claudecode"
	"github.com/diagramtale/botropolis-botkit/agent/codex"
	"github.com/diagramtale/botropolis-botkit/agent/opencode"
)

// The harnesses' names, as a bot's configuration gives them.
const (
	// ClaudeCode runs Claude Code, `claude -p` (agent/claudecode).
	ClaudeCode string = "claude-code"
	// OpenCode runs OpenCode, `opencode serve` (agent/opencode).
	OpenCode string = "opencode"
	// Codex runs Codex, `codex app-server` (agent/codex).
	Codex string = "codex"
)

// ErrUnknown is the error for a name that is no harness.
var ErrUnknown error = errors.New("no such agent harness")

// Options are what a harness may need beside the session's request; every
// one may be left out.
type Options struct {
	// Launchers resolves a request's Launcher into the command and
	// environment that run it; nil runs the launcher as a program by name
	// or path, or the harness's own program when the launcher is empty.
	Launchers agent.Launchers
	// Folder is where OpenCode writes each session's configuration, in a
	// folder of its own; empty is botkit-opencode in the system's
	// temporary folder. Other harnesses write none.
	Folder string
	// SecretKey, when set, is the Anthropic key every Claude Code session
	// runs on; empty, a session runs on its launcher's own sign-in. Codex
	// and OpenCode sessions run on their own sign-ins, which a bot points
	// at through a request's Environment (CODEX_HOME, XDG_DATA_HOME).
	SecretKey string
}

// Names are the harnesses New starts, in the order they were built.
func Names() []string {
	return []string{ClaudeCode, OpenCode, Codex}
}

// New is the starter of the harness name names, configured by options.
func New(name string, options Options) (agent.Starter, error) {
	switch name {
	case ClaudeCode:
		return claudecode.ClaudeStarter{Launchers: options.Launchers, SecretKey: options.SecretKey}, nil
	case OpenCode:
		var folder string = options.Folder
		if folder == "" {
			folder = filepath.Join(os.TempDir(), "botkit-opencode")
		}
		return opencode.OpenCodeStarter{Folder: folder, Launchers: options.Launchers}, nil
	case Codex:
		return codex.CodexStarter{Launchers: options.Launchers}, nil
	}
	return nil, fmt.Errorf("%q, not one of %v: %w", name, Names(), ErrUnknown)
}
