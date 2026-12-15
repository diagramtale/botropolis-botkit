// The session's event stream, folded into a turn: each text block, tool
// call and failed call becomes a step, in order; the final answer is the
// text blocks of the last assistant message; thinking and context tokens
// come from the steps' usage (AC10; BotDevTeam's docs/opencode-harness-design.md
// §How it works).

package opencode

import (
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// event is one server-sent event's envelope: its kind and its payload.
type event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// sessionEventData is the part every session event's payload shares.
type sessionEventData struct {
	SessionIdentifier string `json:"sessionID"`
}

// stepStarted is session.step.started's payload: one assistant message
// begins.
type stepStarted struct {
	AssistantMessageIdentifier string         `json:"assistantMessageID"`
	Model                      modelReference `json:"model"`
}

// textEnded is session.text.ended's payload: one whole text block.
type textEnded struct {
	AssistantMessageIdentifier string `json:"assistantMessageID"`
	Text                       string `json:"text"`
}

// toolInputStarted is session.tool.input.started's payload: a tool call
// whose arguments are still arriving.
type toolInputStarted struct {
	Identifier string `json:"id"`
	Name       string `json:"name"`
}

// toolCalled is session.tool.called's payload: one tool call, its arguments
// whole.
type toolCalled struct {
	Identifier string          `json:"id"`
	Name       string          `json:"name"`
	Input      json.RawMessage `json:"input"`
}

// toolFailed is session.tool.failed's payload: one tool call that failed.
type toolFailed struct {
	Identifier string          `json:"id"`
	Error      structuredError `json:"error"`
	Content    []toolContent   `json:"content"`
}

// toolContent is one piece of a tool's result: text.
type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// stepEnded is session.step.ended's payload: one assistant message's usage.
type stepEnded struct {
	Tokens tokenUsage `json:"tokens"`
}

// tokenUsage is how many tokens one step used. The API sends each count as
// a JSON number, so it is read as one and rounded down.
type tokenUsage struct {
	Input     float64    `json:"input"`
	Reasoning float64    `json:"reasoning"`
	Cache     tokenCache `json:"cache"`
}

// tokenCache is how many of a step's input tokens were cache reads or
// writes.
type tokenCache struct {
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

// stepFailed is session.step.failed's payload: one assistant message that
// failed.
type stepFailed struct {
	Error structuredError `json:"error"`
}

// compactionStarted is session.compaction.started's payload: a compaction
// that began, named by the input that asked for it.
type compactionStarted struct {
	InputIdentifier string `json:"inputID"`
}

// compactionFailed is session.compaction.failed's payload: a compaction that
// failed, named by the input that asked for it.
type compactionFailed struct {
	InputIdentifier string          `json:"inputID"`
	Error           structuredError `json:"error"`
}

// inboxDelivered is session.inbox.delivered's payload: a message delivered
// into the session from its inbox.
type inboxDelivered struct {
	InboxIdentifier string `json:"inboxID"`
}

// executionFailed is session.execution.failed's payload: the turn failed.
type executionFailed struct {
	Error structuredError `json:"error"`
}

// structuredError is OpenCode's error as the API reports it.
type structuredError struct {
	Message string `json:"message"`
}

// decodeEventPayload reads an event's payload into target, and logs the
// event's kind when it cannot. The caller decides what a payload it cannot
// read costs.
func (session *OpenCodeSession) decodeEventPayload(kind string, data json.RawMessage, target any) error {
	var err error = json.Unmarshal(data, target)
	if err != nil {
		log.Printf("opencode: reading a %s event of %s: %v", kind, session.identifier, err)
	}
	return err
}

// decodeEvent reads an event's payload into target. A payload it cannot read
// ends the running turn failed, so a malformed event is never silently
// dropped and a waiting Ask never hangs. It is called with the state lock
// held.
func (session *OpenCodeSession) decodeEvent(kind string, data json.RawMessage, target any) bool {
	if session.decodeEventPayload(kind, data, target) == nil {
		return true
	}
	session.finishTurn(true, "opencode: could not read a "+kind+" event")
	return false
}

// decodeCompaction reads a compaction event's payload into target. A payload
// it cannot read fails the compaction being waited for, so a malformed event
// never leaves Compact waiting. It is called with the state lock held.
func (session *OpenCodeSession) decodeCompaction(kind string, data json.RawMessage, target any) bool {
	if session.decodeEventPayload(kind, data, target) == nil {
		return true
	}
	session.completeCompaction(errors.New("opencode: could not read a " + kind + " event"))
	return false
}

// applyEvent folds one session event into the turn being built, and reports
// whether the turn changed. It is called with the state lock held.
func (session *OpenCodeSession) applyEvent(kind string, data json.RawMessage) bool {
	switch kind {
	case "session.step.started":
		var started stepStarted
		if !session.decodeEvent(kind, data, &started) {
			return false
		}
		session.currentMessageIdentifier = started.AssistantMessageIdentifier
		session.currentTexts = nil
		var name string = started.Model.Name()
		if name != "" {
			session.status.Model = name
		}
		return false
	case "session.text.ended":
		var ended textEnded
		if !session.decodeEvent(kind, data, &ended) {
			return false
		}
		if ended.AssistantMessageIdentifier == session.currentMessageIdentifier {
			session.currentTexts = append(session.currentTexts, ended.Text)
		}
		if strings.TrimSpace(ended.Text) == "" {
			return false
		}
		session.addStep(agent.Step{Kind: agent.StepText, Text: ended.Text})
		return true
	case "session.tool.input.started":
		var started toolInputStarted
		if !session.decodeEvent(kind, data, &started) {
			return false
		}
		session.toolNames[started.Identifier] = started.Name
		return false
	case "session.tool.called":
		var called toolCalled
		if !session.decodeEvent(kind, data, &called) {
			return false
		}
		var name string = called.Name
		if name == "" {
			name = session.toolNames[called.Identifier]
		}
		delete(session.toolNames, called.Identifier)
		session.addStep(agent.Step{Kind: agent.StepToolCall, Tool: agent.ToolCall{
			Identifier: called.Identifier, Name: name, Input: called.Input,
		}})
		return true
	case "session.tool.failed":
		var failed toolFailed
		if !session.decodeEvent(kind, data, &failed) {
			return false
		}
		var text string = failed.Error.Message
		if text == "" {
			text = toolContentText(failed.Content)
		}
		return session.addFailure(failed.Identifier, text)
	case "session.step.ended":
		var ended stepEnded
		if !session.decodeEvent(kind, data, &ended) {
			return false
		}
		session.current.ThinkingTokens += int(ended.Tokens.Reasoning)
		session.status.ContextTokens = int(ended.Tokens.Input + ended.Tokens.Cache.Read + ended.Tokens.Cache.Write)
		return true
	case "session.step.failed":
		var failed stepFailed
		if !session.decodeEvent(kind, data, &failed) {
			return false
		}
		// The turn's failure is decided by the execution event that
		// follows; this keeps the message in case that event names none.
		session.failureText = failed.Error.Message
		return false
	case "session.inbox.delivered":
		var delivered inboxDelivered
		if session.decodeEventPayload(kind, data, &delivered) != nil {
			// Nothing waits on a delivery, so an unreadable one costs
			// only itself: the turn goes on without naming the message,
			// which it then tells in Unanswered.
			return false
		}
		return session.takeUpSteered(delivered.InboxIdentifier)
	case "session.compaction.started":
		var started compactionStarted
		if !session.decodeCompaction(kind, data, &started) {
			return false
		}
		// The compaction this session waits for is armed by its own start.
		// A start that names another, such as one the server runs by
		// itself, changes nothing.
		if session.compactionDone != nil && started.InputIdentifier == session.compactionInputIdentifier {
			session.compactionStarted = true
		}
		return false
	case "session.compaction.ended":
		// The server names the input only in .started and .failed, so an
		// end belongs to the compaction whose start named this session's
		// request; any end before that start, of a compaction the server
		// ran by itself, is not this one's.
		if session.compactionStarted {
			session.completeCompaction(nil)
		}
		return false
	case "session.compaction.failed":
		var failed compactionFailed
		if !session.decodeCompaction(kind, data, &failed) {
			return false
		}
		if session.compactionDone == nil || failed.InputIdentifier != session.compactionInputIdentifier {
			return false
		}
		var text string = failed.Error.Message
		if text == "" {
			text = "opencode: the compaction failed"
		}
		session.completeCompaction(errors.New(text))
		return false
	case "session.execution.succeeded":
		session.finishTurn(false, "")
		return true
	case "session.execution.failed":
		var failed executionFailed
		if !session.decodeEvent(kind, data, &failed) {
			return false
		}
		var text string = failed.Error.Message
		if text == "" {
			text = session.failureText
		}
		session.finishTurn(true, text)
		return true
	case "session.execution.interrupted":
		session.finishTurn(true, "the turn was interrupted")
		return true
	}
	return false
}

// addStep appends a step to the turn being built, stamped with the
// reasoning so far.
func (session *OpenCodeSession) addStep(step agent.Step) {
	step.ThinkingTokens = session.current.ThinkingTokens
	session.current.Steps = append(session.current.Steps, step)
}

// addFailure appends a failed call's step, taking the call it names. A
// failure whose call is not in the turn (its tool.called event was lost or
// came in a turn the provider did not see) is still kept, with the call's ID and
// no name, so the failure reaches whoever asked; it is logged too.
func (session *OpenCodeSession) addFailure(identifier string, text string) bool {
	var call agent.ToolCall
	var found bool
	call, found = callNamed(session.current.Steps, identifier)
	if !found {
		log.Printf("opencode: %s failed call %s, which the turn never called: %s", session.identifier, identifier, text)
		call = agent.ToolCall{Identifier: identifier}
	}
	session.addStep(agent.Step{Kind: agent.StepToolFailure, Text: text, Tool: call})
	return true
}

// finishTurn ends the turn being built: its answer is the last assistant
// message's text blocks, or the failure's message, and a waiting Ask
// receives it. The turn's final state is decided here, so a step that failed
// but was followed by a succeeded execution leaves the turn succeeded.
func (session *OpenCodeSession) finishTurn(failed bool, text string) {
	session.current.Failed = failed
	if failed {
		if text == "" {
			text = session.failureText
		}
		if text == "" {
			text = "opencode: the turn failed"
		}
		session.current.Text = text
	} else {
		session.current.Text = strings.Join(session.currentTexts, "\n\n")
	}
	session.giveUpSteered()
	if session.turnDone == nil {
		return
	}
	var finished chan agent.Turn = session.turnDone
	select {
	case finished <- snapshotOf(session.current):
	default:
	}
	session.asking = false
}

// callNamed finds the tool call id names among steps.
func callNamed(steps []agent.Step, identifier string) (agent.ToolCall, bool) {
	var index int
	for index = len(steps) - 1; index >= 0; index-- {
		if steps[index].Kind == agent.StepToolCall && steps[index].Tool.Identifier == identifier {
			return steps[index].Tool, true
		}
	}
	return agent.ToolCall{}, false
}

// toolContentText is a tool's result as text: its text pieces joined by
// line breaks.
func toolContentText(content []toolContent) string {
	var texts []string
	var piece toolContent
	for _, piece = range content {
		if piece.Type == "text" {
			texts = append(texts, piece.Text)
		}
	}
	return strings.Join(texts, "\n")
}
