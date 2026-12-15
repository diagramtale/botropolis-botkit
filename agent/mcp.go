// A session's MCP servers as the mcp control sees them, and what a session
// that can list, reconnect and sign them in offers (BotDevTeam's docs/mcp-service-design.md).

package agent

import (
	"context"
	"errors"
)

// MCPServer is one MCP server of a session.
type MCPServer struct {
	// Name is the server's name in the session.
	Name string
	// Connected is true when the session holds the server's tools.
	Connected bool
	// SignedOut is true when the server needs signing in.
	SignedOut bool
	// Tools is how many tools the server gives the session, when connected.
	Tools int
	// Problem is the agent's status for a server neither connected nor
	// signed out, with its error when it gives one.
	Problem string
}

// MCPSignIn is a session whose MCP servers can be listed, reconnected and
// signed in while it runs.
type MCPSignIn interface {
	// MCPServers lists the session's MCP servers, leaving out those it
	// signs in elsewhere, such as claude.ai connectors.
	MCPServers(callContext context.Context) ([]MCPServer, error)
	// ReconnectMCP asks the session to reconnect the server named, and
	// answers it as the session then lists it; a refused reconnect is told
	// in its Problem, not as an error.
	ReconnectMCP(callContext context.Context, name string) (MCPServer, error)
	// StartMCPLogin starts a sign-in to the server named and answers the
	// address to authorise at; an empty address says it is signed in
	// already. A second replaces the first.
	StartMCPLogin(callContext context.Context, name string) (address string, err error)
	// FinishMCPLogin hands the address the browser ended on to the sign-in
	// started, and answers its server as the session then lists it,
	// reconnected once first when it is not connected.
	FinishMCPLogin(callContext context.Context, callbackAddress string) (MCPServer, error)
}

// ErrNoMCPSignIn is FinishMCPLogin's error when no sign-in was started in
// the session.
var ErrNoMCPSignIn error = errors.New("no sign-in was started in this session")
