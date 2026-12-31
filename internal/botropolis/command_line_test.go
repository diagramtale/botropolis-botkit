// Tests of running `botropolis` against a stand-in program of ours
// (testdata/botropolis-stand-in.sh) that records its arguments, input and
// environment, and prints as the CLI does.

package botropolis

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// standIn returns the stand-in program's path, recording into a new folder.
func standIn(test *testing.T) string {
	var path string
	var err error
	if path, err = filepath.Abs("testdata/botropolis-stand-in.sh"); err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_RECORDS", test.TempDir())
	return path
}

// recorded is a file the stand-in wrote.
func recorded(test *testing.T, name string) string {
	var read []byte
	var err error
	if read, err = os.ReadFile(filepath.Join(os.Getenv("STAND_IN_RECORDS"), name)); err != nil {
		test.Fatal(err)
	}
	return string(read)
}

// TestPrivateWordsGoOnStandardInputNeverInArguments runs each command that
// carries a person's words, and the password, and checks where each went.
func TestPrivateWordsGoOnStandardInputNeverInArguments(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-password")
	var callContext context.Context = context.Background()
	var request string
	var err error
	if request, err = commandLine.CallCapability(callContext, "person-1", "inspect_act", json.RawMessage(`{"session":"private arguments"}`)); err != nil || request != "request-inspect_act" {
		test.Fatalf("request %q, %v", request, err)
	}
	if err = commandLine.Ask(callContext, "person-1", "private question", []string{"private option"}); err != nil {
		test.Fatal(err)
	}
	if err = commandLine.Send(callContext, "person-1", "private answer"); err != nil {
		test.Fatal(err)
	}
	var arguments string = recorded(test, "arguments")
	var wanted string = "capabilities call person-1 person-1 inspect_act --args - --profile onboarding\n" +
		"send person-1 --question - --profile onboarding\n" +
		"send person-1 - --profile onboarding\n"
	if arguments != wanted {
		test.Errorf("arguments:\n%s\nwanted:\n%s", arguments, wanted)
	}
	var input string = recorded(test, "input")
	var private string
	for _, private = range []string{"private arguments", "private question", "private option", "private answer", "the-password"} {
		if strings.Contains(arguments, private) {
			test.Errorf("%q is in the arguments", private)
		}
	}
	for _, private = range []string{"private arguments", "private question", "private option", "private answer"} {
		if !strings.Contains(input, private) {
			test.Errorf("%q did not go on standard input", private)
		}
	}
	if !strings.Contains(recorded(test, "environment"), "BOTROPOLIS_PASSWORD=the-password") {
		test.Errorf("the password is not in the environment")
	}
}

// TestAFailedPrivateCommandDoesNotQuoteWhatItSaid fails a send and an
// allowlist add, and checks only the allowlist add quotes the CLI.
func TestAFailedPrivateCommandDoesNotQuoteWhatItSaid(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "p")
	test.Setenv("STAND_IN_FAIL", "person-1")
	var err error = commandLine.Send(context.Background(), "person-1", "private words")
	if err == nil || strings.Contains(err.Error(), "stand-in failure") {
		test.Fatalf("got %v", err)
	}
	err = commandLine.AllowlistAdd(context.Background(), "person-1")
	if err == nil || !strings.Contains(err.Error(), "stand-in failure") {
		test.Fatalf("a failure with no private words does not quote it: %v", err)
	}
}

// TestFollowEventsDecodesEachLineAndRestarts follows the stand-in's inbox,
// a bad line after its first event: the bad line ends it, reported
// without quoting it, and it is started again, giving the first event
// again rather than skipping the line, every command stopped and waited
// for; then decodes a capability's result; then follows one that ends
// after its events, and checks it is started again and gives them again,
// as `inbox --follow` does after the done position.
func TestFollowEventsDecodesEachLineAndRestarts(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "p")
	var events string = filepath.Join(test.TempDir(), "events")
	var err error = os.WriteFile(events, []byte(`{"id":3,"type":"contact_removed","contact":"p"}
not json
{"id":4,"type":"capability_result","request":"r-1","output":{"memory":"m"}}
`), 0o600)
	if err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_EVENTS", events)
	var followContext context.Context
	var cancel context.CancelFunc
	followContext, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var received []InboxEvent
	var problems []error
	var handle func(InboxEvent) = func(event InboxEvent) {
		received = append(received, event)
		if len(received) == 2 {
			cancel()
		}
	}
	var report func(error) = func(problem error) {
		problems = append(problems, problem)
	}
	commandLine.restartDelay = time.Millisecond
	commandLine.FollowEvents(followContext, handle, report)
	if len(received) != 2 || received[0].Contact != "p" || received[1].Identifier != 3 {
		test.Fatalf("the bad line skipped, or not read again from the start: %+v", received)
	}
	if len(problems) == 0 || strings.Contains(problems[0].Error(), "not json") {
		test.Fatalf("problems %v", problems)
	}
	everyInboxEnded(test, 2)
	if err = os.WriteFile(events, []byte(`{"id":4,"type":"capability_result","request":"r-1","output":{"memory":"m"}}`+"\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	followContext, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	received = nil
	var handleOne func(InboxEvent) = func(event InboxEvent) {
		received = append(received, event)
		cancel()
	}
	commandLine.FollowEvents(followContext, handleOne, report)
	if len(received) != 1 || received[0].Request != "r-1" || string(received[0].Output) != `{"memory":"m"}` {
		test.Fatalf("events %+v", received)
	}

	test.Setenv("STAND_IN_INBOX_ENDS", "1")
	var restartContext context.Context
	var stopRestarting context.CancelFunc
	restartContext, stopRestarting = context.WithTimeout(context.Background(), 10*time.Second)
	defer stopRestarting()
	var again []InboxEvent
	var ended []error
	var handleAgain func(InboxEvent) = func(event InboxEvent) {
		again = append(again, event)
		if len(again) == 4 {
			stopRestarting()
		}
	}
	var reportEnded func(error) = func(problem error) {
		ended = append(ended, problem)
	}
	commandLine.restartDelay = time.Millisecond
	commandLine.FollowEvents(restartContext, handleAgain, reportEnded)
	if len(again) != 4 || again[2].Identifier != 4 {
		test.Fatalf("not given again after a restart: %+v", again)
	}
	if strings.Count(recorded(test, "arguments"), "inbox --follow") < 3 {
		test.Errorf("inbox --follow was not started again:\n%s", recorded(test, "arguments"))
	}
}

// TestTheChatIsReadFromTheHistoryWithThePersonAlone reads a chat of a
// text, a question with a label and a labelled option, an answer and a
// call: each message, its options' labels, and the history asked of that
// person's chat alone; then a line that is no message, refused without
// quoting it.
func TestTheChatIsReadFromTheHistoryWithThePersonAlone(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	var folder string = test.TempDir()
	test.Setenv("STAND_IN_HISTORY", folder)
	var chat string = `{"from":"person-1","type":"text","text":"hello","at":1}
{"from":"guide","type":"question","text":"Which?","options":["Mac",{"label":"iPhone","explanation":"the phone"}]}
{"from":"person-1","type":"answer","picked":["iPhone"],"question_text":"Which?"}

{"from":"person-1","type":"capability_call","capability":"inspect_open"}
`
	var err error
	if err = os.WriteFile(filepath.Join(folder, "person-1"), []byte(chat), 0o600); err != nil {
		test.Fatal(err)
	}
	var messages []HistoryMessage
	if messages, err = commandLine.Latest(context.Background(), "person-1", 40); err != nil {
		test.Fatal(err)
	}
	if len(messages) != 4 || messages[0].Text != "hello" || messages[0].From != "person-1" || messages[1].Type != MessageQuestion || strings.Join(messages[1].OptionLabels(), "|") != "Mac|iPhone" || strings.Join(messages[2].Picked, "|") != "iPhone" || messages[3].Type != "capability_call" {
		test.Fatalf("messages %+v", messages)
	}
	if recorded(test, "arguments") != "history person-1 --type text,question,answer --last 40 --max-tokens 1099511627776 --profile guide\n" {
		test.Errorf("arguments %q", recorded(test, "arguments"))
	}
	if err = os.WriteFile(filepath.Join(folder, "person-1"), []byte("private words\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	if _, err = commandLine.Latest(context.Background(), "person-1", 40); err == nil || strings.Contains(err.Error(), "private words") {
		test.Errorf("a line that is no message: %v", err)
	}
}

// TestTheLatestAreReadWithNoBudgetAndNoLineLimit reads the latest messages
// with no budget to speak of, one longer than any line limit among them.
func TestTheLatestAreReadWithNoBudgetAndNoLineLimit(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	var folder string = test.TempDir()
	test.Setenv("STAND_IN_HISTORY", folder)
	var chat string = `{"hash":"m1","type":"text","text":"` + strings.Repeat("x", 17<<20) + `"}` + "\n" + `{"hash":"m2","type":"question","text":"hi","json":{"a":1}}` + "\n\n"
	var err error
	if err = os.WriteFile(filepath.Join(folder, "person-1"), []byte(chat), 0o600); err != nil {
		test.Fatal(err)
	}
	var latest []HistoryMessage
	if latest, err = commandLine.Latest(context.Background(), "person-1", 3); err != nil || len(latest) != 2 || latest[0].Hash != "m1" || latest[1].Hash != "m2" {
		test.Fatalf("latest %d, %v", len(latest), err)
	}
	if !strings.HasPrefix(recorded(test, "arguments"), "history person-1 --type text,question,answer --last 3 --max-tokens 1099511627776 --profile guide\n") {
		test.Errorf("arguments %q", recorded(test, "arguments"))
	}
	if err = os.WriteFile(filepath.Join(folder, "person-1"), []byte("private words\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	if _, err = commandLine.Latest(context.Background(), "person-1", 3); err == nil || strings.Contains(err.Error(), "private words") {
		test.Errorf("a line that is no message: %v", err)
	}
}

// TestAPersonIsTakenOffTheAllowlist adds two people and takes one off.
func TestAPersonIsTakenOffTheAllowlist(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	var callContext context.Context = context.Background()
	var err error
	if err = errors.Join(commandLine.AllowlistAdd(callContext, "person-1"), commandLine.AllowlistAdd(callContext, "person-2"), commandLine.AllowlistRemove(callContext, "person-1")); err != nil {
		test.Fatal(err)
	}
	if recorded(test, "allowlist") != "person-2\n" {
		test.Errorf("allowlist %q", recorded(test, "allowlist"))
	}
	if !strings.HasSuffix(recorded(test, "arguments"), "allowlist remove person-1 --profile guide\n") {
		test.Errorf("arguments %q", recorded(test, "arguments"))
	}
}

// TestAHiddenTraceIsSent sends a hidden trace, its words on standard
// input.
func TestAHiddenTraceIsSent(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	var err error
	if err = commandLine.SendHiddenTrace(context.Background(), "person-1", "private notes"); err != nil {
		test.Fatal(err)
	}
	var arguments string = recorded(test, "arguments")
	var wanted string = "send person-1 --trace - --hidden --profile guide\n"
	if arguments != wanted {
		test.Errorf("arguments:\n%s\nwanted:\n%s", arguments, wanted)
	}
	if recorded(test, "input") != "private notes--\n" {
		test.Errorf("input %q", recorded(test, "input"))
	}
}

// everyInboxEnded checks each `inbox --follow` the stand-in started has
// ended and been waited for: a process still running, or ended but never
// waited for, still answers a signal. least is the fewest it started.
func everyInboxEnded(test *testing.T, least int) {
	var started []string = strings.Fields(recorded(test, "inbox-processes"))
	if len(started) < least {
		test.Fatalf("inbox --follow started %d times", len(started))
	}
	var each string
	for _, each = range started {
		var process int
		var err error
		if process, err = strconv.Atoi(each); err != nil {
			test.Fatal(err)
		}
		if syscall.Kill(process, 0) == nil {
			test.Errorf("inbox --follow %d is left running, or never waited for", process)
		}
	}
}

// TestALineTooLongToReadIsPassedOverNamingItsNumberAndAuthor follows an
// inbox whose second line is past largestLine: it is given as an
// EventOversized naming its ID and author, nothing reported, and the
// event after it given too.
func TestALineTooLongToReadIsPassedOverNamingItsNumberAndAuthor(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "p")
	var events string = filepath.Join(test.TempDir(), "events")
	var author string = strings.Repeat("ab", 20)
	var long string = `{"conversation":"` + author + `","from":"` + author + `","id":4,"text":"` + strings.Repeat("x", largestLine) + `","type":"message"}`
	var err error = os.WriteFile(events, []byte(`{"id":3,"type":"contact_removed","contact":"p"}
`+long+`
{"id":5,"type":"contact_removed","contact":"q"}
`), 0o600)
	if err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_EVENTS", events)
	var followContext context.Context
	var cancel context.CancelFunc
	followContext, cancel = context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var received []InboxEvent
	var handle func(InboxEvent) = func(event InboxEvent) {
		received = append(received, event)
		if event.Identifier == 5 {
			cancel()
		}
	}
	var problems []error
	var report func(error) = func(problem error) {
		problems = append(problems, problem)
	}
	commandLine.restartDelay = time.Millisecond
	commandLine.FollowEvents(followContext, handle, report)
	if len(received) < 3 || received[0].Identifier != 3 || received[1].Identifier != 4 || received[2].Identifier != 5 {
		test.Fatalf("received %+v", received)
	}
	if received[1].Type != EventOversized || received[1].From != author || received[1].Text != "" {
		test.Fatalf("the long line was given as %+v", received[1])
	}
	if received[2].Type != EventContactRemoved || received[2].Contact != "q" {
		test.Fatalf("the line after the long one was given as %+v", received[2])
	}
	if len(problems) != 0 {
		test.Fatalf("problems %v", problems)
	}
	everyInboxEnded(test, 1)
}

// TestALineTooLongNamingNoNumberStopsTheInbox follows an inbox whose line
// past largestLine names no ID of its own, only one inside its content:
// nothing could mark it done, so the command is stopped and waited for,
// the line reported each time it is met, and the event after it never
// given.
func TestALineTooLongNamingNoNumberStopsTheInbox(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "p")
	var events string = filepath.Join(test.TempDir(), "events")
	var long string = `{"content":{"id":4},"text":"` + strings.Repeat("x", largestLine) + `"}`
	var err error = os.WriteFile(events, []byte(`{"id":3,"type":"contact_removed","contact":"p"}
`+long+`
{"id":5,"type":"contact_removed","contact":"q"}
`), 0o600)
	if err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_EVENTS", events)
	var followContext context.Context
	var cancel context.CancelFunc
	followContext, cancel = context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var received []int64
	var handle func(InboxEvent) = func(event InboxEvent) {
		received = append(received, event.Identifier)
	}
	var problems []error
	var report func(error) = func(problem error) {
		problems = append(problems, problem)
		if len(problems) == 2 {
			cancel()
		}
	}
	commandLine.restartDelay = time.Millisecond
	commandLine.FollowEvents(followContext, handle, report)
	if len(problems) != 2 || !strings.Contains(problems[0].Error(), "ID not found") {
		test.Fatalf("problems %v", problems)
	}
	var each int64
	for _, each = range received {
		if each != 3 {
			test.Fatalf("a line past the long one was given: %v", received)
		}
	}
	everyInboxEnded(test, 2)
}

// TestTracesAreReadFromTheEnd reads the bot's latest traces in a chat,
// with `--last`, leaving out what is not its own trace, a deleted one kept
// and marked.
func TestTracesAreReadFromTheEnd(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	var folder string = test.TempDir()
	test.Setenv("STAND_IN_HISTORY", folder)
	var lines string = `{"hash":"r1","from":"guide-account","type":"trace","text":"one"}` + "\n" +
		`{"hash":"r2","from":"person-1","type":"trace","text":"planted"}` + "\n" +
		`{"hash":"r3","from":"guide-account","type":"text","text":"not a trace"}` + "\n" +
		`{"hash":"r4","from":"guide-account","type":"trace","text":"","deleted":true}` + "\n" +
		`{"hash":"r5","from":"guide-account","type":"trace","text":"two"}` + "\n"
	var err error
	if err = os.WriteFile(filepath.Join(folder, "person-1.trace"), []byte(lines), 0o600); err != nil {
		test.Fatal(err)
	}
	var traces []HistoryMessage
	if traces, err = commandLine.TracesFrom(context.Background(), "person-1", "guide-account", 7); err != nil {
		test.Fatal(err)
	}
	if len(traces) != 3 || traces[0].Hash != "r1" || !traces[1].Deleted || traces[2].Text != "two" {
		test.Errorf("traces %+v", traces)
	}
	if recorded(test, "arguments") != "history person-1 --type trace --from guide-account --last 7 --max-tokens 1099511627776 --profile guide\n" {
		test.Errorf("arguments %q", recorded(test, "arguments"))
	}
}

// TestCancelNamesTheRequestAndASkippedAnswerIsRead cancels a request, and
// reads a chat holding an answer that skipped its question.
func TestCancelNamesTheRequestAndASkippedAnswerIsRead(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	var folder string = test.TempDir()
	test.Setenv("STAND_IN_HISTORY", folder)
	var err error
	if err = commandLine.Cancel(context.Background(), "request-7"); err != nil {
		test.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(folder, "person-1"), []byte(`{"hash":"a1","type":"answer","skipped":true}`+"\n"+`{"hash":"a2","type":"answer","picked":["Mac"]}`+"\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	var messages []HistoryMessage
	if messages, err = commandLine.Latest(context.Background(), "person-1", 2); err != nil {
		test.Fatal(err)
	}
	if len(messages) != 2 || !messages[0].Skipped || messages[1].Skipped {
		test.Errorf("messages %+v", messages)
	}
	if !strings.HasPrefix(recorded(test, "arguments"), "cancel request-7 --profile guide\n") {
		test.Errorf("arguments %q", recorded(test, "arguments"))
	}
}

// TestAFailedCancelIsTold fails the CLI's cancel: Cancel tells an error.
func TestAFailedCancelIsTold(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "guide", "p")
	test.Setenv("STAND_IN_FAIL", "cancel")
	var err error = commandLine.Cancel(context.Background(), "request-7")
	if err == nil {
		test.Fatal("a failed cancel told no error")
	}
}

// TestAMessagesCallGoesInTheDirectChatItsArgumentsOnStandardInput makes a
// Messages call: the person named as both the conversation and the
// account called, its arguments on standard input alone, its result
// given back; then one refused, kept by its code alone, the words of the
// refusal nowhere in the error.
func TestAMessagesCallGoesInTheDirectChatItsArgumentsOnStandardInput(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "digest", "p")
	var result json.RawMessage
	var err error
	if result, err = commandLine.CallMessages(context.Background(), "person-1", "messages_read", json.RawMessage(`{"search":"private search"}`)); err != nil {
		test.Fatal(err)
	}
	if string(result) != `{"capability":"messages_read"}` {
		test.Errorf("result %s", result)
	}
	var arguments string = recorded(test, "arguments")
	if arguments != "capabilities call person-1 person-1 messages_read --args - --profile digest\n" {
		test.Errorf("arguments %q", arguments)
	}
	if !strings.Contains(recorded(test, "input"), "private search") {
		test.Error("the arguments did not go on standard input")
	}
	test.Setenv("STAND_IN_MESSAGES_REFUSED", "denied")
	_, err = commandLine.CallMessages(context.Background(), "person-1", "messages_read", json.RawMessage(`{}`))
	var refused MessagesRefused
	if !errors.As(err, &refused) || refused.Code != "denied" {
		test.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "private refusal words") {
		test.Errorf("the refusal's words are in the error: %v", err)
	}
}

// TestADesktopCallGoesToTheBotItselfItsArgumentsOnStandardInput calls
// one of the bot's own desktop_*: its account named as both the
// conversation and the account called, its arguments, typed text among
// them, on standard input alone, its result given back; then one
// refused, kept by its code alone, the words of the refusal nowhere in
// the error.
func TestADesktopCallGoesToTheBotItselfItsArgumentsOnStandardInput(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "digest", "p")
	var result json.RawMessage
	var err error
	if result, err = commandLine.CallDesktop(context.Background(), "bot-1", "desktop_type", json.RawMessage(`{"session":"s1","text":"typed secret"}`), 0); err != nil {
		test.Fatal(err)
	}
	if string(result) != `{"capability":"desktop_type"}` {
		test.Errorf("result %s", result)
	}
	var arguments string = recorded(test, "arguments")
	if arguments != "capabilities call bot-1 bot-1 desktop_type --args - --profile digest\n" {
		test.Errorf("arguments %q", arguments)
	}
	if !strings.Contains(recorded(test, "input"), "typed secret") {
		test.Error("the arguments did not go on standard input")
	}
	test.Setenv("STAND_IN_DESKTOP_REFUSED", "session_ended")
	_, err = commandLine.CallDesktop(context.Background(), "bot-1", "desktop_open", json.RawMessage(`{"wait":5}`), time.Minute)
	var refused DesktopRefused
	if !errors.As(err, &refused) || refused.Code != "session_ended" {
		test.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "typed private words") {
		test.Errorf("the refusal's words are in the error: %v", err)
	}
}

// TestADesktopOpenIsGivenUpPastItsLimit gives an open waiting its turn
// a limit shorter than the CLI takes: it is given up, saying so.
func TestADesktopOpenIsGivenUpPastItsLimit(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "digest", "p")
	test.Setenv("STAND_IN_SLOW", "desktop_open")
	var err error
	_, err = commandLine.CallDesktop(context.Background(), "bot-1", "desktop_open", json.RawMessage(`{}`), 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "no answer within 50ms") {
		test.Fatalf("got %v", err)
	}
}

// TestCapabilitiesListsThePersonsCapabilitiesWithTheirBundles runs
// `capabilities <person>` and reads each line, a bundle's command with
// its bundle and a built-in one with none.
func TestCapabilitiesListsThePersonsCapabilitiesWithTheirBundles(test *testing.T) {
	var commandLine BotropolisCommandLine = NewBotropolisCommandLine(standIn(test), "onboarding", "the-password")
	var listing string = filepath.Join(test.TempDir(), "capabilities")
	var lines string = `{"name":"editor_open","category":"computer_use","description":"Open the editor","input":{"type":"object"},"output":{"type":"object"},"bundle":{"id":"app.botropolis.live-editor","version":"1.1.0"},"devices":["04ab"]}` + "\n\n" +
		`{"name":"panel_open","category":"computer_use","description":"Open a web panel","input":{"type":"object"},"output":{"type":"object"}}` + "\n"
	var err error
	if err = os.WriteFile(listing, []byte(lines), 0o600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("STAND_IN_CAPABILITIES", listing)
	var listed []Capability
	if listed, err = commandLine.Capabilities(context.Background(), "person-1"); err != nil {
		test.Fatal(err)
	}
	if len(listed) != 2 || listed[0].Name != "editor_open" || listed[0].Bundle == nil ||
		listed[0].Bundle.Identifier != "app.botropolis.live-editor" || listed[0].Bundle.Version != "1.1.0" ||
		listed[1].Name != "panel_open" || listed[1].Bundle != nil || string(listed[1].Input) != `{"type":"object"}` {
		test.Errorf("listed %+v", listed)
	}
	var arguments string = recorded(test, "arguments")
	if arguments != "capabilities person-1 --profile onboarding\n" {
		test.Errorf("arguments %q", arguments)
	}
	if err = os.WriteFile(listing, []byte("not json\n"), 0o600); err != nil {
		test.Fatal(err)
	}
	if _, err = commandLine.Capabilities(context.Background(), "person-1"); err == nil {
		test.Error("a line that is not a capability was read")
	}
}
