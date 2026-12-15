// Tests of a launcher's sign-ins and models, read from a short-lived
// server on that launcher's own folders.

package opencode

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeAccounts stands in for `opencode serve` answering the wizard's
// routes, keeping each data folder's credentials apart, as OpenCode keeps
// them in that folder's opencode.db.
type fakeAccounts struct {
	test   *testing.T
	mutex  sync.Mutex
	stores map[string][]fakeCredential
	// commands are the commands launched; asked every path requested.
	commands []*exec.Cmd
	asked    []string
	// echo has a refused connect say its request back, as a careless
	// server might.
	echo bool
}

// fakeCredential is one stored sign-in.
type fakeCredential struct {
	identifier  string
	integration string
	secret      string
}

// launch starts a fake server for command's data folder, its XDG_DATA_HOME,
// "default" when unset.
func (fake *fakeAccounts) launch(command *exec.Cmd, baseAddress string) (launchedServer, error) {
	var port string = argumentValue(command.Args, "--port")
	var listener net.Listener
	var err error
	listener, err = net.Listen("tcp", serverHostname+":"+port)
	if err != nil {
		return launchedServer{}, err
	}
	var variables map[string]string = environmentVariables(command.Env)
	var store string = variables["XDG_DATA_HOME"]
	if store == "" {
		store = "default"
	}
	var password string = variables[passwordVariable]
	fake.mutex.Lock()
	fake.commands = append(fake.commands, command)
	fake.mutex.Unlock()
	var handler http.HandlerFunc = func(writer http.ResponseWriter, request *http.Request) {
		var user, given string
		var ok bool
		user, given, ok = request.BasicAuth()
		if !ok || user != serverUsername || given != password {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		fake.serve(writer, request, store)
	}
	var server *httptest.Server = httptest.NewUnstartedServer(handler)
	server.Listener = listener
	server.Start()
	var process *fakeProcess = &fakeProcess{server: server, exited: make(chan struct{})}
	var stopAtTheEnd func() = func() { process.Stop(0) }
	fake.test.Cleanup(stopAtTheEnd)
	return launchedServer{process: process, baseAddress: "http://" + listener.Addr().String()}, nil
}

// serve answers one request against store's credentials.
func (fake *fakeAccounts) serve(writer http.ResponseWriter, request *http.Request, store string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	var path string = request.URL.Path
	fake.asked = append(fake.asked, request.Method+" "+path)
	switch {
	case path == "/api/info":
		writeJSON(writer, map[string]any{"data": map[string]any{}})
	case path == "/api/integration" && request.Method == http.MethodGet:
		writeJSON(writer, map[string]any{"data": fake.integrations(store)})
	case path == "/api/integration/anthropic/connect/key":
		var body struct {
			Key string `json:"key"`
		}
		_ = json.NewDecoder(request.Body).Decode(&body)
		if fake.echo {
			http.Error(writer, `{"message":"the key `+body.Key+` was refused"}`, http.StatusBadRequest)
			return
		}
		fake.stores[store] = append(fake.stores[store], fakeCredential{identifier: "cred_" + store, integration: "anthropic", secret: body.Key})
		writer.WriteHeader(http.StatusNoContent)
	case path == "/api/integration/openai/connect/oauth":
		writeJSON(writer, map[string]any{"data": map[string]any{"attemptID": "con_1", "url": "https://auth.example/device",
			"instructions": "Enter code: ABCD", "mode": "auto", "paste": true, "time": map[string]any{"created": 1, "expires": 1797096986496}}})
	case path == "/api/integration/openai/connect/oauth/con_1" && request.Method == http.MethodGet:
		writeJSON(writer, map[string]any{"data": map[string]any{"status": "pending", "time": map[string]any{"created": 1, "expires": 2}}})
	case path == "/api/integration/openai/connect/oauth/con_1/complete":
		var body struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(request.Body).Decode(&body)
		http.Error(writer, `{"message":"the code `+body.Code+` is wrong"}`, http.StatusBadRequest)
	case strings.HasPrefix(path, "/api/credential/") && request.Method == http.MethodDelete:
		var identifier string = strings.TrimPrefix(path, "/api/credential/")
		var kept []fakeCredential
		var credential fakeCredential
		for _, credential = range fake.stores[store] {
			if credential.identifier != identifier {
				kept = append(kept, credential)
			}
		}
		fake.stores[store] = kept
		writer.WriteHeader(http.StatusNoContent)
	case path == "/api/credential" && request.Method == http.MethodGet:
		// devteam never asks it: its answer carries each secret
		var listed []map[string]any
		var credential fakeCredential
		for _, credential = range fake.stores[store] {
			listed = append(listed, map[string]any{"id": credential.identifier, "value": map[string]any{"key": credential.secret}})
		}
		writeJSON(writer, map[string]any{"data": listed})
	case path == "/api/provider":
		writeJSON(writer, map[string]any{"data": []map[string]any{{"id": "anthropic", "integrationID": "anthropic"},
			{"id": "opencode", "integrationID": "opencode"}}})
	case path == "/api/model" && request.URL.Query().Get("types") == "chat":
		writeJSON(writer, map[string]any{"data": []map[string]any{
			{"id": "claude-opus-5-5", "providerID": "anthropic", "name": "Claude Opus 5.5", "type": "chat"},
			{"id": "free-model", "providerID": "opencode", "name": "A free model", "type": "chat"}}})
	case path == "/api/model/default":
		writeJSON(writer, map[string]any{"data": map[string]any{"id": "claude-opus-5-5", "providerID": "anthropic"}})
	default:
		http.NotFound(writer, request)
	}
}

// integrations are the fake's providers, store's credentials connected.
func (fake *fakeAccounts) integrations(store string) []map[string]any {
	var connections []map[string]any = []map[string]any{}
	var credential fakeCredential
	for _, credential = range fake.stores[store] {
		connections = append(connections, map[string]any{"type": "credential", "id": credential.identifier, "label": "Anthropic",
			"method": "key"})
	}
	return []map[string]any{
		{"id": "anthropic", "name": "Anthropic", "methods": []map[string]any{{"type": "key"},
			{"type": "env", "names": []string{"ANTHROPIC_API_KEY"}}}, "connections": connections},
		{"id": "openai", "name": "OpenAI", "methods": []map[string]any{{"type": "key"},
			{"id": "chatgpt", "type": "oauth", "label": "Sign in with ChatGPT"}}, "connections": []map[string]any{
			{"type": "env", "name": "OPENAI_API_KEY"}}},
		{"id": "gitlab", "name": "GitLab Duo", "methods": []map[string]any{{"id": "pkce", "type": "oauth",
			"label": "Login with GitLab", "form": []map[string]any{{"key": "instanceUrl", "required": true}}}},
			"connections": []map[string]any{}},
	}
}

// twoLauncherFolders are the folders of two OpenCode launchers, a and b,
// with devteam's own XDG_DATA_HOME elsewhere.
func twoLauncherFolders(test *testing.T) (string, string) {
	test.Setenv("XDG_DATA_HOME", "/somewhere/else")
	return test.TempDir(), test.TempDir()
}

// launcherEnvironment is the environment of an OpenCode launcher on
// folder, as a caller's Launchers gives it: its XDG_DATA_HOME and
// XDG_CONFIG_HOME in folder.
func launcherEnvironment(folder string) []string {
	var environment []string
	var entry string
	for _, entry = range os.Environ() {
		if !strings.HasPrefix(entry, "XDG_DATA_HOME=") && !strings.HasPrefix(entry, "XDG_CONFIG_HOME=") {
			environment = append(environment, entry)
		}
	}
	return append(environment, "XDG_DATA_HOME="+filepath.Join(folder, "data"), "XDG_CONFIG_HOME="+filepath.Join(folder, "config"))
}

// TestTwoOpenCodeLaunchersKeepSeparateSignIns: each launcher's server runs
// in its own environment, so on its own data and configuration folders, so a provider connected on
// one is not connected on the other (AC23).
func TestTwoOpenCodeLaunchersKeepSeparateSignIns(test *testing.T) {
	var first, second string
	first, second = twoLauncherFolders(test)
	var fake *fakeAccounts = &fakeAccounts{test: test, stores: map[string][]fakeCredential{}}
	var callContext context.Context = context.Background()

	var onA *Accounts
	var err error
	onA, err = openAccountsOn("opencode", launcherEnvironment(first), fake.launch)
	if err != nil {
		test.Fatal(err)
	}
	err = onA.ConnectKey(callContext, "anthropic", "sk-ant-secret")
	if err != nil {
		test.Fatal(err)
	}
	var found []Integration
	found, err = onA.Integrations(callContext)
	if err != nil {
		test.Fatal(err)
	}
	if connectionsOf(found, "anthropic") != 1 {
		test.Errorf("a's Anthropic has %d connections after its key, want 1", connectionsOf(found, "anthropic"))
	}
	onA.Stop()

	var onB *Accounts
	onB, err = openAccountsOn("opencode", launcherEnvironment(second), fake.launch)
	if err != nil {
		test.Fatal(err)
	}
	defer onB.Stop()
	found, err = onB.Integrations(callContext)
	if err != nil {
		test.Fatal(err)
	}
	if connectionsOf(found, "anthropic") != 0 {
		test.Error("b shows the provider connected on a")
	}

	var index int
	var folder string
	for index, folder = range []string{first, second} {
		var variables map[string]string = environmentVariables(fake.commands[index].Env)
		if variables["XDG_DATA_HOME"] != filepath.Join(folder, "data") ||
			variables["XDG_CONFIG_HOME"] != filepath.Join(folder, "config") {
			test.Errorf("server %d ran with XDG_DATA_HOME %q and XDG_CONFIG_HOME %q, want its launcher's folders",
				index, variables["XDG_DATA_HOME"], variables["XDG_CONFIG_HOME"])
		}
		if variables[passwordVariable] == "" || variables["OPENCODE_DISABLE_PROJECT_CONFIG"] != "1" {
			test.Errorf("server %d ran without its password or with project configuration read", index)
		}
	}
	if slices.Contains(fake.asked, "GET /api/credential") {
		test.Error("devteam asked GET /api/credential, whose answer carries every secret")
	}
}

// connectionsOf counts the stored sign-ins of provider among found.
func connectionsOf(found []Integration, provider string) int {
	var integration Integration
	for _, integration = range found {
		if integration.Identifier == provider {
			return len(integration.Connections)
		}
	}
	return -1
}

// TestTheProvidersAreReadWithHowEachSignsInAndOnlyStoredSignInsConnected:
// a key method, a sign-in link that asks nothing first, and stored
// credentials are read; a link that asks for a field first, and a
// connection from an environment variable, are not offered or counted.
func TestTheProvidersAreReadWithHowEachSignsInAndOnlyStoredSignInsConnected(test *testing.T) {
	var first string
	first, _ = twoLauncherFolders(test)
	var fake *fakeAccounts = &fakeAccounts{test: test, stores: map[string][]fakeCredential{}}
	var accounts *Accounts
	var err error
	accounts, err = openAccountsOn("opencode", launcherEnvironment(first), fake.launch)
	if err != nil {
		test.Fatal(err)
	}
	defer accounts.Stop()
	var found []Integration
	found, err = accounts.Integrations(context.Background())
	if err != nil {
		test.Fatal(err)
	}
	var byIdentifier map[string]Integration = map[string]Integration{}
	var integration Integration
	for _, integration = range found {
		byIdentifier[integration.Identifier] = integration
	}
	if !byIdentifier["anthropic"].Key || len(byIdentifier["anthropic"].SignIns) != 0 {
		test.Errorf("Anthropic is %+v, want a key and no sign-in link", byIdentifier["anthropic"])
	}
	if len(byIdentifier["openai"].SignIns) != 1 || byIdentifier["openai"].SignIns[0].Identifier != "chatgpt" {
		test.Errorf("OpenAI's sign-in links are %+v, want chatgpt", byIdentifier["openai"].SignIns)
	}
	if len(byIdentifier["openai"].Connections) != 0 {
		test.Error("an environment variable's connection was counted as a stored sign-in")
	}
	if len(byIdentifier["gitlab"].SignIns) != 0 {
		test.Error("a sign-in link asking a field first was offered")
	}
}

// TestASignInLinkItsStateTheModelsAndTheDefaultAreRead: a sign-in link's
// attempt and state; the chat models of connected providers alone; the
// default model.
func TestASignInLinkItsStateTheModelsAndTheDefaultAreRead(test *testing.T) {
	var first string
	first, _ = twoLauncherFolders(test)
	var fake *fakeAccounts = &fakeAccounts{test: test, stores: map[string][]fakeCredential{}}
	var callContext context.Context = context.Background()
	var accounts *Accounts
	var err error
	accounts, err = openAccountsOn("opencode", launcherEnvironment(first), fake.launch)
	if err != nil {
		test.Fatal(err)
	}
	defer accounts.Stop()
	var attempt Attempt
	attempt, err = accounts.StartSignIn(callContext, "openai", "chatgpt")
	if err != nil {
		test.Fatal(err)
	}
	if attempt.Identifier != "con_1" || attempt.Address != "https://auth.example/device" || !attempt.Paste ||
		attempt.Instructions != "Enter code: ABCD" || attempt.Expires.IsZero() {
		test.Errorf("the attempt is %+v", attempt)
	}
	var status string
	status, _, err = accounts.SignInStatus(callContext, "openai", "con_1")
	if err != nil || status != AttemptPending {
		test.Errorf("the attempt's state is %q, %v; want pending", status, err)
	}

	err = accounts.ConnectKey(callContext, "anthropic", "sk-ant-secret")
	if err != nil {
		test.Fatal(err)
	}
	var found []Integration
	found, err = accounts.Integrations(callContext)
	if err != nil {
		test.Fatal(err)
	}
	var models []Model
	models, err = accounts.ChatModels(callContext, found)
	if err != nil {
		test.Fatal(err)
	}
	if len(models) != 1 || models[0].Name != "anthropic/claude-opus-5-5" || models[0].Label != "Claude Opus 5.5" {
		test.Errorf("the chat models are %+v, want the connected Anthropic's alone", models)
	}
	var model string
	model, err = accounts.DefaultModel(callContext)
	if err != nil || model != "anthropic/claude-opus-5-5" {
		test.Errorf("the default model is %q, %v", model, err)
	}
	err = accounts.Disconnect(callContext, "cred_none")
	if err != nil {
		test.Errorf("disconnecting: %v", err)
	}
}

// TestAKeyOrACodeSaidBackIsHiddenInTheError: an error OpenCode answers
// with the key or the code in it reaches no log or chat with it (AC21).
func TestAKeyOrACodeSaidBackIsHiddenInTheError(test *testing.T) {
	var first string
	first, _ = twoLauncherFolders(test)
	var fake *fakeAccounts = &fakeAccounts{test: test, stores: map[string][]fakeCredential{}, echo: true}
	var callContext context.Context = context.Background()
	var accounts *Accounts
	var err error
	accounts, err = openAccountsOn("opencode", launcherEnvironment(first), fake.launch)
	if err != nil {
		test.Fatal(err)
	}
	defer accounts.Stop()
	err = accounts.ConnectKey(callContext, "anthropic", "sk-ant-secret-key")
	if err == nil || strings.Contains(err.Error(), "sk-ant-secret-key") || !strings.Contains(err.Error(), "[hidden]") {
		test.Errorf("the refused key's error is %v, want it hidden", err)
	}
	err = accounts.CompleteSignIn(callContext, "openai", "con_1", "PASTED-CODE-123")
	if err == nil || strings.Contains(err.Error(), "PASTED-CODE-123") {
		test.Errorf("the refused code's error is %v, want it hidden", err)
	}
}

// TestSignedInProvidersAsksAServerInTheEnvironmentGiven: an OpenCode's
// data folder is asked through a server run in the environment given, so
// the caller decides which folders it finds; a folder with no opencode.db,
// or no program, starts no server.
func TestSignedInProvidersAsksAServerInTheEnvironmentGiven(test *testing.T) {
	var fake *fakeAccounts = &fakeAccounts{test: test, stores: map[string][]fakeCredential{
		"default": {{identifier: "cred_1", integration: "anthropic", secret: "sk"}}}}
	var folder string = test.TempDir()
	var environment []string = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + test.TempDir()}
	var names []string = signedInProviders(context.Background(), "opencode", environment, folder, fake.launch)
	if len(names) != 0 || len(fake.commands) != 0 {
		test.Fatalf("a folder with no opencode.db answered %v and started %d servers", names, len(fake.commands))
	}
	var err error = os.WriteFile(filepath.Join(folder, "opencode.db"), []byte("db"), 0o600)
	if err != nil {
		test.Fatal(err)
	}
	names = signedInProviders(context.Background(), "", environment, folder, fake.launch)
	if len(names) != 0 || len(fake.commands) != 0 {
		test.Fatalf("with no program it answered %v and started %d servers", names, len(fake.commands))
	}
	names = signedInProviders(context.Background(), "opencode", environment, folder, fake.launch)
	if len(names) != 1 || names[0] != "Anthropic" {
		test.Errorf("the sign-ins are %v, want Anthropic", names)
	}
	var variables map[string]string = environmentVariables(fake.commands[0].Env)
	var hasData bool
	_, hasData = variables["XDG_DATA_HOME"]
	if hasData || variables["HOME"] != environment[1][len("HOME="):] {
		test.Errorf("the server ran in %v, want the environment given", fake.commands[0].Env)
	}
}
