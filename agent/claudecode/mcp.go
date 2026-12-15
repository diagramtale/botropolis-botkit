// A running session's MCP servers listed, reconnected and signed in over the
// control channel, ported from ClaudeDiscord's internal/claude/mcp.go
// (BotDevTeam's docs/mcp-service-design.md §How it works).
//
// Measured against Claude Code 2.1.332 on 2026-11-29, on a throwaway profile
// with an HTTP server needing a sign-in and a stdio server that exits:
// mcp_status lists each server with its status (connected, needs-auth,
// failed, …), its scope, its tools when connected and its error when failed;
// mcp_reconnect answers success or the error ("Server status: needs-auth",
// "Connection closed", "Server not found: <name>"); mcp_authenticate answers
// authUrl, requiresUserAction and callbackExpected; mcp_oauth_callback_url
// answers once the token is exchanged, or an error that leaves the sign-in
// waiting. None of the four is a published contract, as get_usage is not.

package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// How long each MCP control request may wait for its answer.
const (
	// mcpStatusTimeout bounds a listing, answered from what the CLI holds.
	mcpStatusTimeout time.Duration = 10 * time.Second
	// mcpReconnectTimeout bounds a reconnect, a fresh handshake with the
	// server.
	mcpReconnectTimeout time.Duration = 30 * time.Second
	// mcpAuthenticateTimeout bounds starting a sign-in, which discovers the
	// server's authorisation server and may register a client with it.
	mcpAuthenticateTimeout time.Duration = 30 * time.Second
	// mcpCallbackTimeout bounds finishing one: the CLI answers once it has
	// exchanged the code for a token, across the network.
	mcpCallbackTimeout time.Duration = 60 * time.Second
)

// connectorScope is the scope mcp_status gives a claude.ai connector, which
// is signed in at claude.ai and left out.
const connectorScope string = "claudeai"

// mcpStatusAnswer is mcp_status's answer, reduced to what is reported.
type mcpStatusAnswer struct {
	MCPServers []struct {
		Name   string            `json:"name"`
		Status string            `json:"status"`
		Scope  string            `json:"scope"`
		Error  string            `json:"error"`
		Tools  []json.RawMessage `json:"tools"`
	} `json:"mcpServers"`
}

// MCPServers lists the session's MCP servers with mcp_status, leaving out
// claude.ai connectors.
func (session *ClaudeSession) MCPServers(callContext context.Context) ([]agent.MCPServer, error) {
	var answer controlResponse
	var err error
	answer, err = session.controlWithin(callContext, map[string]any{"subtype": "mcp_status"}, mcpStatusTimeout)
	if err != nil {
		return nil, err
	}
	return parseMCPStatus(answer.Response)
}

// parseMCPStatus reads mcp_status's answer.
func parseMCPStatus(response json.RawMessage) ([]agent.MCPServer, error) {
	var reported mcpStatusAnswer
	var err error = json.Unmarshal(response, &reported)
	if err != nil {
		return nil, fmt.Errorf("claude: reading mcp_status's answer: %w", err)
	}
	var servers []agent.MCPServer = []agent.MCPServer{}
	var listed struct {
		Name   string            `json:"name"`
		Status string            `json:"status"`
		Scope  string            `json:"scope"`
		Error  string            `json:"error"`
		Tools  []json.RawMessage `json:"tools"`
	}
	for _, listed = range reported.MCPServers {
		if listed.Scope == connectorScope {
			continue
		}
		var server agent.MCPServer = agent.MCPServer{Name: listed.Name, Tools: len(listed.Tools)}
		switch listed.Status {
		case "connected":
			server.Connected = true
		case "needs-auth":
			server.SignedOut = true
		default:
			server.Problem = listed.Status
			if listed.Error != "" {
				server.Problem += ": " + listed.Error
			}
		}
		servers = append(servers, server)
	}
	return servers, nil
}

// ReconnectMCP asks the session to reconnect the server named with
// mcp_reconnect, then lists it. A refused reconnect is the server's Problem
// when the listing gives none.
func (session *ClaudeSession) ReconnectMCP(callContext context.Context, name string) (agent.MCPServer, error) {
	var refused error
	_, refused = session.controlWithin(callContext, map[string]any{"subtype": "mcp_reconnect", "serverName": name}, mcpReconnectTimeout)
	var server agent.MCPServer
	var err error
	server, err = session.mcpServer(callContext, name)
	if err != nil {
		return server, err
	}
	if refused != nil && !server.Connected && !server.SignedOut && server.Problem == "" {
		server.Problem = refused.Error()
	}
	return server, nil
}

// StartMCPLogin starts a sign-in to the server named with mcp_authenticate
// and keeps which server it was, for the address handed back. An empty
// address says the server is signed in already.
func (session *ClaudeSession) StartMCPLogin(callContext context.Context, name string) (string, error) {
	var answer controlResponse
	var err error
	answer, err = session.controlWithin(callContext, map[string]any{"subtype": "mcp_authenticate", "serverName": name}, mcpAuthenticateTimeout)
	if err != nil {
		return "", err
	}
	var started struct {
		AuthAddress        string `json:"authUrl"`
		RequiresUserAction bool   `json:"requiresUserAction"`
		CallbackExpected   bool   `json:"callbackExpected"`
	}
	err = json.Unmarshal(answer.Response, &started)
	if err != nil {
		return "", fmt.Errorf("claude: reading mcp_authenticate's answer: %w", err)
	}
	if !started.RequiresUserAction {
		return "", nil
	}
	if !started.CallbackExpected || started.AuthAddress == "" {
		// A claude.ai connector answers so: its sign-in happens at
		// claude.ai and hands nothing back.
		return "", fmt.Errorf("%s is not signed in from here: its sign-in hands nothing back", name)
	}
	session.stateMutex.Lock()
	session.mcpSigningIn = name
	session.stateMutex.Unlock()
	return started.AuthAddress, nil
}

// FinishMCPLogin hands the address the browser ended on to the sign-in
// started, with mcp_oauth_callback_url, then answers its server, reconnected
// once first when it is not connected; a listing that fails after the
// callback, before or after that reconnect, is the server's Problem. A
// refused address leaves the sign-in waiting, as Claude Code does.
func (session *ClaudeSession) FinishMCPLogin(callContext context.Context, callbackAddress string) (agent.MCPServer, error) {
	session.stateMutex.Lock()
	var name string = session.mcpSigningIn
	session.stateMutex.Unlock()
	if name == "" {
		return agent.MCPServer{}, agent.ErrNoMCPSignIn
	}
	var err error
	_, err = session.controlWithin(callContext, map[string]any{"subtype": "mcp_oauth_callback_url", "serverName": name,
		"callbackUrl": callbackAddress}, mcpCallbackTimeout)
	if err != nil {
		return agent.MCPServer{Name: name}, err
	}
	session.stateMutex.Lock()
	if session.mcpSigningIn == name {
		session.mcpSigningIn = ""
	}
	session.stateMutex.Unlock()
	var server agent.MCPServer
	server, err = session.mcpServer(callContext, name)
	if err != nil {
		// The sign-in went through: what could not be read is why the
		// server cannot be said connected, not a sign-in that failed.
		server.Problem = err.Error()
		return server, nil
	}
	if server.Connected {
		return server, nil
	}
	// Claude Code reconnects after a sign-in its own browser finished, and
	// was not seen to after a callback handed in, so it is asked once.
	server, err = session.ReconnectMCP(callContext, name)
	if err != nil {
		server.Problem = err.Error()
	}
	return server, nil
}

// mcpServer lists the server named.
func (session *ClaudeSession) mcpServer(callContext context.Context, name string) (agent.MCPServer, error) {
	var servers []agent.MCPServer
	var err error
	servers, err = session.MCPServers(callContext)
	if err != nil {
		return agent.MCPServer{Name: name}, err
	}
	var server agent.MCPServer
	for _, server = range servers {
		if server.Name == name {
			return server, nil
		}
	}
	return agent.MCPServer{Name: name}, fmt.Errorf("the session no longer lists %s", name)
}
