// What runs a request's Launcher: the program and environment a harness
// starts, and which harness the launcher is for (docs/botkit-design.md
// §Agent harnesses, The contract).

package agent

import (
	"path/filepath"
	"strings"
)

// The harnesses a launcher is for, as Launchers.Provider names them.
const (
	ProviderClaude   string = "claude"
	ProviderCodex    string = "codex"
	ProviderOpenCode string = "opencode"
)

// Launchers resolves a request's Launcher into what runs it. the provider gives
// one from its profile launchers (kept launchers, their folders and
// environment); a bot gives none, and its starters use PlainLaunchers.
type Launchers interface {
	// Command is the program to run for launcher, by name or path; empty
	// when launcher is empty, so the harness runs its own program.
	Command(launcher string) string
	// Environment is base as launcher's sessions run in it.
	Environment(launcher string, base []string) []string
	// Provider is the harness launcher runs: ProviderClaude, ProviderCodex,
	// ProviderOpenCode, or empty when it cannot be told.
	Provider(launcher string) string
}

// PlainLaunchers runs a launcher as the program it names, in the
// environment given, and tells its harness from its name alone: claude,
// codex and opencode, or a name beginning with one of them and a dash
// (claude-cobble).
type PlainLaunchers struct{}

// Command is launcher itself.
func (PlainLaunchers) Command(launcher string) string { return launcher }

// Environment is base unchanged.
func (PlainLaunchers) Environment(launcher string, base []string) []string { return base }

// Provider is read from launcher's name.
func (PlainLaunchers) Provider(launcher string) string {
	var name string = filepath.Base(launcher)
	var provider string
	for _, provider = range []string{ProviderClaude, ProviderCodex, ProviderOpenCode} {
		if name == provider || strings.HasPrefix(name, provider+"-") {
			return provider
		}
	}
	return ""
}

// LaunchersOr is launchers, or PlainLaunchers when it is nil.
func LaunchersOr(launchers Launchers) Launchers {
	if launchers == nil {
		return PlainLaunchers{}
	}
	return launchers
}
