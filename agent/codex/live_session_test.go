// A test against real Codex, run only when BOTKIT_LIVE_CODEX names a
// launcher: it spends the account's usage, so it is not part of `make
// check`.
//
//	BOTKIT_LIVE_CODEX=codex go test ./agent/codex -run Live

package codex

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestLiveASessionAnswersOneQuestion asks a real, locked-down Codex
// session one question.
func TestLiveASessionAnswersOneQuestion(test *testing.T) {
	var launcher string = os.Getenv("BOTKIT_LIVE_CODEX")
	if launcher == "" {
		test.Skip("BOTKIT_LIVE_CODEX names no launcher")
	}
	var session agent.Session
	var err error
	session, err = CodexStarter{}.Start(agent.SessionRequest{
		Launcher:      launcher,
		WorkingFolder: test.TempDir(),
		Instructions:  "You are a terse bot.",
		LockedDown:    true,
	})
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	defer session.Stop()
	var turn agent.Turn
	turn, err = session.Ask("live", "Reply with the single word PONG and nothing else.", nil)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	if turn.Failed || !strings.Contains(strings.ToUpper(turn.Text), "PONG") {
		test.Errorf("the turn is %+v", turn)
	}
	var status agent.Status = session.Status()
	if status.SessionIdentifier == "" || status.Model == "" {
		test.Errorf("the status is %+v", status)
	}
	test.Logf("answered %q on %s, %d of %d context tokens", turn.Text, status.Model, status.ContextTokens, status.ContextWindow)
}

// TestLiveALockedDownSessionLoadsOnlyItsToolServer starts a locked-down
// session on a Codex home whose config.toml has an MCP server of its own,
// and checks only the tool server starts and runs: the machine's is
// listed, if at all, as disabled.
func TestLiveALockedDownSessionLoadsOnlyItsToolServer(test *testing.T) {
	var launcher string = os.Getenv("BOTKIT_LIVE_CODEX")
	if launcher == "" {
		test.Skip("BOTKIT_LIVE_CODEX names no launcher")
	}
	var home string = test.TempDir()
	var program string = filepath.Join(home, "mcp-server")
	var err error = os.WriteFile(program, []byte(minimalServer), 0o700)
	if err != nil {
		test.Fatal(err)
	}
	err = os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.machine]\ncommand = \""+program+"\"\nargs = [\""+filepath.Join(home, "machine-started")+"\"]\n"), 0o600)
	if err != nil {
		test.Fatal(err)
	}
	var session agent.Session
	session, err = CodexStarter{}.Start(agent.SessionRequest{
		Launcher:      launcher,
		WorkingFolder: test.TempDir(),
		LockedDown:    true,
		ToolServer:    &agent.ToolServer{Name: "botropolis", Command: program, Arguments: []string{filepath.Join(home, "tool-started")}},
		Environment:   []string{"CODEX_HOME=" + home},
	})
	if err != nil {
		test.Fatalf("Start: %v", err)
	}
	defer session.Stop()
	var servers []agent.MCPServer
	servers, err = session.(agent.MCPSignIn).MCPServers(context.Background())
	if err != nil {
		test.Fatalf("MCPServers: %v", err)
	}
	var running []string
	var server agent.MCPServer
	for _, server = range servers {
		if server.Problem != "disabled" {
			running = append(running, server.Name)
		}
	}
	if !slices.Equal(running, []string{"botropolis"}) {
		test.Errorf("the locked-down session runs %v (%+v), want the tool server alone", running, servers)
	}
	_, err = os.Stat(filepath.Join(home, "machine-started"))
	if err == nil {
		test.Error("the machine's own MCP server was started")
	}
	_, err = os.Stat(filepath.Join(home, "tool-started"))
	if err != nil {
		test.Errorf("the tool server was not started: %v", err)
	}
}

// minimalServer is an MCP server on standard input and output with no
// tools: it answers initialize and tools/list, and nothing else. It
// creates the file its argument names when it starts.
const minimalServer string = `#!/usr/bin/env python3
import json, sys
open(sys.argv[1], "w").close()
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    if request["method"] == "initialize":
        result = {"protocolVersion": request["params"]["protocolVersion"], "capabilities": {"tools": {}},
                  "serverInfo": {"name": "minimal", "version": "1"}}
    elif request["method"] == "tools/list":
        result = {"tools": []}
    else:
        result = {}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
`
