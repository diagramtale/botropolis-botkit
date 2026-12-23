// Tests of a launcher's Codex account outside a session, and of a
// session's effort fitted to its model, against the fake app-server
// answering as Codex 0.172.0 does.

package codex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// openOn opens Accounts on fake.
func openOn(test *testing.T, fake *fakeAppServer) *CodexAccounts {
	var accounts *CodexAccounts
	var err error
	accounts, err = openAccountsOn("/opt/codex/bin/codex", []string{"CODEX_HOME=/launchers/work"}, fake.launch)
	if err != nil {
		test.Fatalf("openAccountsOn: %v", err)
	}
	test.Cleanup(accounts.Stop)
	return accounts
}

// testContext is a context that ends with the test, or after a while.
func testContext(test *testing.T) context.Context {
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	test.Cleanup(cancel)
	return callContext
}

// TestAccountsRunTheLaunchersAppServerAndReadItsAccount checks the
// command, its environment, the handshake and account/read, signed out
// and signed in.
func TestAccountsRunTheLaunchersAppServerAndReadItsAccount(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	if fake.command.Path != "/opt/codex/bin/codex" || !reflect.DeepEqual(fake.launchedArguments(), []string{"app-server"}) ||
		!reflect.DeepEqual(fake.command.Env, []string{"CODEX_HOME=/launchers/work"}) {
		test.Errorf("the app-server ran as %s %q in %q", fake.command.Path, fake.launchedArguments(), fake.command.Env)
	}
	var account CodexAccount
	var err error
	account, err = accounts.Account(testContext(test))
	if err != nil || account != (CodexAccount{}) {
		test.Errorf("signed out, Account = %+v, %v; want nothing", account, err)
	}
	// initialized is a notification, answered by nothing: the fake has read
	// it once it has answered account/read, which follows it on the pipe
	if len(fake.requests("initialize")) != 1 || len(fake.requests("initialized")) != 1 {
		test.Errorf("the handshake was not made")
	}
	fake.mutex.Lock()
	fake.account = map[string]any{"type": "chatgpt", "email": "dev@example.com", "planType": "pro"}
	fake.mutex.Unlock()
	account, err = accounts.Account(testContext(test))
	if err != nil || account != (CodexAccount{Kind: "chatgpt", Email: "dev@example.com", Plan: "pro"}) {
		test.Errorf("signed in, Account = %+v, %v", account, err)
	}
}

// TestAMissingCodexIsTheLauncherMissing checks a program not on the
// machine.
func TestAMissingCodexIsTheLauncherMissing(test *testing.T) {
	var err error
	_, err = OpenAccounts("/nowhere/codex-not-installed", nil)
	if !errors.Is(err, agent.ErrLauncherMissing) {
		test.Errorf("OpenAccounts on a missing program = %v, want ErrLauncherMissing", err)
	}
}

// TestADeviceCodeSignInShowsItsAddressAndCodeAndEndsAsCodexSays checks
// the device code's start and its end, a success and a failure.
func TestADeviceCodeSignInShowsItsAddressAndCodeAndEndsAsCodexSays(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var login CodexLogin
	var err error
	login, err = accounts.StartLogin(testContext(test), LoginDeviceCode, "")
	if err != nil {
		test.Fatalf("StartLogin: %v", err)
	}
	if login != (CodexLogin{Identifier: "login_device", Address: "https://auth.example/codex/device", UserCode: "ABCD-1234"}) {
		test.Errorf("the device code's login = %+v", login)
	}
	if fake.requests("account/login/start")[0]["type"] != "chatgptDeviceCode" {
		test.Errorf("account/login/start was sent %v", fake.requests("account/login/start"))
	}
	fake.completeLogin("login_device", "")
	err = accounts.WaitLogin(testContext(test), "login_device")
	if err != nil {
		test.Errorf("a sign-in that succeeded waited with %v", err)
	}
	login, err = accounts.StartLogin(testContext(test), LoginDeviceCode, "")
	if err != nil {
		test.Fatalf("StartLogin again: %v", err)
	}
	fake.completeLogin(login.Identifier, "the code expired")
	err = accounts.WaitLogin(testContext(test), login.Identifier)
	if err == nil || !strings.Contains(err.Error(), "the code expired") {
		test.Errorf("a sign-in that failed waited with %v, want its reason", err)
	}
}

// TestABrowserSignInShowsItsLinkAndCanBeCancelled checks the browser
// link's start, and its cancel ending the sign-in as Codex reports it.
func TestABrowserSignInShowsItsLinkAndCanBeCancelled(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var login CodexLogin
	var err error
	login, err = accounts.StartLogin(testContext(test), LoginBrowser, "")
	if err != nil || login != (CodexLogin{Identifier: "login_browser", Address: "https://auth.example/oauth/authorize"}) {
		test.Fatalf("StartLogin = %+v, %v", login, err)
	}
	var waitContext context.Context
	var cancel context.CancelFunc
	waitContext, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = accounts.WaitLogin(waitContext, login.Identifier)
	if !errors.Is(err, context.DeadlineExceeded) {
		test.Errorf("waiting on a sign-in Codex has not ended = %v, want the context's end", err)
	}
	err = accounts.CancelLogin(testContext(test), login.Identifier)
	if err != nil || fake.requests("account/login/cancel")[0]["loginId"] != "login_browser" {
		test.Errorf("CancelLogin = %v, sent %v", err, fake.requests("account/login/cancel"))
	}
	err = accounts.WaitLogin(testContext(test), login.Identifier)
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		test.Errorf("waiting on a cancelled sign-in = %v, want Codex's reason", err)
	}
}

// TestASignInEndsOnceHoweverOftenCodexSaysSoOrItIsWaitedOn checks a second
// account/login/completed for one sign-in, which must not stall the
// server's answers, and two waits getting the same outcome.
func TestASignInEndsOnceHoweverOftenCodexSaysSoOrItIsWaitedOn(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var login CodexLogin
	var err error
	login, err = accounts.StartLogin(testContext(test), LoginDeviceCode, "")
	if err != nil {
		test.Fatalf("StartLogin: %v", err)
	}
	fake.completeLogin(login.Identifier, "")
	fake.completeLogin(login.Identifier, "a late failure")
	fake.completeLogin("never-started", "")
	_, err = accounts.Account(testContext(test))
	if err != nil {
		test.Fatalf("after the repeated completions, Account = %v", err)
	}
	var wait int
	for wait = 0; wait < 2; wait++ {
		err = accounts.WaitLogin(testContext(test), login.Identifier)
		if err != nil {
			test.Errorf("wait %d on a sign-in that succeeded = %v", wait+1, err)
		}
	}
}

// TestAFailedHandshakeStopsTheServerAndSaysWhy checks OpenAccounts on an
// app-server that refuses initialize.
func TestAFailedHandshakeStopsTheServerAndSaysWhy(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.failInitialize = true
	var err error
	_, err = openAccountsOn("codex", nil, fake.launch)
	if err == nil || !strings.Contains(err.Error(), "bad config.toml") {
		test.Errorf("openAccountsOn with initialize refused = %v, want Codex's reason", err)
	}
	if !fake.wasStopped() {
		test.Error("the app-server was left running")
	}
}

// TestASecretKeySignInSendsTheKeyAndAnythingElseIsRefusedUnasked checks the
// API key's sign-in, one with no key, and a method that is none.
func TestASecretKeySignInSendsTheKeyAndAnythingElseIsRefusedUnasked(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var logged *bytes.Buffer = &bytes.Buffer{}
	var before io.Writer = log.Writer()
	log.SetOutput(logged)
	var restore func() = func() { log.SetOutput(before) }
	test.Cleanup(restore)
	var login CodexLogin
	var err error
	login, err = accounts.StartLogin(testContext(test), LoginSecretKey, "sk-test-key")
	if err != nil || login != (CodexLogin{}) {
		test.Errorf("an API key's StartLogin = %+v, %v; want it over", login, err)
	}
	// the fake sends the key's completion, naming no sign-in, after its
	// answer and before account/read's, so it has been read once that is
	_, err = accounts.Account(testContext(test))
	if err != nil {
		test.Errorf("Account after the key's sign-in: %v", err)
	}
	log.SetOutput(before)
	if logged.Len() != 0 {
		test.Errorf("the key's sign-in completion was logged: %s", logged)
	}
	var sent []map[string]any = fake.requests("account/login/start")
	if len(sent) != 1 || sent[0]["type"] != "apiKey" || sent[0]["apiKey"] != "sk-test-key" {
		test.Errorf("account/login/start was sent %v", sent)
	}
	_, err = accounts.StartLogin(testContext(test), LoginSecretKey, "")
	if err == nil {
		test.Errorf("an API key sign-in with no key was started")
	}
	_, err = accounts.StartLogin(testContext(test), "amazonBedrock", "")
	if err == nil {
		test.Errorf("a method that is not one of the three was started")
	}
	if len(fake.requests("account/login/start")) != 1 {
		test.Errorf("a refused sign-in reached Codex: %v", fake.requests("account/login/start"))
	}
	err = accounts.WaitLogin(testContext(test), "never-started")
	if err == nil {
		test.Errorf("waiting on a sign-in never started did not fail")
	}
}

// TestModelsReadsEveryPageWithItsEfforts checks model/list across pages.
func TestModelsReadsEveryPageWithItsEfforts(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.models = []map[string]any{
		codexModel("gpt-6.2-sol", true, "low", "low", "medium", "high"),
		codexModel("gpt-6-luna", false, "medium", "low", "medium"),
		codexModel("gpt-5.5", false, "medium", "low", "medium", "high", "xhigh"),
	}
	var accounts *CodexAccounts = openOn(test, fake)
	var models []CodexModel
	var err error
	models, err = accounts.Models(testContext(test))
	if err != nil {
		test.Fatalf("Models: %v", err)
	}
	var want []CodexModel = []CodexModel{
		{Identifier: "gpt-6.2-sol", DisplayName: "GPT-6.2-SOL", Default: true, DefaultEffort: "low", Efforts: []string{"low", "medium", "high"}},
		{Identifier: "gpt-6-luna", DisplayName: "GPT-6-LUNA", DefaultEffort: "medium", Efforts: []string{"low", "medium"}},
		{Identifier: "gpt-5.5", DisplayName: "GPT-5.5", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high", "xhigh"}},
	}
	if !reflect.DeepEqual(models, want) {
		test.Errorf("Models = %+v, want %+v", models, want)
	}
	if len(fake.requests("model/list")) != 2 || fake.requests("model/list")[0]["includeHidden"] != true {
		test.Errorf("model/list was sent %v, want two pages with hidden models", fake.requests("model/list"))
	}
}

// TestUsageOutsideASessionReadsThePlansLimits checks the accounts' usage
// read against the recorded limits.
func TestUsageOutsideASessionReadsThePlansLimits(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var usage agent.Usage
	var err error
	usage, err = accounts.Usage(testContext(test))
	if err != nil || usage.Plan == "" || len(usage.Limits) == 0 {
		test.Errorf("Usage = %+v, %v; want the recorded plan and limits", usage, err)
	}
}

// TestNewestThreadOutsideASessionIsTheFoldersNewest checks the thread a
// Continue would resume is read with no session, and none when there is
// none.
func TestNewestThreadOutsideASessionIsTheFoldersNewest(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var thread string
	var err error
	thread, err = accounts.NewestThread(testContext(test), "/work")
	if err != nil || thread != "" {
		test.Errorf("NewestThread with no thread = %q, %v; want none", thread, err)
	}
	fake.mutex.Lock()
	fake.threads = []string{"thr_newest"}
	fake.mutex.Unlock()
	thread, err = accounts.NewestThread(testContext(test), "/work")
	if err != nil || thread != "thr_newest" {
		test.Errorf("NewestThread = %q, %v; want thr_newest", thread, err)
	}
}

// TestEffortForKeepsASupportedEffortElseTheModelsDefault checks the rule
// a session's effort follows.
func TestEffortForKeepsASupportedEffortElseTheModelsDefault(test *testing.T) {
	var models []CodexModel = []CodexModel{
		{Identifier: "gpt-6-luna", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}},
	}
	type effortCase struct {
		model  string
		wanted string
		effort string
	}
	var cases []effortCase = []effortCase{
		{"gpt-6-luna", "high", "high"},
		{"gpt-6-luna", "max", "medium"},
		{"gpt-unlisted", "max", "max"},
	}
	var each effortCase
	for _, each = range cases {
		var effort string = EffortFor(models, each.model, each.wanted)
		if effort != each.effort {
			test.Errorf("EffortFor(%s, %s) = %s, want %s", each.model, each.wanted, effort, each.effort)
		}
	}
}

// TestASessionsTurnsRunAtTheEffortItsModelSupports checks the effort a
// turn is started with: the default of the model the thread runs on, as
// thread/start answers it, for an effort it lacks, the
// effort asked once the session switches to a model that has it, and the
// effort asked, OnWarning told, when the models cannot be read, at a
// switch or as the session opens.
func TestASessionsTurnsRunAtTheEffortItsModelSupports(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.models = []map[string]any{
		codexModel("gpt-fake", false, "medium", "low", "medium"),
		codexModel("gpt-6.2-sol", true, "low", "low", "medium", "high", "xhigh"),
	}
	var session *CodexSession = startOn(test, fake, botRequest(test.TempDir()))
	var err error
	_, err = session.Ask("chat", "hello", nil)
	if err != nil {
		test.Fatalf("Ask: %v", err)
	}
	_, err = session.SwitchModel(testContext(test), "gpt-6.2-sol")
	if err != nil {
		test.Fatalf("SwitchModel: %v", err)
	}
	_, err = session.Ask("chat", "again", nil)
	if err != nil {
		test.Fatalf("Ask again: %v", err)
	}
	var turns []map[string]any = fake.requests("turn/start")
	if len(turns) != 2 || turns[0]["effort"] != "medium" || turns[1]["effort"] != "high" {
		test.Errorf("the turns' efforts were %v, want medium on gpt-fake, the thread's model, then high on gpt-6.2-sol", turns)
	}

	fake.mutex.Lock()
	fake.failModels = true
	fake.mutex.Unlock()
	_, err = session.SwitchModel(testContext(test), "gpt-fake")
	if err != nil {
		test.Fatalf("SwitchModel back: %v", err)
	}
	_, err = session.Ask("chat", "once more", nil)
	if err != nil {
		test.Fatalf("Ask once more: %v", err)
	}
	if fake.requests("turn/start")[2]["effort"] != "high" {
		test.Errorf("with the models unreadable at the switch, the turn ran at %v, want the effort asked, high",
			fake.requests("turn/start")[2]["effort"])
	}

	var failing *fakeAppServer = newFakeAppServer(test)
	failing.failModels = true
	var warnings []string
	var request agent.SessionRequest = botRequest(test.TempDir())
	var warned func(warning string) = func(warning string) {
		warnings = append(warnings, warning)
	}
	request.OnWarning = warned
	var unread *CodexSession = startOn(test, failing, request)
	_, err = unread.Ask("chat", "hello", nil)
	if err != nil {
		test.Fatalf("Ask with no models: %v", err)
	}
	if failing.requests("turn/start")[0]["effort"] != "high" || len(warnings) != 1 {
		test.Errorf("with no models, the turn ran at %v and %d warnings were told", failing.requests("turn/start")[0]["effort"],
			len(warnings))
	}
}

// TestASignInCompletedAsSoonAsItStartsIsNotLost checks a completion read
// straight after account/login/start's answer, which must find the
// sign-in already registered.
func TestASignInCompletedAsSoonAsItStartsIsNotLost(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.completeAtOnce = true
	var accounts *CodexAccounts = openOn(test, fake)
	var login CodexLogin
	var err error
	login, err = accounts.StartLogin(testContext(test), LoginDeviceCode, "")
	if err != nil {
		test.Fatalf("StartLogin: %v", err)
	}
	err = accounts.WaitLogin(testContext(test), login.Identifier)
	if err != nil {
		test.Errorf("a sign-in completed at once waited with %v, want its success", err)
	}
}

// TestASignInsWaitEndsWhenCodexDies checks WaitLogin when the server's
// output ends mid sign-in, and one that ended before still answering its
// own outcome.
func TestASignInsWaitEndsWhenCodexDies(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	var accounts *CodexAccounts = openOn(test, fake)
	var ended CodexLogin
	var err error
	ended, err = accounts.StartLogin(testContext(test), LoginBrowser, "")
	if err != nil {
		test.Fatalf("StartLogin: %v", err)
	}
	fake.completeLogin(ended.Identifier, "")
	err = accounts.WaitLogin(testContext(test), ended.Identifier)
	if err != nil {
		test.Fatalf("the first sign-in waited with %v", err)
	}
	var running CodexLogin
	running, err = accounts.StartLogin(testContext(test), LoginDeviceCode, "")
	if err != nil {
		test.Fatalf("StartLogin: %v", err)
	}
	fake.Stop(0)
	err = accounts.WaitLogin(testContext(test), running.Identifier)
	if !errors.Is(err, errConnectionClosed) {
		test.Errorf("waiting on a sign-in when Codex died = %v, want errConnectionClosed", err)
	}
	err = accounts.WaitLogin(testContext(test), ended.Identifier)
	if err != nil {
		test.Errorf("a sign-in that ended before Codex died waited with %v, want its success", err)
	}
}

// TestASignInWithNothingToShowIsRefusedAndCancelled checks a sign-in
// Codex started with no address: refused, and cancelled on Codex's side.
func TestASignInWithNothingToShowIsRefusedAndCancelled(test *testing.T) {
	var fake *fakeAppServer = newFakeAppServer(test)
	fake.noAddress = true
	var accounts *CodexAccounts = openOn(test, fake)
	var err error
	_, err = accounts.StartLogin(testContext(test), LoginBrowser, "")
	if err == nil {
		test.Fatalf("a sign-in with no link to show was started")
	}
	var cancelled []map[string]any = fake.requests("account/login/cancel")
	if len(cancelled) != 1 || cancelled[0]["loginId"] != "login_browser" {
		test.Errorf("account/login/cancel was sent %v, want the sign-in cancelled", cancelled)
	}
	err = accounts.WaitLogin(testContext(test), "login_browser")
	if err == nil {
		test.Errorf("a refused sign-in could be waited on")
	}
}
