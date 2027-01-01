// A launcher's Codex account outside any session: a short-lived `codex
// app-server` that reads the account, signs it in (device code, browser
// link or secret key), lists the models and reads the plan's limits.

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"slices"
	"sync"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// The ways account/login/start signs an account in.
const (
	// LoginDeviceCode is ChatGPT by device code: an address to open on any
	// device and a one-time code to enter there.
	LoginDeviceCode string = "chatgptDeviceCode"
	// LoginBrowser is ChatGPT by a link whose page redirects to localhost,
	// so it finishes only in a browser on the server's own machine.
	LoginBrowser string = "chatgpt"
	// LoginSecretKey is an OpenAI secret key, kept in Codex's own store.
	LoginSecretKey string = "apiKey"
)

// CodexAccount is what a launcher's Codex is signed in as.
type CodexAccount struct {
	// Kind is account/read's account type, "chatgpt" or "apiKey"; empty
	// when signed out.
	Kind string
	// Email is a ChatGPT account's address.
	Email string
	// Plan is a ChatGPT account's plan.
	Plan string
}

// CodexLogin is a sign-in started: what the person is shown, and the id
// its end is waited on by. A secret key's sign-in is over when it is
// started, and has none.
type CodexLogin struct {
	// Identifier is the sign-in's id, which WaitLogin and CancelLogin take.
	Identifier string
	// Address is the page the person opens: the device code's
	// verification address, or the browser link.
	Address string
	// UserCode is the device code's one-time code.
	UserCode string
}

// CodexModel is one model model/list offers. Its Identifier is the name
// thread/start and turn/start take: on Codex 0.172.0 a model's id and its
// model name are the same.
type CodexModel struct {
	// Identifier is the model's id.
	Identifier string
	// DisplayName is the name Codex shows for it.
	DisplayName string
	// Default is set for the model Codex runs when none is named.
	Default bool
	// Hidden is set for a model Codex leaves out of its own picker.
	Hidden bool
	// DefaultEffort is the effort a turn on it runs at when none is asked.
	DefaultEffort string
	// Efforts are the efforts it supports.
	Efforts []string
}

// CodexAccounts is a launcher's short-lived app-server, answering for its
// account and models until Stop.
type CodexAccounts struct {
	server launchedServer
	link   *connection
	// mutex guards logins.
	mutex sync.Mutex
	// logins are the sign-ins started here, by their id.
	logins   map[string]*loginState
	stopOnce sync.Once
}

// loginState is one sign-in started: done is closed once it ended, its
// outcome then set.
type loginState struct {
	done    chan struct{}
	outcome error
}

// OpenAccounts starts program, Codex's, as `codex app-server` in
// environment, the whole environment it runs in (the launcher's own, its
// CODEX_HOME set), and makes the handshake. A program not on this machine
// is agent.ErrLauncherMissing.
func OpenAccounts(program string, environment []string) (*CodexAccounts, error) {
	return openAccountsOn(program, environment, launchProcess)
}

// openAccountsOn is OpenAccounts with launch starting the server.
func openAccountsOn(program string, environment []string, launch launchServer) (*CodexAccounts, error) {
	if program == "" {
		program = defaultProgram
	}
	var command *exec.Cmd = exec.Command(program, "app-server")
	command.Dir = os.TempDir()
	command.Env = environment
	var server launchedServer
	var err error
	server, err = launch(command)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("codex: %s: %w", program, agent.ErrLauncherMissing)
		}
		return nil, fmt.Errorf("codex: starting %s: %w", program, err)
	}
	var accounts *CodexAccounts = &CodexAccounts{server: server, logins: map[string]*loginState{}}
	accounts.link = newConnection(server.input, accounts.notified, refuseRequest)
	var readOutput func() = func() {
		defer server.output.Close()
		accounts.link.read(server.output)
	}
	go readOutput()
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	err = handshake(callContext, accounts.link)
	if err != nil {
		accounts.Stop()
		var ended error = server.process.Wait()
		if ended != nil {
			return nil, fmt.Errorf("%w (%v)", err, ended)
		}
		return nil, err
	}
	return accounts, nil
}

// handshake is the app-server's initialize and initialized.
func handshake(callContext context.Context, link *connection) error {
	var err error = link.call(callContext, "initialize",
		map[string]any{"clientInfo": map[string]string{"name": clientName, "version": "1"}}, nil)
	if err != nil {
		return err
	}
	return link.notify("initialized", nil)
}

// notified ends the sign-in account/login/completed names; one that
// cannot be read, names no sign-in started here, or names one already
// ended is logged and dropped, never blocking the reading goroutine. An
// API key's sign-in, over when StartLogin returns, is completed naming no
// sign-in and succeeding: it is dropped unlogged.
func (accounts *CodexAccounts) notified(method string, parameters json.RawMessage) {
	if method != "account/login/completed" {
		return
	}
	var completed struct {
		Identifier *string `json:"loginId"`
		Success    bool    `json:"success"`
		Error      *string `json:"error"`
	}
	if json.Unmarshal(parameters, &completed) != nil {
		log.Printf("codex: an unreadable account/login/completed: %s", parameters)
		return
	}
	if completed.Identifier == nil && completed.Success {
		return
	}
	if completed.Identifier == nil {
		log.Printf("codex: an account/login/completed naming no sign-in: %s", parameters)
		return
	}
	var outcome error
	if !completed.Success {
		var reason string = "the sign-in did not complete"
		if completed.Error != nil && *completed.Error != "" {
			reason = *completed.Error
		}
		outcome = fmt.Errorf("codex: %s", reason)
	}
	accounts.mutex.Lock()
	defer accounts.mutex.Unlock()
	var state *loginState = accounts.logins[*completed.Identifier]
	if state == nil {
		log.Printf("codex: account/login/completed for sign-in %s, not started here", *completed.Identifier)
		return
	}
	select {
	case <-state.done:
		log.Printf("codex: account/login/completed again for sign-in %s, already ended", *completed.Identifier)
		return
	default:
	}
	state.outcome = outcome
	close(state.done)
}

// Account reads what the launcher is signed in as; Kind is empty when it
// is signed out.
func (accounts *CodexAccounts) Account(callContext context.Context) (CodexAccount, error) {
	var answer struct {
		Account *struct {
			Kind  string  `json:"type"`
			Email *string `json:"email"`
			Plan  *string `json:"planType"`
		} `json:"account"`
	}
	var err error = accounts.link.call(callContext, "account/read", map[string]any{}, &answer)
	if err != nil {
		return CodexAccount{}, err
	}
	if answer.Account == nil {
		return CodexAccount{}, nil
	}
	var account CodexAccount = CodexAccount{Kind: answer.Account.Kind}
	if answer.Account.Email != nil {
		account.Email = *answer.Account.Email
	}
	if answer.Account.Plan != nil {
		account.Plan = *answer.Account.Plan
	}
	return account, nil
}

// StartLogin starts a sign-in by method, LoginDeviceCode, LoginBrowser or
// LoginSecretKey with secretKey; any other method, or a secret key's
// with no key, is refused before Codex is asked. A secret key's sign-in is
// over when it returns; Codex keeps any key without checking it, so a
// caller learns whether it works from Usage or a turn, never from this.
// A sign-in whose context ends after Codex was asked is never learned
// of: Codex ends it at the next StartLogin, or Stop.
func (accounts *CodexAccounts) StartLogin(callContext context.Context, method string, secretKey string) (CodexLogin, error) {
	var parameters map[string]any = map[string]any{"type": method}
	switch method {
	case LoginDeviceCode, LoginBrowser:
	case LoginSecretKey:
		if secretKey == "" {
			return CodexLogin{}, errors.New("codex: a secret key sign-in needs the key")
		}
		parameters["apiKey"] = secretKey
	default:
		return CodexLogin{}, fmt.Errorf("codex: %q is not a sign-in method", method)
	}
	var answer struct {
		Identifier    string `json:"loginId"`
		AuthAddress   string `json:"authUrl"`
		VerifyAddress string `json:"verificationUrl"`
		UserCode      string `json:"userCode"`
	}
	// The sign-in is registered on the reading goroutine, before Codex's
	// account/login/completed for it can be read.
	var registered func(result json.RawMessage) = func(result json.RawMessage) {
		var started struct {
			Identifier string `json:"loginId"`
		}
		if json.Unmarshal(result, &started) != nil || started.Identifier == "" {
			return
		}
		accounts.mutex.Lock()
		accounts.logins[started.Identifier] = &loginState{done: make(chan struct{})}
		accounts.mutex.Unlock()
	}
	var err error = accounts.link.callThen(callContext, "account/login/start", parameters, &answer, registered)
	if err != nil {
		return CodexLogin{}, err
	}
	var login CodexLogin = CodexLogin{Identifier: answer.Identifier, Address: answer.AuthAddress, UserCode: answer.UserCode}
	if method == LoginDeviceCode {
		login.Address = answer.VerifyAddress
	}
	if method != LoginSecretKey && (login.Identifier == "" || login.Address == "") {
		accounts.forget(login.Identifier)
		if login.Identifier != "" {
			var err error = accounts.CancelLogin(callContext, login.Identifier)
			if err != nil {
				log.Printf("codex: cancelling sign-in %s, which answered nothing to show: %v", login.Identifier, err)
			}
		}
		return CodexLogin{}, errors.New("codex: account/login/start answered no sign-in to wait on")
	}
	return login, nil
}

// forget drops the sign-in identifier names.
func (accounts *CodexAccounts) forget(identifier string) {
	accounts.mutex.Lock()
	delete(accounts.logins, identifier)
	accounts.mutex.Unlock()
}

// WaitLogin waits for the sign-in identifier names to end: nil when it
// succeeded, its reason when it failed, the context's error when it ends
// first, and an error when the server stops first. Every wait on one
// sign-in, before or after it ended, gets the same outcome.
func (accounts *CodexAccounts) WaitLogin(callContext context.Context, identifier string) error {
	accounts.mutex.Lock()
	var state *loginState = accounts.logins[identifier]
	accounts.mutex.Unlock()
	if state == nil {
		return fmt.Errorf("codex: no sign-in %q was started here", identifier)
	}
	select {
	case <-state.done:
		return state.outcome
	default:
	}
	select {
	case <-state.done:
		return state.outcome
	case <-callContext.Done():
		return callContext.Err()
	case <-accounts.link.done:
		return errConnectionClosed
	}
}

// CancelLogin cancels the sign-in identifier names.
func (accounts *CodexAccounts) CancelLogin(callContext context.Context, identifier string) error {
	return accounts.link.call(callContext, "account/login/cancel", map[string]any{"loginId": identifier}, nil)
}

// Models lists every model model/list offers, hidden ones included and
// marked, in its order.
func (accounts *CodexAccounts) Models(callContext context.Context) ([]CodexModel, error) {
	return listModels(callContext, accounts.link)
}

// Usage reads the account's plan and its limits, the shortest first, as
// a session's Usage does.
func (accounts *CodexAccounts) Usage(callContext context.Context) (agent.Usage, error) {
	return readUsage(callContext, accounts.link)
}

// NewestThread is the identifier of folder's newest unarchived thread,
// the one a session started there with Continue resumes; empty when it
// has none.
func (accounts *CodexAccounts) NewestThread(callContext context.Context, folder string) (string, error) {
	return newestThread(callContext, accounts.link, folder)
}

// Stop ends the server and everything it started.
func (accounts *CodexAccounts) Stop() {
	var stop func() = func() {
		accounts.server.process.Stop(stopGrace)
	}
	accounts.stopOnce.Do(stop)
}

// supportedEffort is one effort of model/list's supportedReasoningEfforts.
type supportedEffort struct {
	Effort string `json:"reasoningEffort"`
}

// listedModel is one model of model/list's answer.
type listedModel struct {
	Identifier    string            `json:"id"`
	DisplayName   string            `json:"displayName"`
	Default       bool              `json:"isDefault"`
	Hidden        bool              `json:"hidden"`
	DefaultEffort string            `json:"defaultReasoningEffort"`
	Efforts       []supportedEffort `json:"supportedReasoningEfforts"`
}

// listModels reads every page of model/list; a cursor answered twice
// ends the list, so a server repeating one is not read forever.
func listModels(callContext context.Context, link *connection) ([]CodexModel, error) {
	return listModelsUntil(callContext, link, "")
}

// Exact fitting needs only the first matching record. Once found, a
// failure fetching unrelated pages must not undo its effort limits.
func listModelsUntil(callContext context.Context, link *connection, target string) ([]CodexModel, error) {
	var models []CodexModel
	var cursor string
	var seen map[string]bool = map[string]bool{}
	for {
		var parameters map[string]any = map[string]any{"includeHidden": true}
		if cursor != "" {
			parameters["cursor"] = cursor
		}
		var answer struct {
			Data       []listedModel `json:"data"`
			NextCursor *string       `json:"nextCursor"`
		}
		var err error = link.call(callContext, "model/list", parameters, &answer)
		if err != nil {
			return nil, err
		}
		var listed listedModel
		for _, listed = range answer.Data {
			var model CodexModel = CodexModel{Identifier: listed.Identifier, DisplayName: listed.DisplayName,
				Default: listed.Default, Hidden: listed.Hidden, DefaultEffort: listed.DefaultEffort}
			var each supportedEffort
			for _, each = range listed.Efforts {
				model.Efforts = append(model.Efforts, each.Effort)
			}
			models = append(models, model)
			if target != "" && model.Identifier == target {
				return models, nil
			}
		}
		if answer.NextCursor == nil || *answer.NextCursor == "" || seen[*answer.NextCursor] {
			return models, nil
		}
		cursor = *answer.NextCursor
		seen[cursor] = true
	}
}

// EffortFor returns the SDK's choice for a requested effort:
// wanted when the model supports it, else the model's own default; wanted
// when models do not name the model, or name it with no efforts or no
// default.
func EffortFor(models []CodexModel, model string, wanted string) string {
	return selectEffort(models, model, wanted, false).Selected
}

func selectEffort(models []CodexModel, model string, wanted string, exactResume bool) agent.CodexEffortSelection {
	var selection agent.CodexEffortSelection = agent.CodexEffortSelection{Model: model, Requested: wanted, Selected: wanted, Support: "unknown"}
	var each CodexModel
	for _, each = range models {
		if each.Identifier != model {
			continue
		}
		if len(each.Efforts) == 0 {
			break
		}
		if slices.Contains(each.Efforts, wanted) {
			selection.Support = "supported"
		} else {
			selection.Support = "unsupported"
			if exactResume && (each.DefaultEffort == "" || !slices.Contains(each.Efforts, each.DefaultEffort)) {
				selection.Selected = ""
			} else if each.DefaultEffort != "" {
				selection.Selected = each.DefaultEffort
			}
		}
		break
	}
	return selection
}
