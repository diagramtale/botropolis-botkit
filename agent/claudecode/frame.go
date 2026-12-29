// The stream-json frames Claude Code prints, one JSON object a line, read for
// what a harness needs: a turn's end and answer, the model, how full the
// context is, and the answers to control requests.

package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// frame is one line of Claude Code's stream-json output.
type frame struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	// SessionIdentifier names the conversation, on system/init.
	SessionIdentifier string `json:"session_id"`
	// ParentToolUseID is set on a sub-agent's frames, which say nothing of
	// the main conversation's context.
	ParentToolUseIdentifier *string `json:"parent_tool_use_id"`
	Message                 struct {
		// Identifier names the model's answer, which each of its content
		// blocks' frames repeats, with the same usage.
		Identifier string         `json:"id"`
		Usage      *tokenUsage    `json:"usage"`
		Content    []contentBlock `json:"content"`
	} `json:"message"`
	// EstimatedDelta is what a thinking_tokens frame adds to the
	// estimate of the reasoning. Its estimated_tokens is the running total
	// of one thinking block only, so the turn's is the sum of these.
	EstimatedDelta *int                  `json:"estimated_tokens_delta"`
	IsError        *bool                 `json:"is_error"`
	Result         string                `json:"result"`
	ModelUsage     map[string]modelUsage `json:"modelUsage"`
	Response       *controlResponse      `json:"response"`
	// TaskID names a background task, on task_started and task_notification.
	TaskIdentifier string `json:"task_id"`
	// OwnedBySubagent is set on a task a sub-agent started, inside its own
	// work, which wakes no turn of the session.
	OwnedBySubagent bool `json:"owned_by_subagent"`
	// IsBackgrounded is set on a task that runs past the turn that started it.
	IsBackgrounded bool `json:"is_backgrounded"`
	// Description is what a task is doing, on task_started.
	Description string `json:"description"`
	// Status is how a task ended, on task_notification: completed, failed or
	// stopped.
	Status string `json:"status"`
	// RateLimitInfo is a rate_limit_event's: the plan's usage limit.
	RateLimitInfo *rateLimitInfo `json:"rate_limit_info"`
	// UserMessageUUIDs are, on a result, the uuids of every user message
	// its turn answered: the question, and any message steered into it.
	UserMessageUUIDs []string `json:"user_message_uuids"`
}

// rateLimitInfo is what a rate_limit_event tells of the plan's limit:
// whether the session may go on (allowed, allowed_warning) or is stopped
// (rejected), when the limit resets, in Unix seconds, and which it is.
type rateLimitInfo struct {
	Status        string `json:"status"`
	ResetsAt      int64  `json:"resetsAt"`
	RateLimitType string `json:"rateLimitType"`
}

// limitedUntil returns, for a rate_limit_event that stops the session at
// its plan's usage limit, when the limit resets; false for any other
// frame. A reset given in milliseconds is read as such.
func (decoded frame) limitedUntil() (time.Time, bool) {
	if decoded.Type != "rate_limit_event" || decoded.RateLimitInfo == nil || decoded.RateLimitInfo.Status != "rejected" ||
		decoded.RateLimitInfo.ResetsAt <= 0 {
		return time.Time{}, false
	}
	var resets int64 = decoded.RateLimitInfo.ResetsAt
	if resets > 1e12 {
		return time.UnixMilli(resets), true
	}
	return time.Unix(resets, 0), true
}

// contentBlock is one block of an assistant frame: text the agent said, a
// tool it used, or thinking, whose text Claude Code leaves empty; or of a
// user frame: a tool's result.
type contentBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// Identifier names a tool_use block; its tool_result names it in ToolUseIdentifier.
	Identifier        string `json:"id"`
	ToolUseIdentifier string `json:"tool_use_id"`
	// IsError is set on a tool_result whose call failed; Content is the
	// result, text or a list of blocks.
	IsError bool            `json:"is_error"`
	Content json.RawMessage `json:"content"`
}

// progress returns the steps the frame adds to the main conversation's
// turn, in order: an assistant frame's whole text blocks and tool calls, a
// user frame's failed tool results, each a StepToolFailure whose Tool has
// only the ID of its call. A sub-agent's frames add nothing, as what a
// sub-agent says or does is not the bot's.
func (decoded frame) progress() []agent.Step {
	if decoded.ParentToolUseIdentifier != nil || (decoded.Type != "assistant" && decoded.Type != "user") {
		return nil
	}
	var steps []agent.Step
	var block contentBlock
	for _, block = range decoded.Message.Content {
		switch {
		case decoded.Type == "assistant" && block.Type == "text" && strings.TrimSpace(block.Text) != "":
			steps = append(steps, agent.Step{Kind: agent.StepText, Text: block.Text})
		case decoded.Type == "assistant" && block.Type == "tool_use":
			steps = append(steps, agent.Step{Kind: agent.StepToolCall,
				Tool: agent.ToolCall{Identifier: block.Identifier, Name: block.Name, Input: block.Input}})
		case decoded.Type == "user" && block.Type == "tool_result" && block.IsError:
			steps = append(steps, agent.Step{Kind: agent.StepToolFailure, Text: resultText(block.Content),
				Tool: agent.ToolCall{Identifier: block.ToolUseIdentifier}})
		}
	}
	return steps
}

// resultText is a tool result's text: the text itself, or its text blocks
// joined by line breaks.
func resultText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []contentBlock
	if json.Unmarshal(content, &blocks) != nil {
		return string(content)
	}
	var texts []string
	var block contentBlock
	for _, block = range blocks {
		if block.Type == "text" {
			texts = append(texts, block.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// startedTask returns the background task a task_started frame starts:
// one that runs past its turn, and is not a sub-agent's own.
func (decoded frame) startedTask() (agent.BackgroundTask, bool) {
	if decoded.Type != "system" || decoded.Subtype != "task_started" || decoded.TaskIdentifier == "" ||
		!decoded.IsBackgrounded || decoded.OwnedBySubagent {
		return agent.BackgroundTask{}, false
	}
	return agent.BackgroundTask{Identifier: decoded.TaskIdentifier, Description: decoded.Description}, true
}

// reportedTask returns the task a task_notification frame reports, failed
// unless it completed.
func (decoded frame) reportedTask() (agent.BackgroundTask, bool) {
	if decoded.Type != "system" || decoded.Subtype != "task_notification" {
		return agent.BackgroundTask{}, false
	}
	return agent.BackgroundTask{Identifier: decoded.TaskIdentifier, Failed: decoded.Status != "completed"}, true
}

// thinkingTokens returns what a thinking_tokens frame adds to the estimate
// of the turn's reasoning.
func (decoded frame) thinkingTokens() (int, bool) {
	if decoded.Type != "system" || decoded.Subtype != "thinking_tokens" || decoded.EstimatedDelta == nil {
		return 0, false
	}
	return *decoded.EstimatedDelta, true
}

// tokenUsage is an assistant frame's count of the tokens it read and wrote.
type tokenUsage struct {
	InputTokens         int `json:"input_tokens"`
	CacheCreationTokens int `json:"cache_creation_input_tokens"`
	CacheReadTokens     int `json:"cache_read_input_tokens"`
	OutputTokens        int `json:"output_tokens"`
}

// modelUsage is what a result reports of one model.
type modelUsage struct {
	ContextWindow int `json:"contextWindow"`
}

// controlResponse is Claude Code's answer to a control request.
type controlResponse struct {
	Subtype           string          `json:"subtype"`
	RequestIdentifier string          `json:"request_id"`
	Error             string          `json:"error"`
	Response          json.RawMessage `json:"response"`
}

// decodeFrame reads one output line.
//
// A line of JSON with a field of a type frame does not expect is still a
// frame: encoding/json fills every other field, so it is kept, the mismatch
// logged with the frame's type and subtype. Only a line that is not JSON at
// all fails, and counts as output lost.
func decodeFrame(line []byte) (frame, error) {
	var decoded frame
	var err error = json.Unmarshal(bytes.TrimSpace(line), &decoded)
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) {
		log.Printf("claude: a %s/%s frame read without its field %q, which holds a JSON %s (%d bytes)",
			decoded.Type, decoded.Subtype, typeError.Field, typeError.Value, len(line))
		return decoded, nil
	}
	if err != nil {
		return frame{}, fmt.Errorf("claude: an output line that is not a frame (%d bytes): %w", len(line), err)
	}
	return decoded, nil
}

// startsTurn reports whether the frame is the system/init that opens a turn
// and names the model.
func (decoded frame) startsTurn() bool {
	return decoded.Type == "system" && decoded.Subtype == "init"
}

// endsTurn reports whether the frame is the result that closes a turn.
func (decoded frame) endsTurn() bool {
	return decoded.Type == "result"
}

// turnFailed reports whether a closing result is an error. A result that
// does not say is taken as failed: a success is never assumed.
func (decoded frame) turnFailed() bool {
	return decoded.IsError == nil || *decoded.IsError || decoded.Subtype != "success"
}

// contextTokens returns how many tokens the main conversation's context
// holds, from an assistant frame's usage; false for any other frame.
func (decoded frame) contextTokens() (int, bool) {
	if decoded.Type != "assistant" || decoded.ParentToolUseIdentifier != nil || decoded.Message.Usage == nil {
		return 0, false
	}
	var usage *tokenUsage = decoded.Message.Usage
	return usage.InputTokens + usage.CacheCreationTokens + usage.CacheReadTokens, true
}

// callUsage returns the usage of the main conversation's call an assistant
// frame belongs to, and the call's message ID, which its other frames
// repeat; false for any other frame.
func (decoded frame) callUsage() (agent.CallUsage, string, bool) {
	if decoded.Type != "assistant" || decoded.ParentToolUseIdentifier != nil || decoded.Message.Usage == nil {
		return agent.CallUsage{}, "", false
	}
	var usage *tokenUsage = decoded.Message.Usage
	return agent.CallUsage{SessionIdentifier: decoded.SessionIdentifier, InputTokens: usage.InputTokens,
		CacheCreationTokens: usage.CacheCreationTokens, CacheReadTokens: usage.CacheReadTokens,
		OutputTokens: usage.OutputTokens}, decoded.Message.Identifier, true
}

// contextWindow returns the context size a result reports for model, or the
// largest it reports when model is not among them.
func (decoded frame) contextWindow(model string) int {
	var reported modelUsage
	var found bool
	reported, found = decoded.ModelUsage[model]
	if found && reported.ContextWindow > 0 {
		return reported.ContextWindow
	}
	var largest int
	var usage modelUsage
	for _, usage = range decoded.ModelUsage {
		if usage.ContextWindow > largest {
			largest = usage.ContextWindow
		}
	}
	return largest
}
