// Tests of continuing an OpenCode session: Start with Continue takes up the
// newest session of the bot's working folder (AC6), against the fake server
// whose sessions outlive a server, as the real server's data folder does.

package opencode

import (
	"testing"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// TestAContinuedSessionTakesUpTheSessionItsFolderHolds starts a session,
// stops it, and starts another with Continue: the second server creates no
// session, the prompt reaches the first session, and it runs on the model the
// request names (AC6).
func TestAContinuedSessionTakesUpTheSessionItsFolderHolds(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	var script []byte = readTestdata(test, "text-turn.events")
	var first *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_db338e069ffe2vxwU2lwoXClxm", script)
	var firstStarter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: first.launch}
	var session agent.Session
	var err error
	session, err = firstStarter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Model:         "anthropic/claude-sonnet-4-5",
	})
	if err != nil {
		test.Fatalf("starting the first session: %v", err)
	}
	_, err = session.Ask("origin", "the first question", nil)
	if err != nil {
		test.Fatalf("asking the first session: %v", err)
	}
	session.Stop()

	var second *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_second", script)
	var secondStarter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: second.launch}
	session, err = secondStarter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Model:         "anthropic/claude-opus-4-5",
		Continue:      true,
	})
	if err != nil {
		test.Fatalf("continuing the session: %v", err)
	}
	defer session.Stop()
	var created bool
	if _, created = second.createdRequest(); created {
		test.Error("continuing the session created a new one")
	}
	if session.Status().SessionIdentifier != "ses_db338e069ffe2vxwU2lwoXClxm" {
		test.Fatalf("the continued session is %q, want the first session", session.Status().SessionIdentifier)
	}
	if session.Status().Model != "anthropic/claude-opus-4-5" {
		test.Errorf("the continued session runs on %q, want the request's model", session.Status().Model)
	}
	var switched []fakeModelSwitch = second.switchedModels()
	var want modelReference = modelReference{ProviderIdentifier: "anthropic", Identifier: "claude-opus-4-5"}
	if len(switched) != 1 || switched[0].Model != want ||
		switched[0].SessionIdentifier != "ses_db338e069ffe2vxwU2lwoXClxm" {
		test.Errorf("the continued session's model switches are %+v, want %+v on the first session",
			switched, want)
	}
	_, err = session.Ask("origin", "the second question", nil)
	if err != nil {
		test.Fatalf("asking the continued session: %v", err)
	}
	var prompted []string = second.promptedSessionIDs()
	if len(prompted) != 1 || prompted[0] != "ses_db338e069ffe2vxwU2lwoXClxm" {
		test.Errorf("the prompts reached %v, want the first session", prompted)
	}
}

// TestContinuingAFolderWithNoSessionStartsOne checks a continuing request
// with no session to take up creates one, as the contract says.
func TestContinuingAFolderWithNoSessionStartsOne(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_new")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: test.TempDir(),
		Continue:      true,
	})
	if err != nil {
		test.Fatalf("continuing a folder with no session: %v", err)
	}
	defer session.Stop()
	var created bool
	if _, created = fake.createdRequest(); !created {
		test.Error("continuing a folder with no session created none")
	}
	if session.Status().SessionIdentifier != "ses_new" {
		test.Errorf("the new session is %q, want ses_new", session.Status().SessionIdentifier)
	}
}

// TestAContinuedSessionKeepsItsModelWhenTheRequestNamesNone checks a
// continued session reports the model it already runs on when the request
// names no model, rather than switching it.
func TestAContinuedSessionKeepsItsModelWhenTheRequestNamesNone(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	store.add(fakeStoredSession{
		Identifier: "ses_modelled",
		Directory:  workingFolder,
		Model:      &modelReference{ProviderIdentifier: "anthropic", Identifier: "claude-sonnet-4-5"},
	})
	var fake *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_unused")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Continue:      true,
	})
	if err != nil {
		test.Fatalf("continuing the session: %v", err)
	}
	defer session.Stop()
	if session.Status().SessionIdentifier != "ses_modelled" {
		test.Errorf("the continued session is %q, want ses_modelled", session.Status().SessionIdentifier)
	}
	if session.Status().Model != "anthropic/claude-sonnet-4-5" {
		test.Errorf("the continued session runs on %q, want the model it already had",
			session.Status().Model)
	}
	var switched []fakeModelSwitch = fake.switchedModels()
	if len(switched) != 0 {
		test.Errorf("the continued session's model was switched to %+v", switched)
	}
}

// TestAStartWithoutContinueStartsANewSession checks a folder that already
// holds a session gets a new one when the request does not continue it.
func TestAStartWithoutContinueStartsANewSession(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	store.add(fakeStoredSession{Identifier: "ses_older", Directory: workingFolder})
	var fake *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_newer")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
	})
	if err != nil {
		test.Fatalf("starting the session: %v", err)
	}
	defer session.Stop()
	var created bool
	if _, created = fake.createdRequest(); !created {
		test.Error("starting without continuing created no session")
	}
	if session.Status().SessionIdentifier != "ses_newer" {
		test.Errorf("the new session is %q, want ses_newer", session.Status().SessionIdentifier)
	}
}

// TestAContinuedSessionTakesUpTheNewestSessionOfItsFolder seeds two sessions
// in the bot's folder and a newer one in another folder, continues, and checks
// the prompt reaches the bot's newest session, neither the older one nor the
// other folder's (AC6).
func TestAContinuedSessionTakesUpTheNewestSessionOfItsFolder(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	var otherFolder string = test.TempDir()
	store.add(fakeStoredSession{Identifier: "ses_older", Directory: workingFolder})
	store.add(fakeStoredSession{Identifier: "ses_db338e069ffe2vxwU2lwoXClxm", Directory: workingFolder})
	store.add(fakeStoredSession{Identifier: "ses_other", Directory: otherFolder})
	var fake *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_unused",
		readTestdata(test, "text-turn.events"))
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Continue:      true,
	})
	if err != nil {
		test.Fatalf("continuing the session: %v", err)
	}
	defer session.Stop()
	if session.Status().SessionIdentifier != "ses_db338e069ffe2vxwU2lwoXClxm" {
		test.Fatalf("the continued session is %q, want the newest of the folder",
			session.Status().SessionIdentifier)
	}
	_, err = session.Ask("origin", "the question", nil)
	if err != nil {
		test.Fatalf("asking the continued session: %v", err)
	}
	var prompted []string = fake.promptedSessionIDs()
	if len(prompted) != 1 || prompted[0] != "ses_db338e069ffe2vxwU2lwoXClxm" {
		test.Errorf("the prompts reached %v, want the newest of the folder", prompted)
	}
}

// TestAContinuedSessionWithNoIDFailsTheStart checks a listed session whose ID
// is empty fails the start rather than beginning a new conversation, which
// would lose the one it was meant to take up.
func TestAContinuedSessionWithNoIdentifierFailsTheStart(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	store.add(fakeStoredSession{Directory: workingFolder})
	var fake *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_unused")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var err error
	_, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Continue:      true,
	})
	if err == nil {
		test.Fatal("continuing a session with no id succeeded, want a refusal")
	}
	var created bool
	if _, created = fake.createdRequest(); created {
		test.Error("the failed start created a new session")
	}
	if !fake.serverWasStopped() {
		test.Error("the failed start left its server running")
	}
}

// TestAFailedSessionListingStopsTheStart checks a continuing start that
// cannot list the folder's sessions returns the failure and ends the server it
// had started.
func TestAFailedSessionListingStopsTheStart(test *testing.T) {
	var fake *fakeOpenCode = newFakeOpenCode(test, "ses_unused")
	fake.failListing()
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var err error
	_, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: test.TempDir(),
		Continue:      true,
	})
	if err == nil {
		test.Fatal("continuing with a failing listing succeeded, want the failure")
	}
	if !fake.serverWasStopped() {
		test.Error("the failed start left its server running")
	}
}

// TestAFailedModelSwitchStopsTheStart checks a continuing start whose model
// switch fails returns the failure and ends the server it had started.
func TestAFailedModelSwitchStopsTheStart(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	store.add(fakeStoredSession{Identifier: "ses_held", Directory: workingFolder})
	var fake *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_unused")
	fake.failSwitching()
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var err error
	_, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Model:         "anthropic/claude-opus-4-5",
		Continue:      true,
	})
	if err == nil {
		test.Fatal("continuing with a failing model switch succeeded, want the failure")
	}
	if !fake.serverWasStopped() {
		test.Error("the failed start left its server running")
	}
}

// TestAContinuedSessionSkipsSubAgentAndArchivedSessions seeds the bot's
// conversation, then a newer sub-agent session and a newer archived one in the
// same folder: continuing takes up the bot's own conversation, not either.
func TestAContinuedSessionSkipsSubAgentAndArchivedSessions(test *testing.T) {
	var store *fakeSessionStore = newFakeSessionStore()
	var workingFolder string = test.TempDir()
	store.add(fakeStoredSession{Identifier: "ses_conversation", Directory: workingFolder})
	store.add(fakeStoredSession{Identifier: "ses_sub_agent", Directory: workingFolder, ParentIdentifier: "ses_conversation"})
	store.add(fakeStoredSession{Identifier: "ses_archived", Directory: workingFolder, Archived: true})
	var fake *fakeOpenCode = newFakeOpenCodeWithStore(test, store, "ses_unused")
	var starter OpenCodeStarter = OpenCodeStarter{Folder: test.TempDir(), launch: fake.launch}
	var session agent.Session
	var err error
	session, err = starter.Start(agent.SessionRequest{
		Launcher:      "opencode",
		WorkingFolder: workingFolder,
		Continue:      true,
	})
	if err != nil {
		test.Fatalf("continuing the session: %v", err)
	}
	defer session.Stop()
	if session.Status().SessionIdentifier != "ses_conversation" {
		test.Errorf("the continued session is %q, want the bot's own ses_conversation", session.Status().SessionIdentifier)
	}
}
