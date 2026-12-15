// Tests of the switch: the same bot code run on each harness New starts,
// against stand-ins for their agents, answered alike
// (docs/botkit-design.md, acceptance criterion 24).

package harness_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
	"github.com/diagramtale/botropolis-botkit/agent/harness"
	"github.com/diagramtale/botropolis-botkit/internal/agentfake"
)

// TestMain plays an agent when a harness started this test binary as one.
func TestMain(suite *testing.M) {
	var code int
	var played bool
	code, played = agentfake.Run(os.Args[1:])
	if played {
		os.Exit(code)
	}
	os.Exit(suite.Run())
}

// askOnce is a bot's code, naming no harness: it starts a locked-down
// session in folder on starter, asks it question, and stops it.
func askOnce(starter agent.Starter, folder string, question string) (string, error) {
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		WorkingFolder: folder,
		Instructions:  "You are a bot.",
		LockedDown:    true,
	})
	if err != nil {
		return "", err
	}
	defer session.Stop()
	var turn agent.Turn
	turn, err = session.Ask("a person", question, nil)
	if err != nil {
		return "", err
	}
	if turn.Failed {
		return "", errors.New("the turn failed")
	}
	return turn.Text, nil
}

// agentOf is the agent a stand-in plays for the harness name.
var agentOf map[string]string = map[string]string{harness.ClaudeCode: agentfake.ClaudeCode, harness.OpenCode: agentfake.OpenCode}

// TestTheSameBotCodeRunsOnEveryHarnessWithTheSameAnswer runs askOnce on
// each harness New starts, its agent played by a stand-in.
func TestTheSameBotCodeRunsOnEveryHarnessWithTheSameAnswer(test *testing.T) {
	var name string
	for _, name = range harness.Names() {
		var starter agent.Starter
		var err error
		starter, err = harness.New(name, harness.Options{
			Launchers: agentfake.Launchers{Agent: agentOf[name]},
			Folder:    test.TempDir(),
		})
		if err != nil {
			test.Fatalf("%s: %v", name, err)
		}
		var folder string = filepath.Join(test.TempDir(), "ada")
		if err = os.Mkdir(folder, 0o700); err != nil {
			test.Fatal(err)
		}
		var answer string
		answer, err = askOnce(starter, folder, "What is two and two?")
		if err != nil {
			test.Fatalf("%s: %v", name, err)
		}
		if answer != agentfake.Answer(folder, "What is two and two?") {
			test.Errorf("%s answered %q", name, answer)
		}
	}
}

// TestAnUnknownHarnessIsRefused names a harness botkit has not.
func TestAnUnknownHarnessIsRefused(test *testing.T) {
	var err error
	_, err = harness.New("aider", harness.Options{})
	if !errors.Is(err, harness.ErrUnknown) {
		test.Errorf("aider: %v, want ErrUnknown", err)
	}
	_, err = harness.New("", harness.Options{})
	if !errors.Is(err, harness.ErrUnknown) {
		test.Errorf("no name: %v, want ErrUnknown", err)
	}
}

// TestCodexIsRefusedUntilItIsBuilt names the harness still to come.
func TestCodexIsRefusedUntilItIsBuilt(test *testing.T) {
	var err error
	_, err = harness.New(harness.Codex, harness.Options{})
	if !errors.Is(err, harness.ErrNotBuilt) {
		test.Errorf("codex: %v, want ErrNotBuilt", err)
	}
}

// modulePath is the module's import path.
const modulePath string = "github.com/diagramtale/botropolis-botkit"

// harnessPackages are the import paths of the harnesses' own packages.
var harnessPackages []string = []string{
	"github.com/diagramtale/botropolis-botkit/agent/claudecode",
	"github.com/diagramtale/botropolis-botkit/agent/opencode",
	"github.com/diagramtale/botropolis-botkit/agent/codex",
}

// TestNoCodeOutsideTheSwitchImportsAHarness reads every Go file of the
// module but agent/harness's and checks none imports a harness's package,
// a harness's own files and tests aside.
func TestNoCodeOutsideTheSwitchImportsAHarness(test *testing.T) {
	var root string = filepath.Join("..", "..")
	var visit fs.WalkDirFunc = func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (path == filepath.Join(root, "agent", "harness") || (strings.HasPrefix(entry.Name(), ".") && path != root)) {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		var file *ast.File
		file, err = parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		var imported *ast.ImportSpec
		for _, imported = range file.Imports {
			var importPath string
			importPath, err = strconv.Unquote(imported.Path.Value)
			if err != nil {
				return err
			}
			var relative string
			relative, err = filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			var ownPackage string = modulePath + "/" + filepath.ToSlash(relative)
			if slices.Contains(harnessPackages, importPath) && !strings.HasPrefix(ownPackage+"/", importPath+"/") {
				test.Errorf("%s imports %s: a bot names its harness only through agent/harness", path, importPath)
			}
		}
		return nil
	}
	var err error = filepath.WalkDir(root, visit)
	if err != nil {
		test.Fatal(err)
	}
}
