// Tests of reading the person's own messages through a Session
// (freechat's docs/read-messages-design.md, criterion 13): each call goes
// to the session's person alone, its query as the capability's arguments,
// its answer decoded, a refusal kept by its code.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// TestAReadGoesToTheSessionsPersonWithItsFiltersAndIsDecoded reads with
// filters set and left out: the call names the session's person, only
// the filters set go, and the messages come back decoded, each whole too.
func TestAReadGoesToTheSessionsPersonWithItsFiltersAndIsDecoded(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesAnswers = map[string]json.RawMessage{
		messagesRead: json.RawMessage(`{"messages":[{"conversation":"` + bob + `","hash":"h1","from":"` + bob + `","at":5,"type":"text","text":"the invoice","files":[]}],"more":true}`),
	}
	var personal *Session = &Session{account: alice, bot: bot}
	var read MessagesRead
	var err error
	read, err = personal.ReadMessages(context.Background(), MessageQuery{Search: "invoice", From: bob, Types: []string{"text"}, MentionsMe: true, JSON: [][2]string{{"order.state", "paid"}}, Limit: 5})
	if err != nil {
		test.Fatal(err)
	}
	var wanted string = alice + " messages_read " + `{"from":"` + bob + `","types":["text"],"mentions_me":true,"json":[["order.state","paid"]],"search":"invoice","limit":5}`
	if len(bot.messagesCalls) != 1 || bot.messagesCalls[0] != wanted {
		test.Fatalf("calls %q, wanted %q", bot.messagesCalls, wanted)
	}
	if !read.More || len(read.Messages) != 1 {
		test.Fatalf("read %+v", read)
	}
	var message ReadMessage = read.Messages[0]
	if message.Conversation != bob || message.Hash != "h1" || message.From != bob || message.At != 5 || message.Type != "text" || message.Text != "the invoice" {
		test.Errorf("message %+v", message)
	}
	var whole map[string]any
	if err = json.Unmarshal(message.Whole, &whole); err != nil || whole["files"] == nil {
		test.Errorf("the message whole: %s", message.Whole)
	}
}

// TestChatsAndAFileAreReadForTheSessionsPerson lists the chats and
// downloads a file: each call names the session's person, and its answer
// is decoded; a download with no message is refused before any call.
func TestChatsAndAFileAreReadForTheSessionsPerson(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesAnswers = map[string]json.RawMessage{
		messagesChats:    json.RawMessage(`{"chats":[{"conversation":"g1","kind":"group","name":"team","members":["` + bob + `"],"last_at":9}]}`),
		messagesDownload: json.RawMessage(`{"path":"/files/ab","sha256":"ab","size":11,"name":"report.pdf","type":"application/pdf"}`),
	}
	var personal *Session = &Session{account: alice, bot: bot}
	var chats []MessageChat
	var err error
	if chats, err = personal.MessageChats(context.Background()); err != nil {
		test.Fatal(err)
	}
	if len(chats) != 1 || chats[0].Conversation != "g1" || chats[0].Kind != "group" || chats[0].Name != "team" || chats[0].Members[0] != bob || chats[0].LastAt != 9 {
		test.Errorf("chats %+v", chats)
	}
	var file MessageFile
	if file, err = personal.DownloadMessageFile(context.Background(), "g1", "m1", ""); err != nil {
		test.Fatal(err)
	}
	if file != (MessageFile{Path: "/files/ab", SHA256: "ab", Size: 11, Name: "report.pdf", Type: "application/pdf"}) {
		test.Errorf("file %+v", file)
	}
	if _, err = personal.DownloadMessageFile(context.Background(), "g1", "", ""); err == nil {
		test.Error("a download naming no message was not refused")
	}
	var wanted []string = []string{alice + " messages_chats {}", alice + ` messages_download {"conversation":"g1","message":"m1"}`}
	if len(bot.messagesCalls) != 2 || bot.messagesCalls[0] != wanted[0] || bot.messagesCalls[1] != wanted[1] {
		test.Errorf("calls %q", bot.messagesCalls)
	}
}

// TestARefusalIsKeptByItsCode has the person's side refuse a read: the
// error is a MessagesRefused naming the code, for the provider to tell a
// denial from the person being offline.
func TestARefusalIsKeptByItsCode(test *testing.T) {
	var bot *account = newAccount()
	bot.messagesRefusal = "denied"
	var personal *Session = &Session{account: alice, bot: bot}
	var err error
	_, err = personal.ReadMessages(context.Background(), MessageQuery{})
	var refused MessagesRefused
	if !errors.As(err, &refused) || refused.Code != "denied" {
		test.Fatalf("got %v", err)
	}
}
