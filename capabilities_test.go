// Tests of a person's capabilities read for a bot: their listing, the
// capability bundles' commands as tool definitions, and the handler told
// when they change (docs/botkit-design.md §Capabilities and tool
// definitions), on the bot's account in memory.

package botkit

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// liveEditorListing is a person's listing: the live editor's two commands,
// a built-in panel_open and a debug bundle's command.
func liveEditorListing() []botropolis.Capability {
	var editor *botropolis.BundleOf = &botropolis.BundleOf{Identifier: "app.botropolis.live-editor", Version: "1.1.0"}
	return []botropolis.Capability{
		{Name: "editor_open", Category: "computer_use", Description: "Open the editor", Input: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`), Bundle: editor},
		{Name: "editor_close", Category: "computer_use", Description: "Close the editor", Bundle: editor},
		{Name: "panel_open", Category: "computer_use", Description: "Open a web panel", Input: json.RawMessage(`{"type":"object"}`)},
		{Name: "inspect_tree", Category: "debug_inspect", Description: "Read the tree", Input: json.RawMessage(`{"type":"object"}`), Bundle: &botropolis.BundleOf{Identifier: "app.example.debug", Version: "1.0.0"}},
	}
}

// TestToolDefinitionsAreTheBundlesComputerUseCommandsAlone turns a
// listing into tool definitions: the bundle's commands, each with its
// own description and schema, an empty object's when it gives none.
func TestToolDefinitionsAreTheBundlesComputerUseCommandsAlone(test *testing.T) {
	var capabilities []Capability = []Capability{
		{Name: "editor_open", Category: "computer_use", Description: "Open the editor", Input: json.RawMessage(`{"type":"object"}`), Bundle: &Bundle{Identifier: "app.botropolis.live-editor", Version: "1.1.0"}},
		{Name: "editor_close", Category: "computer_use", Description: "Close the editor", Bundle: &Bundle{Identifier: "app.botropolis.live-editor", Version: "1.1.0"}},
		{Name: "panel_open", Category: "computer_use", Description: "Open a web panel", Input: json.RawMessage(`{"type":"object"}`)},
		{Name: "inspect_tree", Category: "debug_inspect", Input: json.RawMessage(`{"type":"object"}`), Bundle: &Bundle{Identifier: "app.example.debug", Version: "1.0.0"}},
	}
	var definitions []ToolDefinition = ToolDefinitionsOf(capabilities)
	var wanted []ToolDefinition = []ToolDefinition{
		{Name: "editor_open", Description: "Open the editor", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "editor_close", Description: "Close the editor", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
	var written []byte
	var wantedWritten []byte
	written, _ = json.Marshal(definitions)
	wantedWritten, _ = json.Marshal(wanted)
	if string(written) != string(wantedWritten) {
		test.Errorf("definitions %s, wanted %s", written, wantedWritten)
	}
	if written, _ = json.Marshal(ToolDefinitionsOf(nil)); string(written) != "[]" {
		test.Errorf("no listing gives %s, wanted []", written)
	}
}

// TestAChangeReachesItsHandlerInThePersonsSessionWhichReadsTheirTools has
// alice's capabilities change: OnCapabilitiesChanged's handler is told in
// her Session, whose Capabilities and ToolDefinitions read her listing
// alone; a change naming nobody, or with no handler, is passed over.
func TestAChangeReachesItsHandlerInThePersonsSessionWhichReadsTheirTools(test *testing.T) {
	var bot *account = newAccount()
	bot.capabilities = map[string][]botropolis.Capability{alice: liveEditorListing(), bob: {}}
	var lock sync.Mutex
	var told []string
	var tools [][]string
	var bundles []string
	var changed EventHandler = func(callContext context.Context, personal *Session, event Event) error {
		var definitions []ToolDefinition
		var err error
		if definitions, err = personal.ToolDefinitions(callContext); err != nil {
			return err
		}
		var capabilities []Capability
		if capabilities, err = personal.Capabilities(callContext); err != nil {
			return err
		}
		var names []string
		var definition ToolDefinition
		for _, definition = range definitions {
			names = append(names, definition.Name)
		}
		lock.Lock()
		defer lock.Unlock()
		told = append(told, event.Type+" "+event.From+" "+personal.Account())
		tools = append(tools, names)
		if len(capabilities) > 0 && capabilities[0].Bundle != nil {
			bundles = append(bundles, capabilities[0].Bundle.Identifier+" "+capabilities[0].Bundle.Version)
		}
		return nil
	}
	var run running = start(test, bot, newProvider(), passing(alice), Config{})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilitiesChanged, Account: alice})
	eventually(test, "the change with no handler done", func() bool { return bot.donePosition() == 1 })
	var err error
	if err = run.kit.OnCapabilitiesChanged(changed); err != nil {
		test.Fatal(err)
	}
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilitiesChanged})
	bot.give(botropolis.InboxEvent{Type: botropolis.EventCapabilitiesChanged, Account: alice})
	eventually(test, "both done", func() bool { return bot.donePosition() == 3 })
	var handledOnce func() bool = func() bool {
		lock.Lock()
		defer lock.Unlock()
		return len(told) == 1
	}
	eventually(test, "alice's change handled", handledOnce)
	lock.Lock()
	defer lock.Unlock()
	if told[0] != EventCapabilitiesChanged+" "+alice+" "+alice {
		test.Errorf("told %q", told)
	}
	if !slices.Equal(tools[0], []string{"editor_open", "editor_close"}) {
		test.Errorf("alice's tools %q, wanted editor_open and editor_close", tools[0])
	}
	if !slices.Equal(bundles, []string{"app.botropolis.live-editor 1.1.0"}) {
		test.Errorf("alice's first capability's bundle %q", bundles)
	}
}
