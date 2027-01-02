// A Codex session's optional controls: its account's usage, and its MCP
// servers listed, reloaded and signed in.

package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// appsServer is Codex's own server for ChatGPT's apps, signed in with the
// account rather than here, so it is left out of the list.
const appsServer string = "codex_apps"

// rateLimitWindow is one window of account/rateLimits/read's answer.
type rateLimitWindow struct {
	UsedPercent        int    `json:"usedPercent"`
	WindowDurationMins *int64 `json:"windowDurationMins"`
	ResetsAt           *int64 `json:"resetsAt"`
}

// rateLimitSnapshot is account/rateLimits/read's limits.
type rateLimitSnapshot struct {
	PlanType  *string          `json:"planType"`
	Primary   *rateLimitWindow `json:"primary"`
	Secondary *rateLimitWindow `json:"secondary"`
}

// Usage reads the account's plan and its limits, the shortest first.
func (session *CodexSession) Usage(callContext context.Context) (agent.Usage, error) {
	return readUsage(callContext, session.link)
}

// readUsage reads account/rateLimits/read's plan and limits on link.
func readUsage(callContext context.Context, link *connection) (agent.Usage, error) {
	var answer struct {
		RateLimits rateLimitSnapshot `json:"rateLimits"`
	}
	var err error = link.call(callContext, "account/rateLimits/read", nil, &answer)
	if err != nil {
		return agent.Usage{}, err
	}
	return usageOf(answer.RateLimits), nil
}

// usageOf is the usage a snapshot of the account's limits gives.
func usageOf(snapshot rateLimitSnapshot) agent.Usage {
	var usage agent.Usage
	if snapshot.PlanType != nil {
		usage.Plan = *snapshot.PlanType
	}
	var window *rateLimitWindow
	for _, window = range []*rateLimitWindow{snapshot.Primary, snapshot.Secondary} {
		if window == nil {
			continue
		}
		var limit agent.UsageLimit = agent.UsageLimit{Percent: window.UsedPercent}
		if window.WindowDurationMins != nil {
			limit.Window = time.Duration(*window.WindowDurationMins) * time.Minute
		}
		if window.ResetsAt != nil {
			limit.ResetsAt = time.Unix(*window.ResetsAt, 0)
		}
		usage.Limits = append(usage.Limits, limit)
	}
	var shorter func(first int, second int) bool = func(first int, second int) bool {
		return usage.Limits[first].Window < usage.Limits[second].Window
	}
	sort.SliceStable(usage.Limits, shorter)
	return usage
}

// serverStatus is one server of mcpServerStatus/list's answer.
type serverStatus struct {
	Name          string                     `json:"name"`
	AuthStatus    string                     `json:"authStatus"`
	RuntimeStatus string                     `json:"runtimeStatus"`
	Tools         map[string]json.RawMessage `json:"tools"`
	ToolsError    *string                    `json:"toolsError"`
}

// MCPServers lists the session's MCP servers, Codex's apps aside.
func (session *CodexSession) MCPServers(callContext context.Context) ([]agent.MCPServer, error) {
	session.mutex.Lock()
	var thread string = session.thread
	session.mutex.Unlock()
	var answer struct {
		Data []serverStatus `json:"data"`
	}
	var err error = session.link.call(callContext, "mcpServerStatus/list",
		map[string]any{"threadId": thread, "detail": "toolsAndAuthOnly"}, &answer)
	if err != nil {
		return nil, err
	}
	var servers []agent.MCPServer = []agent.MCPServer{}
	var status serverStatus
	for _, status = range answer.Data {
		if status.Name == appsServer {
			continue
		}
		servers = append(servers, serverOf(status))
	}
	return servers, nil
}

// serverOf is a listed server as the contract tells it.
func serverOf(status serverStatus) agent.MCPServer {
	var server agent.MCPServer = agent.MCPServer{Name: status.Name}
	switch {
	case status.RuntimeStatus == "connected":
		server.Connected = true
		server.Tools = len(status.Tools)
	case status.RuntimeStatus == "authenticationRequired" || status.AuthStatus == "notLoggedIn":
		server.SignedOut = true
	default:
		server.Problem = status.RuntimeStatus
		if status.ToolsError != nil && *status.ToolsError != "" {
			server.Problem += ": " + *status.ToolsError
		}
	}
	return server
}

// ReconnectMCP reloads the MCP servers' configuration and answers the
// server named as the session then lists it.
func (session *CodexSession) ReconnectMCP(callContext context.Context, name string) (agent.MCPServer, error) {
	var err error = session.link.call(callContext, "config/mcpServer/reload", nil, nil)
	if err != nil {
		return agent.MCPServer{Name: name, Problem: err.Error()}, nil
	}
	return session.listed(callContext, name)
}

// listed is the server named as the session lists it.
func (session *CodexSession) listed(callContext context.Context, name string) (agent.MCPServer, error) {
	var servers []agent.MCPServer
	var err error
	servers, err = session.MCPServers(callContext)
	if err != nil {
		return agent.MCPServer{}, err
	}
	var server agent.MCPServer
	for _, server = range servers {
		if server.Name == name {
			return server, nil
		}
	}
	return agent.MCPServer{}, fmt.Errorf("codex: the session has no MCP server %s", name)
}

// StartMCPLogin starts an OAuth sign-in to the server named and answers
// the address to authorise at.
func (session *CodexSession) StartMCPLogin(callContext context.Context, name string) (string, error) {
	session.mutex.Lock()
	var thread string = session.thread
	session.signingIn = name
	session.signInEnded = make(chan error, 1)
	session.mutex.Unlock()
	var answer struct {
		AuthorizationAddress string `json:"authorizationUrl"`
	}
	var err error = session.link.call(callContext, "mcpServer/oauth/login", map[string]any{"name": name, "threadId": thread}, &answer)
	if err != nil {
		return "", err
	}
	return answer.AuthorizationAddress, nil
}

// FinishMCPLogin hands the address the browser ended on to Codex's own
// listener for it, waits for the sign-in to end, and answers its server as
// the session then lists it, reloaded first when not connected.
func (session *CodexSession) FinishMCPLogin(callContext context.Context, callbackAddress string) (agent.MCPServer, error) {
	session.mutex.Lock()
	var name string = session.signingIn
	var ended chan error = session.signInEnded
	session.mutex.Unlock()
	if name == "" {
		return agent.MCPServer{}, agent.ErrNoMCPSignIn
	}
	var request *http.Request
	var err error
	request, err = http.NewRequestWithContext(callContext, http.MethodGet, callbackAddress, nil)
	if err != nil {
		return agent.MCPServer{}, err
	}
	var response *http.Response
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		return agent.MCPServer{}, fmt.Errorf("codex: handing the sign-in its callback: %w", err)
	}
	response.Body.Close()
	select {
	case err = <-ended:
	case <-callContext.Done():
		return agent.MCPServer{}, callContext.Err()
	}
	session.mutex.Lock()
	session.signingIn = ""
	session.mutex.Unlock()
	if err != nil {
		return agent.MCPServer{}, err
	}
	var server agent.MCPServer
	server, err = session.listed(callContext, name)
	if err == nil && !server.Connected {
		return session.ReconnectMCP(callContext, name)
	}
	return server, err
}

// signInCompleted tells the sign-in waited for how it ended.
func (session *CodexSession) signInCompleted(parameters json.RawMessage) {
	var notice struct {
		Name    string  `json:"name"`
		Success bool    `json:"success"`
		Error   *string `json:"error"`
	}
	if json.Unmarshal(parameters, &notice) != nil {
		return
	}
	session.mutex.Lock()
	defer session.mutex.Unlock()
	if notice.Name != session.signingIn || session.signInEnded == nil {
		return
	}
	var outcome error
	if !notice.Success {
		outcome = fmt.Errorf("codex: signing in to %s failed", notice.Name)
		if notice.Error != nil {
			outcome = fmt.Errorf("codex: signing in to %s failed: %s", notice.Name, *notice.Error)
		}
	}
	select {
	case session.signInEnded <- outcome:
	default:
	}
}

// WindowConfig holds the effective Codex settings. Each absent or null
// setting is independently unknown.
type WindowConfig struct {
	ModelContextWindow         *int `json:"model_context_window"`
	ModelAutoCompactTokenLimit *int `json:"model_auto_compact_token_limit"`
}

// WindowConfig reads the working folder's limits without changing measured usage.
func (session *CodexSession) WindowConfig(callContext context.Context) (WindowConfig, error) {
	var answer struct {
		Configuration WindowConfig `json:"config"`
	}
	var err error = session.link.call(callContext, "config/read", map[string]any{"cwd": session.folder}, &answer)
	if err != nil {
		return WindowConfig{}, err
	}
	return answer.Configuration, nil
}
