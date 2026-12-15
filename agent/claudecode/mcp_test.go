// Tests of the MCP control requests, against a stand-in for Claude Code that
// answers each request as Claude Code 2.1.332 did when measured on
// 2026-11-29 (mcp.go).

package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// mcpStandIn answers a session's control requests through answer, keeping
// the subtype and server of each request in order.
type mcpStandIn struct {
	mutex    sync.Mutex
	requests []string
	sent     []map[string]any
}

// asked are the requests answered so far, each "subtype server".
func (standIn *mcpStandIn) asked() []string {
	standIn.mutex.Lock()
	defer standIn.mutex.Unlock()
	return slices.Clone(standIn.requests)
}

// newMCPSession is a session whose control requests answer answers: given
// a request, the response object on success, or an error text.
func newMCPSession(test *testing.T, answer func(request map[string]any) (any, string)) (*ClaudeSession, *mcpStandIn) {
	var told []bool
	var session *ClaudeSession = newSessionTelling(&told)
	standInProcess(test, session)
	var requestsRead *io.PipeReader
	var requestsWritten *io.PipeWriter
	requestsRead, requestsWritten = io.Pipe()
	var framesRead *io.PipeReader
	var framesWritten *io.PipeWriter
	framesRead, framesWritten = io.Pipe()
	session.input = requestsWritten
	var standIn *mcpStandIn = &mcpStandIn{}
	var serve func() = func() {
		var scanner *bufio.Scanner = bufio.NewScanner(requestsRead)
		for scanner.Scan() {
			var line struct {
				RequestIdentifier string         `json:"request_id"`
				Request           map[string]any `json:"request"`
			}
			if json.Unmarshal(scanner.Bytes(), &line) != nil {
				continue
			}
			var server string
			server, _ = line.Request["serverName"].(string)
			standIn.mutex.Lock()
			standIn.requests = append(standIn.requests, strings.TrimSpace(line.Request["subtype"].(string)+" "+server))
			standIn.sent = append(standIn.sent, line.Request)
			standIn.mutex.Unlock()
			var response any
			var refusal string
			response, refusal = answer(line.Request)
			var inner map[string]any = map[string]any{"subtype": "success", "request_id": line.RequestIdentifier, "response": response}
			if refusal != "" {
				inner = map[string]any{"subtype": "error", "request_id": line.RequestIdentifier, "error": refusal}
			}
			var encoded []byte
			encoded, _ = json.Marshal(map[string]any{"type": "control_response", "response": inner})
			framesWritten.Write(append(encoded, '\n'))
		}
	}
	go serve()
	var read func() = func() { session.readFrames(framesRead) }
	go read()
	var closePipes func() = func() {
		requestsWritten.Close()
		framesWritten.Close()
	}
	test.Cleanup(closePipes)
	return session, standIn
}

// listing is an mcp_status answer, as Claude Code gives it, of these
// servers, each a name, a status, its scope and its tool count.
func listing(servers ...[4]string) map[string]any {
	var listed []map[string]any
	var server [4]string
	for _, server = range servers {
		var entry map[string]any = map[string]any{"name": server[0], "status": server[1], "scope": server[2],
			"config": map[string]any{"type": "http"}}
		if server[3] != "" {
			var tools []map[string]string
			var index int
			for index = 0; index < len(server[3]); index++ {
				tools = append(tools, map[string]string{"name": "tool"})
			}
			entry["tools"] = tools
		}
		if server[1] == "failed" {
			entry["error"] = "Connection closed"
		}
		listed = append(listed, entry)
	}
	return map[string]any{"mcpServers": listed}
}

func testContext(test *testing.T) context.Context {
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	test.Cleanup(cancel)
	return callContext
}

// Each server is listed connected with its tools, signed out, or with
// Claude Code's status and error; claude.ai connectors are left out.
func TestTheListingTellsEachServersStateAndLeavesClaudeAIConnectorsOut(test *testing.T) {
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		return listing([4]string{"devteam", "connected", "dynamic", "xxx"}, [4]string{"diagramtale", "needs-auth", "local", ""},
			[4]string{"broken", "failed", "user", ""}, [4]string{"claude.ai Claude Docs", "connected", "claudeai", "xx"}), ""
	}
	var session *ClaudeSession
	session, _ = newMCPSession(test, answer)
	var servers []agent.MCPServer
	var err error
	servers, err = session.MCPServers(testContext(test))
	if err != nil {
		test.Fatalf("MCPServers: %v", err)
	}
	var want []agent.MCPServer = []agent.MCPServer{
		{Name: "devteam", Connected: true, Tools: 3},
		{Name: "diagramtale", SignedOut: true},
		{Name: "broken", Problem: "failed: Connection closed"},
	}
	if !slices.Equal(servers, want) {
		test.Errorf("MCPServers = %+v; want %+v", servers, want)
	}
}

// A reconnect asks mcp_reconnect for the server, then lists it.
func TestAReconnectAsksForTheServerAndAnswersItAsThenListed(test *testing.T) {
	var reconnected bool
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		switch request["subtype"] {
		case "mcp_reconnect":
			reconnected = true
			return map[string]any{}, ""
		case "mcp_status":
			if reconnected {
				return listing([4]string{"diagramtale", "connected", "local", "xxxxx"}), ""
			}
			return listing([4]string{"diagramtale", "failed", "local", ""}), ""
		}
		return nil, "unexpected"
	}
	var session *ClaudeSession
	var standIn *mcpStandIn
	session, standIn = newMCPSession(test, answer)
	var server agent.MCPServer
	var err error
	server, err = session.ReconnectMCP(testContext(test), "diagramtale")
	if err != nil || !server.Connected || server.Tools != 5 {
		test.Errorf("ReconnectMCP = %+v, %v; want diagramtale connected with 5 tools", server, err)
	}
	if !slices.Equal(standIn.asked(), []string{"mcp_reconnect diagramtale", "mcp_status"}) {
		test.Errorf("asked %v", standIn.asked())
	}
}

// A refused reconnect of a server whose listing gives no reason is told
// as its problem, not as an error.
func TestARefusedReconnectIsTheServersProblem(test *testing.T) {
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		if request["subtype"] == "mcp_reconnect" {
			return nil, "Timed out"
		}
		return listing([4]string{"diagramtale", "pending", "local", ""}), ""
	}
	var session *ClaudeSession
	session, _ = newMCPSession(test, answer)
	var server agent.MCPServer
	var err error
	server, err = session.ReconnectMCP(testContext(test), "diagramtale")
	if err != nil || server.Connected || server.Problem != "pending" {
		test.Errorf("ReconnectMCP = %+v, %v; want it not connected, its problem the listing's", server, err)
	}
}

// signInCase is what mcp_authenticate answers, and what StartMCPLogin
// should make of it.
type signInCase struct {
	name     string
	response map[string]any
	address  string
	fails    bool
}

// A sign-in answers the address to authorise at; one needing no action
// answers none; one with nothing to hand back is an error.
func TestASignInAnswersTheAddressOrNoneWhenSignedInAlready(test *testing.T) {
	var cases []signInCase = []signInCase{
		{"address", map[string]any{"authUrl": "https://auth.example/authorize?x=1", "requiresUserAction": true, "callbackExpected": true},
			"https://auth.example/authorize?x=1", false},
		{"signed in already", map[string]any{"requiresUserAction": false}, "", false},
		{"nothing to hand back", map[string]any{"authUrl": "https://claude.ai/x", "requiresUserAction": true, "callbackExpected": false}, "", true},
	}
	var each signInCase
	for _, each = range cases {
		var response map[string]any = each.response
		var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) { return response, "" }
		var session *ClaudeSession
		var standIn *mcpStandIn
		session, standIn = newMCPSession(test, answer)
		var address string
		var err error
		address, err = session.StartMCPLogin(testContext(test), "diagramtale")
		if address != each.address || (err != nil) != each.fails {
			test.Errorf("%s: StartMCPLogin = %q, %v", each.name, address, err)
		}
		if !slices.Equal(standIn.asked(), []string{"mcp_authenticate diagramtale"}) {
			test.Errorf("%s: asked %v", each.name, standIn.asked())
		}
	}
}

// The address handed back goes to the server the sign-in was started for;
// a server not connected after it is reconnected once.
func TestFinishingHandsTheAddressToTheServerStartedAndReconnectsItOnce(test *testing.T) {
	var reconnected bool
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		switch request["subtype"] {
		case "mcp_authenticate":
			return map[string]any{"authUrl": "https://auth.example/a", "requiresUserAction": true, "callbackExpected": true}, ""
		case "mcp_oauth_callback_url":
			return map[string]any{}, ""
		case "mcp_reconnect":
			reconnected = true
			return map[string]any{}, ""
		case "mcp_status":
			if reconnected {
				return listing([4]string{"diagramtale", "connected", "local", "xx"}), ""
			}
			return listing([4]string{"diagramtale", "pending", "local", ""}), ""
		}
		return nil, "unexpected"
	}
	var session *ClaudeSession
	var standIn *mcpStandIn
	session, standIn = newMCPSession(test, answer)
	var err error
	_, err = session.StartMCPLogin(testContext(test), "diagramtale")
	if err != nil {
		test.Fatalf("StartMCPLogin: %v", err)
	}
	var server agent.MCPServer
	server, err = session.FinishMCPLogin(testContext(test), "http://localhost:5/callback?code=abc&state=s")
	if err != nil || !server.Connected || server.Tools != 2 {
		test.Errorf("FinishMCPLogin = %+v, %v; want connected with 2 tools", server, err)
	}
	var want []string = []string{"mcp_authenticate diagramtale", "mcp_oauth_callback_url diagramtale", "mcp_status",
		"mcp_reconnect diagramtale", "mcp_status"}
	if !slices.Equal(standIn.asked(), want) {
		test.Errorf("asked %v; want %v", standIn.asked(), want)
	}
	standIn.mutex.Lock()
	var handed any = standIn.sent[1]["callbackUrl"]
	standIn.mutex.Unlock()
	if handed != "http://localhost:5/callback?code=abc&state=s" {
		test.Errorf("the callback handed over was %v", handed)
	}
}

// A refused address leaves the sign-in waiting, so the right one can still
// finish it; with none started nothing is asked.
func TestARefusedAddressLeavesTheSignInWaitingAndNoneStartedAsksNothing(test *testing.T) {
	var refuse bool = true
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		switch request["subtype"] {
		case "mcp_authenticate":
			return map[string]any{"authUrl": "https://auth.example/a", "requiresUserAction": true, "callbackExpected": true}, ""
		case "mcp_oauth_callback_url":
			if refuse {
				return nil, "Callback URL not accepted: OAuth state mismatch"
			}
			return map[string]any{}, ""
		}
		return listing([4]string{"diagramtale", "connected", "local", "x"}), ""
	}
	var session *ClaudeSession
	var standIn *mcpStandIn
	session, standIn = newMCPSession(test, answer)
	var err error
	_, err = session.FinishMCPLogin(testContext(test), "http://localhost:5/callback?code=abc")
	if !errors.Is(err, agent.ErrNoMCPSignIn) || len(standIn.asked()) != 0 {
		test.Fatalf("with no sign-in started: %v, asked %v", err, standIn.asked())
	}
	_, err = session.StartMCPLogin(testContext(test), "diagramtale")
	if err != nil {
		test.Fatalf("StartMCPLogin: %v", err)
	}
	_, err = session.FinishMCPLogin(testContext(test), "http://localhost:5/callback?code=wrong")
	if err == nil || !strings.Contains(err.Error(), "OAuth state mismatch") {
		test.Fatalf("a refused address answered %v", err)
	}
	refuse = false
	var server agent.MCPServer
	server, err = session.FinishMCPLogin(testContext(test), "http://localhost:5/callback?code=right")
	if err != nil || !server.Connected {
		test.Errorf("the right address after a refused one: %+v, %v", server, err)
	}
}

// A sign-in that went through, after which the listing fails, is told as a
// server not connected, not as a sign-in that failed.
func TestAListingThatFailsAfterASignInIsWhyTheServerIsNotConnected(test *testing.T) {
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		switch request["subtype"] {
		case "mcp_authenticate":
			return map[string]any{"authUrl": "https://auth.example/a", "requiresUserAction": true, "callbackExpected": true}, ""
		case "mcp_oauth_callback_url":
			return map[string]any{}, ""
		}
		return nil, "busy"
	}
	var session *ClaudeSession
	session, _ = newMCPSession(test, answer)
	var err error
	_, err = session.StartMCPLogin(testContext(test), "diagramtale")
	if err != nil {
		test.Fatalf("StartMCPLogin: %v", err)
	}
	var server agent.MCPServer
	server, err = session.FinishMCPLogin(testContext(test), "http://localhost:5/callback?code=abc")
	if err != nil || server.Name != "diagramtale" || server.Connected || !strings.Contains(server.Problem, "busy") {
		test.Errorf("FinishMCPLogin = %+v, %v; want diagramtale not connected, the listing's failure its problem", server, err)
	}
}

// A sign-in that went through, then a reconnect after which the listing
// fails, is told as a server not connected, not as a sign-in that failed.
func TestAListingThatFailsAfterTheReconnectFollowingASignInIsWhyTheServerIsNotConnected(test *testing.T) {
	var listings int
	var answer func(request map[string]any) (any, string) = func(request map[string]any) (any, string) {
		switch request["subtype"] {
		case "mcp_authenticate":
			return map[string]any{"authUrl": "https://auth.example/a", "requiresUserAction": true, "callbackExpected": true}, ""
		case "mcp_oauth_callback_url", "mcp_reconnect":
			return map[string]any{}, ""
		}
		listings++
		if listings == 1 {
			return listing([4]string{"diagramtale", "pending", "local", ""}), ""
		}
		return nil, "busy"
	}
	var session *ClaudeSession
	session, _ = newMCPSession(test, answer)
	var err error
	_, err = session.StartMCPLogin(testContext(test), "diagramtale")
	if err != nil {
		test.Fatalf("StartMCPLogin: %v", err)
	}
	var server agent.MCPServer
	server, err = session.FinishMCPLogin(testContext(test), "http://localhost:5/callback?code=abc")
	if err != nil || server.Name != "diagramtale" || server.Connected || !strings.Contains(server.Problem, "busy") {
		test.Errorf("FinishMCPLogin = %+v, %v; want diagramtale not connected, the listing's failure its problem", server, err)
	}
}
