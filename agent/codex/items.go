// A turn's items as its steps: each agent message said, each tool,
// command or web search called, and each call that failed.

package codex

import (
	"encoding/json"
	"strings"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// threadItem is the part of a thread's item the steps are read from.
type threadItem struct {
	Type       string `json:"type"`
	Identifier string `json:"id"`
	// Text is an agent message's.
	Text string `json:"text"`
	// Status is a call's: inProgress, completed, failed or declined.
	Status string `json:"status"`
	// Server, Tool and Arguments are an MCP or dynamic tool call's.
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
	// Command and AggregatedOutput are a command's.
	Command          string  `json:"command"`
	AggregatedOutput *string `json:"aggregatedOutput"`
	// Query is a web search's.
	Query string `json:"query"`
}

// stepsOf are the steps an item adds as it starts, or as it completes:
// a call is a step when it starts, its failure when it completes; an
// agent message, whole, when it completes.
func stepsOf(item threadItem, completed bool) []agent.Step {
	var call agent.ToolCall
	var isCall bool
	call, isCall = toolCallOf(item)
	switch {
	case item.Type == "agentMessage" && completed && strings.TrimSpace(item.Text) != "":
		return []agent.Step{{Kind: agent.StepText, Text: item.Text}}
	case isCall && !completed:
		return []agent.Step{{Kind: agent.StepToolCall, Tool: call}}
	case isCall && completed && (item.Status == "failed" || item.Status == "declined"):
		return []agent.Step{{Kind: agent.StepToolFailure, Tool: call, Text: failureOf(item)}}
	}
	return nil
}

// toolCallOf is the call an item makes, if it makes one.
func toolCallOf(item threadItem) (agent.ToolCall, bool) {
	switch item.Type {
	case "mcpToolCall":
		return agent.ToolCall{Identifier: item.Identifier, Name: "mcp__" + item.Server + "__" + item.Tool, Input: item.Arguments}, true
	case "dynamicToolCall":
		return agent.ToolCall{Identifier: item.Identifier, Name: item.Tool, Input: item.Arguments}, true
	case "commandExecution":
		return agent.ToolCall{Identifier: item.Identifier, Name: "shell", Input: encoded(map[string]string{"command": item.Command})}, true
	case "webSearch":
		return agent.ToolCall{Identifier: item.Identifier, Name: "web_search", Input: encoded(map[string]string{"query": item.Query})}, true
	}
	return agent.ToolCall{}, false
}

// failureOf is what a failed call says of its failure.
func failureOf(item threadItem) string {
	if item.Status == "declined" {
		return "declined"
	}
	if item.Error != nil && item.Error.Message != "" {
		return item.Error.Message
	}
	if item.AggregatedOutput != nil && strings.TrimSpace(*item.AggregatedOutput) != "" {
		return strings.TrimSpace(*item.AggregatedOutput)
	}
	return "failed"
}
