// A launcher's sign-ins and models, for the setup wizard
// (BotDevTeam's docs/opencode-harness-design.md §Installing OpenCode, signing in and
// choosing a model): a short-lived `opencode serve` on that launcher's
// own folders, behind a random password, asked for its providers, their
// sign-in methods and connections, and the chat models they offer, then
// stopped. A key or a pasted code goes to OpenCode alone: it is never
// kept, logged or put in an error, and the credentials it lists are read
// from the providers' connections, which carry no secret.

package opencode

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// catalogTimeout is how long a started server is given to load its
// providers' catalog, which it does after it answers.
const catalogTimeout time.Duration = 20 * time.Second

// Integration is one provider OpenCode signs in to.
type Integration struct {
	Identifier string `json:"id"`
	Name       string `json:"name"`
	// Key is whether it takes an API key.
	Key bool `json:"key"`
	// SignIns are its sign-in links the provider can drive: those that ask
	// nothing first.
	SignIns []SignInMethod `json:"sign_ins"`
	// Connections are its stored sign-ins, each with Disconnect.
	Connections []Connection `json:"connections"`
}

// SignInMethod is one sign-in link a provider offers.
type SignInMethod struct {
	Identifier string `json:"id"`
	Label      string `json:"label"`
}

// Connection is one stored sign-in of a provider: its credential's ID,
// never its value.
type Connection struct {
	Identifier string `json:"id"`
	Label      string `json:"label"`
	Method     string `json:"method"`
}

// Attempt is a sign-in link under way.
type Attempt struct {
	Identifier string `json:"id"`
	// URL is the page the person opens; Instructions what OpenCode says
	// to do there, such as a code to enter.
	Address      string `json:"url"`
	Instructions string `json:"instructions"`
	// Paste is whether a code from the page may be pasted back.
	Paste bool `json:"paste"`
	// Expires is when it ends unfinished.
	Expires time.Time `json:"expires"`
}

// The states of an attempt, as OpenCode names them.
const (
	AttemptPending  string = "pending"
	AttemptComplete string = "complete"
	AttemptFailed   string = "failed"
	AttemptExpired  string = "expired"
)

// Model is one chat model a connected provider offers.
type Model struct {
	// Name is provider/model, as a launcher keeps it.
	Name     string `json:"name"`
	Label    string `json:"label"`
	Provider string `json:"provider"`
}

// Accounts is a launcher's short-lived server, answering for its sign-ins
// and models until Stop.
type Accounts struct {
	client  *openCodeClient
	process serverProcess
	folder  string
}

// OpenAccounts starts program, OpenCode's, as `opencode serve` in
// environment, the launcher's own (its sign-ins' folders set), in an empty
// working folder of its own, and waits until it answers.
func OpenAccounts(program string, environment []string) (*Accounts, error) {
	return openAccountsOn(program, environment, nil)
}

// openAccountsOn is OpenAccounts with launch starting the server; nil
// starts the real one.
func openAccountsOn(program string, base []string, launch launchServer) (*Accounts, error) {
	if program == "" {
		return nil, errors.New("OpenCode is not installed: install it first")
	}
	var port int
	var err error
	port, err = freePort()
	if err != nil {
		return nil, err
	}
	var password string
	password, err = serverPassword()
	if err != nil {
		return nil, err
	}
	var folder string
	folder, err = os.MkdirTemp("", "devteam-opencode-accounts-")
	if err != nil {
		return nil, fmt.Errorf("opencode: making the sign-in server's folder: %w", err)
	}
	var baseAddress string = "http://" + net.JoinHostPort(serverHostname, strconv.Itoa(port))
	var command *exec.Cmd = exec.Command(program, "serve", "--hostname", serverHostname, "--port", strconv.Itoa(port))
	command.Dir = folder
	command.Env = accountsEnvironment(base, password)
	if launch == nil {
		launch = startServerProcess
	}
	var launched launchedServer
	launched, err = launch(command, baseAddress)
	if err != nil {
		os.RemoveAll(folder)
		return nil, fmt.Errorf("opencode: starting its sign-in server: %w", err)
	}
	var accounts *Accounts = &Accounts{client: newOpenCodeClient(launched.baseAddress, password), process: launched.process,
		folder: folder}
	err = accounts.client.waitForServer(accounts.process)
	if err != nil {
		accounts.Stop()
		return nil, err
	}
	return accounts, nil
}

// accountsEnvironment is base, the launcher's environment, with no
// OpenCode variable but the password, and no project configuration read.
func accountsEnvironment(base []string, password string) []string {
	var environment []string
	var entry string
	for _, entry = range base {
		var variable string
		variable, _, _ = strings.Cut(entry, "=")
		if isOpenCodeVariable(variable) {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, passwordVariable+"="+password, "OPENCODE_DISABLE_PROJECT_CONFIG=1")
}

// Stop ends the server and removes its working folder.
func (accounts *Accounts) Stop() {
	accounts.process.Stop(stopGrace)
	os.RemoveAll(accounts.folder)
}

// Exited is closed once the server has exited.
func (accounts *Accounts) Exited() <-chan struct{} {
	return accounts.process.Exited()
}

// integrationAnswer is GET /api/integration's answer, a provider's
// fields the provider reads; a method's form, when it asks something first,
// is read for whether any field is required.
type integrationAnswer struct {
	Identifier string `json:"id"`
	Name       string `json:"name"`
	Methods    []struct {
		Identifier string `json:"id"`
		Type       string `json:"type"`
		Label      string `json:"label"`
		Form       []struct {
			Required bool `json:"required"`
			Hidden   bool `json:"hidden"`
		} `json:"form"`
	} `json:"methods"`
	Connections []struct {
		Type       string `json:"type"`
		Identifier string `json:"id"`
		Label      string `json:"label"`
		Method     string `json:"method"`
	} `json:"connections"`
}

// Integrations are the providers OpenCode signs in to, each with its
// stored sign-ins, waiting for the catalog OpenCode loads once started.
func (accounts *Accounts) Integrations(callContext context.Context) ([]Integration, error) {
	var deadline time.Time = time.Now().Add(catalogTimeout)
	for {
		var answer struct {
			Data []integrationAnswer `json:"data"`
		}
		var err error = accounts.get(callContext, "/api/integration", &answer)
		if err != nil {
			return nil, err
		}
		if len(answer.Data) > 0 || time.Now().After(deadline) {
			return integrations(answer.Data), nil
		}
		select {
		case <-callContext.Done():
			return nil, callContext.Err()
		case <-time.After(startPollInterval * 5):
		}
	}
}

// integrations are answered's providers as the wizard shows them, by
// name.
func integrations(answered []integrationAnswer) []Integration {
	var found []Integration = make([]Integration, 0, len(answered))
	var each integrationAnswer
	for _, each = range answered {
		var integration Integration = Integration{Identifier: each.Identifier, Name: each.Name, SignIns: []SignInMethod{},
			Connections: []Connection{}}
		var method struct {
			Identifier string `json:"id"`
			Type       string `json:"type"`
			Label      string `json:"label"`
			Form       []struct {
				Required bool `json:"required"`
				Hidden   bool `json:"hidden"`
			} `json:"form"`
		}
		for _, method = range each.Methods {
			switch method.Type {
			case "key":
				integration.Key = integration.Key || !asksFirst(method.Form)
			case "oauth":
				if !asksFirst(method.Form) && method.Identifier != "" {
					integration.SignIns = append(integration.SignIns, SignInMethod{Identifier: method.Identifier, Label: method.Label})
				}
			}
		}
		var connection struct {
			Type       string `json:"type"`
			Identifier string `json:"id"`
			Label      string `json:"label"`
			Method     string `json:"method"`
		}
		for _, connection = range each.Connections {
			if connection.Type == "credential" {
				integration.Connections = append(integration.Connections,
					Connection{Identifier: connection.Identifier, Label: connection.Label, Method: connection.Method})
			}
		}
		found = append(found, integration)
	}
	var byName func(left int, right int) bool = func(left int, right int) bool { return found[left].Name < found[right].Name }
	sort.SliceStable(found, byName)
	return found
}

// asksFirst reports whether a method's form has a field the person must
// fill in, which the wizard does not ask: such a provider is signed in in
// a terminal.
func asksFirst(form []struct {
	Required bool `json:"required"`
	Hidden   bool `json:"hidden"`
}) bool {
	var field struct {
		Required bool `json:"required"`
		Hidden   bool `json:"hidden"`
	}
	for _, field = range form {
		if field.Required && !field.Hidden {
			return true
		}
	}
	return false
}

// ConnectKey signs provider in with key. The key is in no error it
// answers.
func (accounts *Accounts) ConnectKey(callContext context.Context, provider string, key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("no key was given")
	}
	var body struct {
		Key string `json:"key"`
	}
	body.Key = key
	var err error = accounts.client.do(callContext, http.MethodPost, "/api/integration/"+url.PathEscape(provider)+"/connect/key",
		body, nil)
	return withoutSecret(err, key)
}

// StartSignIn starts provider's sign-in link method.
func (accounts *Accounts) StartSignIn(callContext context.Context, provider string, method string) (Attempt, error) {
	var body struct {
		MethodIdentifier string `json:"methodID"`
	}
	body.MethodIdentifier = method
	var answer struct {
		Data struct {
			AttemptIdentifier string `json:"attemptID"`
			Address           string `json:"url"`
			Instructions      string `json:"instructions"`
			Paste             bool   `json:"paste"`
			Time              struct {
				Expires float64 `json:"expires"`
			} `json:"time"`
		} `json:"data"`
	}
	var err error = accounts.client.do(callContext, http.MethodPost, "/api/integration/"+url.PathEscape(provider)+"/connect/oauth",
		body, &answer)
	if err != nil {
		return Attempt{}, err
	}
	if answer.Data.AttemptIdentifier == "" || answer.Data.Address == "" {
		return Attempt{}, fmt.Errorf("opencode: %s's sign-in answered no link", provider)
	}
	return Attempt{Identifier: answer.Data.AttemptIdentifier, Address: answer.Data.Address, Instructions: answer.Data.Instructions,
		Paste: answer.Data.Paste, Expires: time.UnixMilli(int64(answer.Data.Time.Expires))}, nil
}

// SignInStatus is the state of provider's attempt, and why it failed.
func (accounts *Accounts) SignInStatus(callContext context.Context, provider string, attempt string) (string, string, error) {
	var answer struct {
		Data struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"data"`
	}
	var err error = accounts.get(callContext, "/api/integration/"+url.PathEscape(provider)+"/connect/oauth/"+url.PathEscape(attempt),
		&answer)
	if err != nil {
		return "", "", err
	}
	return answer.Data.Status, answer.Data.Message, nil
}

// CompleteSignIn hands provider's attempt the code its page showed. The
// code is in no error it answers.
func (accounts *Accounts) CompleteSignIn(callContext context.Context, provider string, attempt string, code string) error {
	var body struct {
		Code string `json:"code"`
	}
	body.Code = code
	var err error = accounts.client.do(callContext, http.MethodPost,
		"/api/integration/"+url.PathEscape(provider)+"/connect/oauth/"+url.PathEscape(attempt)+"/complete", body, nil)
	return withoutSecret(err, code)
}

// CancelSignIn ends provider's attempt unfinished.
func (accounts *Accounts) CancelSignIn(callContext context.Context, provider string, attempt string) error {
	return accounts.client.do(callContext, http.MethodDelete,
		"/api/integration/"+url.PathEscape(provider)+"/connect/oauth/"+url.PathEscape(attempt), nil, nil)
}

// Disconnect removes the stored sign-in credential.
func (accounts *Accounts) Disconnect(callContext context.Context, credential string) error {
	return accounts.client.do(callContext, http.MethodDelete, "/api/credential/"+url.PathEscape(credential), nil, nil)
}

// ChatModels are the chat models of the providers connected, among
// integrations, by name.
func (accounts *Accounts) ChatModels(callContext context.Context, connected []Integration) ([]Model, error) {
	var signedIn map[string]bool = map[string]bool{}
	var integration Integration
	for _, integration = range connected {
		if len(integration.Connections) > 0 {
			signedIn[integration.Identifier] = true
		}
	}
	var providers struct {
		Data []struct {
			Identifier            string `json:"id"`
			IntegrationIdentifier string `json:"integrationID"`
		} `json:"data"`
	}
	var err error = accounts.get(callContext, "/api/provider", &providers)
	if err != nil {
		return nil, err
	}
	var integrationOf map[string]string = map[string]string{}
	var provider struct {
		Identifier            string `json:"id"`
		IntegrationIdentifier string `json:"integrationID"`
	}
	for _, provider = range providers.Data {
		integrationOf[provider.Identifier] = provider.IntegrationIdentifier
	}
	var models struct {
		Data []struct {
			Identifier         string `json:"id"`
			ProviderIdentifier string `json:"providerID"`
			Name               string `json:"name"`
			Type               string `json:"type"`
		} `json:"data"`
	}
	err = accounts.get(callContext, "/api/model?types=chat", &models)
	if err != nil {
		return nil, err
	}
	var found []Model = []Model{}
	var model struct {
		Identifier         string `json:"id"`
		ProviderIdentifier string `json:"providerID"`
		Name               string `json:"name"`
		Type               string `json:"type"`
	}
	for _, model = range models.Data {
		var integration string = integrationOf[model.ProviderIdentifier]
		if integration == "" {
			integration = model.ProviderIdentifier
		}
		if !signedIn[integration] || (model.Type != "" && model.Type != "chat") {
			continue
		}
		var label string = model.Name
		if label == "" {
			label = model.Identifier
		}
		found = append(found, Model{Name: model.ProviderIdentifier + "/" + model.Identifier, Label: label, Provider: model.ProviderIdentifier})
	}
	var byName func(left int, right int) bool = func(left int, right int) bool { return found[left].Name < found[right].Name }
	sort.SliceStable(found, byName)
	return found, nil
}

// DefaultModel is the model OpenCode would pick, provider/model, empty
// when it has none.
func (accounts *Accounts) DefaultModel(callContext context.Context) (string, error) {
	var answer struct {
		Data *struct {
			Identifier         string `json:"id"`
			ProviderIdentifier string `json:"providerID"`
		} `json:"data"`
	}
	var err error = accounts.get(callContext, "/api/model/default", &answer)
	if err != nil || answer.Data == nil || answer.Data.Identifier == "" {
		return "", err
	}
	return answer.Data.ProviderIdentifier + "/" + answer.Data.Identifier, nil
}

// get asks path and reads its answer.
func (accounts *Accounts) get(callContext context.Context, path string, answer any) error {
	return accounts.client.do(callContext, http.MethodGet, path, nil, answer)
}

// withoutSecret is err with secret, should OpenCode have said it back,
// replaced: a key or code is never put in an error, a log or a chat.
func withoutSecret(err error, secret string) error {
	if err == nil || strings.TrimSpace(secret) == "" || !strings.Contains(err.Error(), secret) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "[hidden]"))
}

// SignedInProviders are the providers an OpenCode whose data folder is
// folder keeps a stored sign-in of, by name: asked of a short-lived
// server, program run in environment (that OpenCode's own, finding
// folder), its sign-ins left as they are; none when folder holds no
// opencode.db, or program is empty, OpenCode not being installed.
func SignedInProviders(callContext context.Context, program string, environment []string, folder string) []string {
	return signedInProviders(callContext, program, environment, folder, nil)
}

// signedInProviders is SignedInProviders with launch starting the server.
func signedInProviders(callContext context.Context, program string, environment []string, folder string,
	launch launchServer) []string {
	var information os.FileInfo
	var err error
	information, err = os.Stat(filepath.Join(folder, "opencode.db"))
	if err != nil || information.IsDir() {
		return nil
	}
	var accounts *Accounts
	accounts, err = openAccountsOn(program, environment, launch)
	if err != nil {
		return nil
	}
	defer accounts.Stop()
	var found []Integration
	found, err = accounts.Integrations(callContext)
	if err != nil {
		return nil
	}
	var names []string
	var integration Integration
	for _, integration = range found {
		if len(integration.Connections) > 0 {
			names = append(names, integration.Name)
		}
	}
	return names
}
