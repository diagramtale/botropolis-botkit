// Tests of acting in the person's own chats through a Session (freechat's
// docs/send-messages-design.md, criterion 10): each call goes to the
// session's person alone, its arguments as the capability's, a file by
// its full path, a send's hash decoded, a call missing what it needs
// refused before any call, and a refusal kept by its code.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

// TestASendGoesToTheSessionsPersonAndAnswersItsHash sends a text in a
// thread and a file: each call names the session's person, only the
// fields set go, the file by its full path, and the hash comes back.
func TestASendGoesToTheSessionsPersonAndAnswersItsHash(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesAnswers = map[string]json.RawMessage{messagesSend: json.RawMessage(`{"hash":"h9"}`)}
	var personal *Session = &Session{account: alice, bot: bot}
	var hash string
	var err error
	if hash, err = personal.SendMessageAs(context.Background(), MessageAs{Conversation: bob, Text: "on my way", Thread: "t1"}); err != nil {
		test.Fatal(err)
	}
	if hash != "h9" {
		test.Errorf("hash %q", hash)
	}
	if _, err = personal.SendMessageAs(context.Background(), MessageAs{Conversation: "g1", File: "report.pdf", Text: "the report"}); err != nil {
		test.Fatal(err)
	}
	var absolute string
	absolute, _ = filepath.Abs("report.pdf")
	var encodedPath []byte
	encodedPath, _ = json.Marshal(absolute)
	var wanted []string = []string{
		alice + " messages_send " + `{"conversation":"` + bob + `","text":"on my way","thread":"t1"}`,
		alice + " messages_send " + `{"conversation":"g1","text":"the report","file":` + string(encodedPath) + `}`,
	}
	if len(bot.messagesCalls) != 2 || bot.messagesCalls[0] != wanted[0] || bot.messagesCalls[1] != wanted[1] {
		test.Errorf("calls %q, wanted %q", bot.messagesCalls, wanted)
	}
}

// TestEveryKindIsSentAndEditedAsTheCapabilityTakesIt sends a progress, a
// customised message and a contact card, and edits a progress's steps.
func TestEveryKindIsSentAndEditedAsTheCapabilityTakesIt(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesAnswers = map[string]json.RawMessage{messagesSend: json.RawMessage(`{"hash":"h9"}`), messagesEdit: json.RawMessage(`{}`)}
	var personal *Session = &Session{account: alice, bot: bot}
	var err error
	var steps []ProgressStepAs = []ProgressStepAs{{Label: "Pack", State: "running"}}
	if _, err = personal.SendMessageAs(context.Background(), MessageAs{Conversation: bob, Text: "Moving", Steps: steps, Status: "packing"}); err != nil {
		test.Fatal(err)
	}
	if _, err = personal.SendMessageAs(context.Background(), MessageAs{Conversation: bob, Text: "Lunch", Template: "{{json.where}}", JSON: json.RawMessage(`{"where":"tacos"}`), Service: "action"}); err != nil {
		test.Fatal(err)
	}
	if _, err = personal.SendMessageAs(context.Background(), MessageAs{Conversation: bob, ContactCard: "https://botropolis.app/c/x", Name: "Carol", Note: "neighbour"}); err != nil {
		test.Fatal(err)
	}
	if err = personal.EditMessageAs(context.Background(), MessageEditAs{Conversation: bob, Message: "m1", Steps: []ProgressStepAs{{Label: "Pack", State: "done"}}}); err != nil {
		test.Fatal(err)
	}
	var wanted []string = []string{
		alice + " messages_send " + `{"conversation":"` + bob + `","text":"Moving","steps":[{"label":"Pack","state":"running"}],"status":"packing"}`,
		alice + " messages_send " + `{"conversation":"` + bob + `","text":"Lunch","json":{"where":"tacos"},"template":"{{json.where}}","service":"action"}`,
		alice + " messages_send " + `{"conversation":"` + bob + `","contact_card":"https://botropolis.app/c/x","name":"Carol","note":"neighbour"}`,
		alice + " messages_edit " + `{"conversation":"` + bob + `","message":"m1","steps":[{"label":"Pack","state":"done"}]}`,
	}
	if len(bot.messagesCalls) != len(wanted) {
		test.Fatalf("calls %q, wanted %q", bot.messagesCalls, wanted)
	}
	var index int
	var call string
	for index, call = range wanted {
		if bot.messagesCalls[index] != call {
			test.Errorf("call %d %q, wanted %q", index, bot.messagesCalls[index], call)
		}
	}
}

// TestEditDeleteAndReactGoToTheSessionsPerson edits, deletes and reacts:
// each call names the session's person and its capability's arguments.
func TestEditDeleteAndReactGoToTheSessionsPerson(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesAnswers = map[string]json.RawMessage{
		messagesEdit: json.RawMessage(`{}`), messagesDelete: json.RawMessage(`{}`), messagesReact: json.RawMessage(`{}`),
	}
	var personal *Session = &Session{account: alice, bot: bot}
	var err error
	if err = personal.EditMessageAs(context.Background(), MessageEditAs{Conversation: bob, Message: "m1", Text: "on my way, 5 min"}); err != nil {
		test.Fatal(err)
	}
	if err = personal.DeleteMessageAs(context.Background(), bob, "m1"); err != nil {
		test.Fatal(err)
	}
	if err = personal.ReactAs(context.Background(), bob, "m2", "👍", false); err != nil {
		test.Fatal(err)
	}
	var wanted []string = []string{
		alice + " messages_edit " + `{"conversation":"` + bob + `","message":"m1","text":"on my way, 5 min"}`,
		alice + " messages_delete " + `{"conversation":"` + bob + `","message":"m1"}`,
		alice + " messages_react " + `{"conversation":"` + bob + `","message":"m2","emoji":"👍"}`,
	}
	if len(bot.messagesCalls) != 3 {
		test.Fatalf("calls %q, wanted %q", bot.messagesCalls, wanted)
	}
	var index int
	var call string
	for index, call = range wanted {
		if bot.messagesCalls[index] != call {
			test.Errorf("call %d %q, wanted %q", index, bot.messagesCalls[index], call)
		}
	}
}

// TestACallMissingWhatItNeedsIsRefusedBeforeAnyCallAndARefusalKeptByItsCode
// calls with no conversation, message or emoji, then is refused.
func TestACallMissingWhatItNeedsIsRefusedBeforeAnyCallAndARefusalKeptByItsCode(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesRefusal = "rate_limited"
	var personal *Session = &Session{account: alice, bot: bot}
	var err error
	if _, err = personal.SendMessageAs(context.Background(), MessageAs{Text: "hi"}); err == nil {
		test.Error("a send with no conversation went")
	}
	if err = personal.EditMessageAs(context.Background(), MessageEditAs{Conversation: bob, Text: "x"}); err == nil {
		test.Error("an edit with no message went")
	}
	if err = personal.DeleteMessageAs(context.Background(), "", "m1"); err == nil {
		test.Error("a delete with no conversation went")
	}
	if err = personal.ReactAs(context.Background(), bob, "m1", "", false); err == nil {
		test.Error("a reaction with no emoji went")
	}
	if len(bot.messagesCalls) != 0 {
		test.Fatalf("calls %q, wanted none", bot.messagesCalls)
	}
	_, err = personal.SendMessageAs(context.Background(), MessageAs{Conversation: bob, Text: "hi"})
	var refused MessagesRefused
	if !errors.As(err, &refused) || refused.Code != "rate_limited" {
		test.Errorf("refusal %v", err)
	}
}
