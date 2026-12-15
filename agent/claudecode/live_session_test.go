// A test against real Claude Code, run only when BOTKIT_LIVE_LAUNCHER names a
// launcher: it spends the account's usage, so it is not part of `make check`.
//
//	BOTKIT_LIVE_LAUNCHER=claude-cobble go test ./agent/claudecode -run Live
//
// Each test removes the Claude Code project folder its sessions made, found
// through /proc (Linux only) in the environment of the Claude Code process,
// whose launcher sets CLAUDE_CONFIG_DIR. Where it cannot be found (not Linux,
// or a launcher that sets no CLAUDE_CONFIG_DIR), the test says so in its log
// and leaves the folder; it does not fail for it.

package claudecode_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/agent/claudecode"
)

// TestLiveASessionAnswersSwitchesModelAndContinues checks live a session
// answers switches model and continues.
func TestLiveASessionAnswersSwitchesModelAndContinues(test *testing.T) {
	var launcher string = os.Getenv("BOTKIT_LIVE_LAUNCHER")
	if launcher == "" {
		test.Skip("BOTKIT_LIVE_LAUNCHER is not set")
	}
	var folder string = test.TempDir()
	var request agent.SessionRequest = agent.SessionRequest{
		Launcher:      launcher,
		WorkingFolder: folder,
		Instructions:  "Answer in one word.",
		Continue:      true,
	}
	var session agent.Session
	var err error
	session, err = claudecode.ClaudeStarter{}.Start(request)
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var model string
	model, err = session.SwitchModel(callContext, "haiku")
	if err != nil {
		test.Fatalf("SwitchModel: %v", err)
	}
	if !strings.Contains(model, "haiku") {
		test.Errorf("SwitchModel reported %q", model)
	}
	var turn agent.Turn
	turn, err = session.Ask("test", "Reply with the word pong.", nil)
	if err != nil || turn.Failed || !strings.Contains(strings.ToLower(turn.Text), "pong") {
		test.Fatalf("Ask = %+v, %v", turn, err)
	}
	// Found once Claude Code has answered, so its own process is the one
	// working in the folder.
	removeWhenDone(test, claudeProjectFolder(test, folder))
	var status agent.Status = session.Status()
	if status.ContextTokens == 0 || status.ContextWindow == 0 || !strings.Contains(status.Model, "haiku") {
		test.Errorf("Status = %+v", status)
	}
	session.Stop()

	session, err = claudecode.ClaudeStarter{}.Start(request)
	if err != nil {
		test.Fatalf("Start again: %v", err)
	}
	defer session.Stop()
	turn, err = session.Ask("test", "Which word did you reply with before? One word.", nil)
	if err != nil || !strings.Contains(strings.ToLower(turn.Text), "pong") {
		test.Errorf("the continued session answered %+v, %v; want it to remember pong", turn, err)
	}
}

// TestLiveClaudeCodeTellsWhetherTheConversationASessionContinuesHoldsAnything
// checks live Claude Code tells whether the conversation a session
// continues holds anything.
func TestLiveClaudeCodeTellsWhetherTheConversationASessionContinuesHoldsAnything(test *testing.T) {
	var launcher string = os.Getenv("BOTKIT_LIVE_LAUNCHER")
	if launcher == "" {
		test.Skip("BOTKIT_LIVE_LAUNCHER is not set")
	}
	var folder string = test.TempDir()
	var request agent.SessionRequest = agent.SessionRequest{
		Launcher: launcher, WorkingFolder: folder, Instructions: "Answer in one word.", Continue: true,
	}
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var projectFolder string
	var projectFolderLooked bool
	var hasConversation func(when string) bool = func(when string) bool {
		var session agent.Session
		var err error
		session, err = claudecode.ClaudeStarter{}.Start(request)
		if err != nil {
			test.Fatalf("Start, %s: %v", when, err)
		}
		defer session.Stop()
		var has bool
		has, err = session.(agent.ConversationChecker).HasConversation(callContext)
		if err != nil {
			test.Fatalf("HasConversation, %s: %v", when, err)
		}
		if !projectFolderLooked {
			projectFolderLooked = true
			projectFolder = claudeProjectFolder(test, folder)
			removeWhenDone(test, projectFolder)
		}
		if !has {
			_, err = session.SwitchModel(callContext, "haiku")
			if err != nil {
				test.Fatalf("SwitchModel, %s: %v", when, err)
			}
			var turn agent.Turn
			turn, err = session.Ask("test", "Reply with the word pong.", nil)
			if err != nil || turn.Failed {
				test.Fatalf("Ask, %s = %+v, %v", when, turn, err)
			}
		}
		return has
	}
	if hasConversation("in a folder no session ran in") {
		test.Fatal("a --continue with no conversation to continue was reported holding one")
	}
	if !hasConversation("after a turn") {
		test.Error("a --continue resuming a conversation was reported holding none")
	}
	var err error
	if projectFolder != "" {
		_, err = os.Stat(projectFolder)
		if err != nil {
			test.Errorf("Claude Code kept no project folder for the conversation at %s: %v", projectFolder, err)
		}
	}
	// The folder made again: Claude Code keeps the conversation outside it.
	err = os.RemoveAll(folder)
	if err == nil {
		err = os.Mkdir(folder, 0o700)
	}
	if err != nil {
		test.Fatalf("making the folder again: %v", err)
	}
	if !hasConversation("with the folder made again") {
		test.Error("a --continue in a folder made again was reported holding no conversation, though Claude Code resumes it")
	}
}

// removeWhenDone removes projectFolder, a Claude Code project folder a test's
// sessions made, when the test ends. The test's working folder is a new
// temporary one, so nothing else was kept there. An empty projectFolder,
// one that could not be found, removes nothing.
func removeWhenDone(test *testing.T, projectFolder string) {
	if projectFolder == "" {
		return
	}
	var remove func() = func() {
		var err error = os.RemoveAll(projectFolder)
		if err != nil {
			test.Errorf("removing the Claude Code project folder %s: %v", projectFolder, err)
		}
	}
	test.Cleanup(remove)
}

// claudeProjectFolder is where the running Claude Code session working in
// workingFolder keeps its conversation: projects/ under the CLAUDE_CONFIG_DIR
// its launcher set, then workingFolder's path, symbolic links resolved, with
// every character that is not a letter or digit replaced by a dash. The
// launcher sets CLAUDE_CONFIG_DIR itself, so it is read from the environment
// of the Claude Code process, found by its working folder in /proc. It is ""
// where that cannot be done (no /proc, or no CLAUDE_CONFIG_DIR set), with the
// reason in the test's log.
func claudeProjectFolder(test *testing.T, workingFolder string) string {
	test.Helper()
	var resolved string
	var err error
	resolved, err = filepath.EvalSymlinks(workingFolder)
	if err != nil {
		test.Logf("leaving the Claude Code project folder: resolving %s: %v", workingFolder, err)
		return ""
	}
	var processes []string
	processes, err = filepath.Glob("/proc/[0-9]*")
	if err != nil || len(processes) == 0 {
		test.Logf("leaving the Claude Code project folder: no /proc to find Claude Code's CLAUDE_CONFIG_DIR in")
		return ""
	}
	var configFolder string
	var process string
	for _, process = range processes {
		var processFolder string
		processFolder, err = os.Readlink(filepath.Join(process, "cwd"))
		if err != nil || processFolder != resolved {
			continue
		}
		var environment []byte
		environment, err = os.ReadFile(filepath.Join(process, "environ"))
		if err != nil {
			continue
		}
		var variable string
		for _, variable = range strings.Split(string(environment), "\x00") {
			var value string
			var found bool
			if value, found = strings.CutPrefix(variable, "CLAUDE_CONFIG_DIR="); found {
				configFolder = value
			}
		}
	}
	if configFolder == "" {
		test.Logf("leaving the Claude Code project folder: no Claude Code process working in %s has CLAUDE_CONFIG_DIR set", resolved)
		return ""
	}
	var dashForOthers func(character rune) rune = func(character rune) rune {
		if character < unicode.MaxASCII && (unicode.IsLetter(character) || unicode.IsDigit(character)) {
			return character
		}
		return '-'
	}
	return filepath.Join(configFolder, "projects", strings.Map(dashForOthers, resolved))
}
