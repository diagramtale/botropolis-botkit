// A person's capabilities, read for a bot: their listing, the capability
// bundles' commands turned into tool definitions a bot hands its model,
// and a handler told when the listing changes (freechat
// docs/pluggable-capabilities-design.md §The bot side; docs/botkit-design.md
// §Capabilities and tool definitions).

package botkit

import (
	"context"
	"encoding/json"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// EventCapabilitiesChanged is the event type OnCapabilitiesChanged
// registers for: the person's capabilities changed.
const EventCapabilitiesChanged string = botropolis.EventCapabilitiesChanged

// computerUse is the category of every capability bundle's command.
const computerUse string = "computer_use"

// Capability is one capability of the person's account, as their devices
// sent it to the bot's.
type Capability struct {
	// Name is what it is called by, with Session.CallCapability.
	Name string
	// Category is the category whose rules gate it, such as computer_use.
	Category string
	// Description is what it does, for whoever calls it.
	Description string
	// Input is the JSON Schema its arguments are checked against.
	Input json.RawMessage
	// Output is the JSON Schema of its result.
	Output json.RawMessage
	// Bundle is the capability bundle it is a command of; nil for one
	// Botropolis builds in.
	Bundle *Bundle
}

// Bundle is the capability bundle a capability is a command of.
type Bundle struct {
	// Identifier is its reverse-DNS ID, as app.botropolis.live-editor.
	Identifier string
	// Version is its version, as 1.0.0.
	Version string
}

// ToolDefinition is one capability as a tool a bot hands its model: its
// name, what it does and the JSON Schema of its arguments.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Capabilities lists the person's capabilities, as their devices sent
// them to the bot's: none when none of theirs runs the app.
func (session *Session) Capabilities(callContext context.Context) ([]Capability, error) {
	var listed []botropolis.Capability
	var err error
	if listed, err = session.bot.Capabilities(callContext, session.account); err != nil {
		return nil, err
	}
	var capabilities []Capability = make([]Capability, 0, len(listed))
	var each botropolis.Capability
	for _, each = range listed {
		var capability Capability = Capability{Name: each.Name, Category: each.Category, Description: each.Description, Input: each.Input, Output: each.Output}
		if each.Bundle != nil {
			capability.Bundle = &Bundle{Identifier: each.Bundle.Identifier, Version: each.Bundle.Version}
		}
		capabilities = append(capabilities, capability)
	}
	return capabilities, nil
}

// ToolDefinitions is the person's capability bundles' commands as tool
// definitions: each Computer Use command of a bundle, named for it, its
// description and input schema its own, an empty object's schema when it
// gives none. Call one the model picks with Session.CallCapability, its
// name and the model's arguments.
func (session *Session) ToolDefinitions(callContext context.Context) ([]ToolDefinition, error) {
	var capabilities []Capability
	var err error
	if capabilities, err = session.Capabilities(callContext); err != nil {
		return nil, err
	}
	return ToolDefinitionsOf(capabilities), nil
}

// ToolDefinitionsOf turns a listing into tool definitions, as
// Session.ToolDefinitions does: its capability bundles' Computer Use
// commands alone.
func ToolDefinitionsOf(capabilities []Capability) []ToolDefinition {
	var definitions []ToolDefinition = []ToolDefinition{}
	var capability Capability
	for _, capability = range capabilities {
		if capability.Bundle == nil || capability.Category != computerUse {
			continue
		}
		var schema json.RawMessage = capability.Input
		if len(schema) == 0 || string(schema) == "null" {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		definitions = append(definitions, ToolDefinition{Name: capability.Name, Description: capability.Description, InputSchema: schema})
	}
	return definitions
}

// OnCapabilitiesChanged registers handler, told in the person's Session
// each time their capabilities changed, as a capability bundle installed,
// updated or removed: read them again with Session.Capabilities or
// Session.ToolDefinitions. It is Kit.Handle for EventCapabilitiesChanged;
// nil removes it.
func (kit *Kit) OnCapabilitiesChanged(handler EventHandler) error {
	return kit.Handle(EventCapabilitiesChanged, handler)
}
