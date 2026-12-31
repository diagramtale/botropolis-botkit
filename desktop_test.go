// Tests of taking turns on the bot's own Mac through a Session (freechat's
// docs/computer-use-design.md, Bots taking turns on their own Mac,
// criterion 8): the open asks for its wait and lease on the bot's own
// account, each call names the session, Close ends it, and a refusal is
// kept by its code.

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// opening is what the fake's desktop_open answers.
const opening string = `{"session":"s1","displays":[{"id":1,"main":true}],"device":"04ab","device_name":"B"}`

// TestATurnOpensWithItsWaitAndLeaseIsUsedAndClosedOnTheBotsOwnAccount
// opens a turn with a wait and a lease, makes one call and closes it:
// every call goes to the bot's own account, never the person's, the
// open with its wait and lease in seconds and a limit past its wait,
// each other call naming the session beside its own arguments.
func TestATurnOpensWithItsWaitAndLeaseIsUsedAndClosedOnTheBotsOwnAccount(test *testing.T) {
	var bot *account = newAccount()
	bot.desktopAnswers = map[string]json.RawMessage{
		desktopOpen:          json.RawMessage(opening),
		"desktop_screenshot": json.RawMessage(`{"path":"/tmp/shot.png","scale":2}`),
		desktopClose:         json.RawMessage(`{}`),
	}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var turn *Desktop
	var err error
	if turn, err = personal.OpenDesktop(context.Background(), DesktopTurn{Wait: 30 * time.Second, Lease: 10 * time.Minute}); err != nil {
		test.Fatal(err)
	}
	if turn.Session() != "s1" || string(turn.Opened()) != opening {
		test.Errorf("opened %q, %s", turn.Session(), turn.Opened())
	}
	var shot json.RawMessage
	if shot, err = turn.Call(context.Background(), "desktop_screenshot", json.RawMessage(`{"display":1}`)); err != nil {
		test.Fatal(err)
	}
	if string(shot) != `{"path":"/tmp/shot.png","scale":2}` {
		test.Errorf("screenshot %s", shot)
	}
	if err = turn.Close(context.Background()); err != nil {
		test.Fatal(err)
	}
	var wanted []string = []string{
		botAccountIdentifier + ` desktop_open {"lease":600,"wait":30} 2m30s`,
		botAccountIdentifier + ` desktop_screenshot {"display":1,"session":"s1"} 0s`,
		botAccountIdentifier + ` desktop_close {"session":"s1"} 0s`,
	}
	if len(bot.desktopCalls) != len(wanted) {
		test.Fatalf("calls %q", bot.desktopCalls)
	}
	var index int
	for index = range wanted {
		if bot.desktopCalls[index] != wanted[index] {
			test.Errorf("call %d: %q, wanted %q", index, bot.desktopCalls[index], wanted[index])
		}
	}
}

// TestAnOpenWaitingForItsTurnNamesNoWaitAndNoLease opens with
// WaitForTurn and no lease: neither is asked, so the Mac's `listen`
// waits until the bot's turn and the turn lasts until Close; a wait of 0
// is asked as 0, refused at once while the Mac is taken.
func TestAnOpenWaitingForItsTurnNamesNoWaitAndNoLease(test *testing.T) {
	var bot *account = newAccount()
	bot.desktopAnswers = map[string]json.RawMessage{desktopOpen: json.RawMessage(opening)}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var err error
	if _, err = personal.OpenDesktop(context.Background(), DesktopTurn{Wait: WaitForTurn}); err != nil {
		test.Fatal(err)
	}
	if _, err = personal.OpenDesktop(context.Background(), DesktopTurn{}); err != nil {
		test.Fatal(err)
	}
	var wanted []string = []string{
		botAccountIdentifier + ` desktop_open {} 168h0m0s`,
		botAccountIdentifier + ` desktop_open {"wait":0} 2m0s`,
	}
	if len(bot.desktopCalls) != 2 || bot.desktopCalls[0] != wanted[0] || bot.desktopCalls[1] != wanted[1] {
		test.Errorf("calls %q, wanted %q", bot.desktopCalls, wanted)
	}
}

// TestABusyMacAndAnEndedTurnAreRefusedByTheirCodes has the open
// refused "busy", once its wait passed, and a call after the lease ran
// out refused "session_ended": each kept by its code alone.
func TestABusyMacAndAnEndedTurnAreRefusedByTheirCodes(test *testing.T) {
	var bot *account = newAccount()
	bot.desktopRefusal = "busy"
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var err error
	_, err = personal.OpenDesktop(context.Background(), DesktopTurn{Wait: time.Second})
	var refused DesktopRefused
	if !errors.As(err, &refused) || refused.Code != "busy" {
		test.Fatalf("open: %v", err)
	}
	bot.desktopAnswers = map[string]json.RawMessage{desktopOpen: json.RawMessage(opening)}
	bot.desktopRefusal = "session_ended"
	var turn *Desktop
	if turn, err = personal.OpenDesktop(context.Background(), DesktopTurn{Lease: time.Second}); err != nil {
		test.Fatal(err)
	}
	_, err = turn.Call(context.Background(), "desktop_click", json.RawMessage(`{"x":1,"y":2,"expect_app":"Notes"}`))
	if !errors.As(err, &refused) || refused.Code != "session_ended" {
		test.Fatalf("call: %v", err)
	}
	if err = turn.Close(context.Background()); !errors.As(err, &refused) || refused.Code != "session_ended" {
		test.Fatalf("close: %v", err)
	}
}

// TestAWrongTurnOrCallIsRefusedBeforeAnyCall asks a negative wait or
// lease, open or close through Call, another capability than a
// desktop_*, and arguments that are no object: each refused, no call
// made.
func TestAWrongTurnOrCallIsRefusedBeforeAnyCall(test *testing.T) {
	var bot *account = newAccount()
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var err error
	if _, err = personal.OpenDesktop(context.Background(), DesktopTurn{Wait: -2}); err == nil {
		test.Error("a negative wait was taken")
	}
	if _, err = personal.OpenDesktop(context.Background(), DesktopTurn{Lease: -1}); err == nil {
		test.Error("a negative lease was taken")
	}
	var turn *Desktop = &Desktop{session: personal, name: "s1"}
	var capability string
	for _, capability = range []string{desktopOpen, desktopClose, "messages_read", "browser_open"} {
		if _, err = turn.Call(context.Background(), capability, nil); err == nil {
			test.Errorf("%s was called through Desktop.Call", capability)
		}
	}
	if _, err = turn.Call(context.Background(), "desktop_click", json.RawMessage(`[1]`)); err == nil {
		test.Error("arguments that are no object were taken")
	}
	if len(bot.desktopCalls) != 0 {
		test.Errorf("calls made: %q", bot.desktopCalls)
	}
}

// TestAnOpenAnsweringNoSessionIsAnErrorAndPartsOfSecondsAreRounded has
// desktop_open answer no session, an error; and asks a wait of 2.7
// seconds, cut to 2, and a lease of 300 milliseconds, raised to 1, as
// a lease runs at least a second.
func TestAnOpenAnsweringNoSessionIsAnErrorAndPartsOfSecondsAreRounded(test *testing.T) {
	var bot *account = newAccount()
	bot.desktopAnswers = map[string]json.RawMessage{desktopOpen: json.RawMessage(`{"displays":[]}`)}
	var personal *Session = &Session{account: alice, bot: bot, self: botAccountIdentifier}
	var err error
	if _, err = personal.OpenDesktop(context.Background(), DesktopTurn{Wait: 2700 * time.Millisecond, Lease: 300 * time.Millisecond}); err == nil {
		test.Fatal("an open answering no session was taken")
	}
	var wanted string = botAccountIdentifier + ` desktop_open {"lease":1,"wait":2} 2m2.7s`
	if len(bot.desktopCalls) != 1 || bot.desktopCalls[0] != wanted {
		test.Errorf("calls %q, wanted %q", bot.desktopCalls, wanted)
	}
}
