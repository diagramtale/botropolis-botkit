// Taking turns on the bot's own Mac: a desktop session opened with a
// wait and a lease, used, and closed, through the bot's own desktop_*
// capabilities (freechat's docs/computer-use-design.md, Bots taking
// turns on their own Mac).

package botkit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/diagramtale/botropolis-botkit/internal/botropolis"
)

// The desktop_* capabilities botkit names itself.
const (
	desktopOpen  string = "desktop_open"
	desktopClose string = "desktop_close"
)

// openAnswerMargin is how much longer than its wait an open is given to
// be answered: the `listen` answering it takes a call within a minute.
const openAnswerMargin time.Duration = 2 * time.Minute

// openNoLimit bounds an open that waits its turn however long it takes:
// in practice, the call's context ends it first.
const openNoLimit time.Duration = 7 * 24 * time.Hour

// WaitForTurn is a DesktopTurn's Wait that waits in line until the
// bot's turn comes, however long that takes.
const WaitForTurn time.Duration = -1

// DesktopRefused is a desktop_* call refused, by its code alone:
// "busy" (the Mac was not free within the turn's Wait), "session_ended"
// (the turn's lease ran out, it was stopped, or it was closed),
// "permission_missing", "refused" and the others of `botropolis
// capabilities manual desktop`. Its words are never kept, as they may
// quote typed text.
type DesktopRefused = botropolis.DesktopRefused

// DesktopTurn is how the bot asks for its turn on the Mac.
type DesktopTurn struct {
	// Wait is how long to wait in line while another bot has the Mac,
	// in whole seconds, before the open is refused "busy": 0 refuses it
	// at once, WaitForTurn waits until the bot's turn comes.
	Wait time.Duration
	// Lease is the turn's length, in whole seconds, after which it ends
	// and the next in line opens: 0 keeps it until Close.
	Lease time.Duration
}

// Desktop is the bot's turn on its Mac, open until Close, its lease
// running out, or the person stopping it.
type Desktop struct {
	session *Session
	// name names the desktop session to every call.
	name string
	// opened is what desktop_open answered: the session, the displays,
	// and the Mac's key and name.
	opened json.RawMessage
}

// OpenDesktop opens a desktop session on the Mac the bot runs on, its
// `listen --computer-use` answering: one bot's at a time, so while
// another's is open, it waits its turn in line, first come first served,
// for turn.Wait. The Mac is the bot's own: the session is opened on the
// bot's account, never the person's.
func (session *Session) OpenDesktop(callContext context.Context, turn DesktopTurn) (*Desktop, error) {
	var asked map[string]int64 = map[string]int64{}
	var limit time.Duration = openNoLimit
	if turn.Wait != WaitForTurn {
		if turn.Wait < 0 {
			return nil, errors.New("botkit: a turn's Wait is 0 or more, or WaitForTurn")
		}
		asked["wait"] = int64(turn.Wait / time.Second)
		limit = turn.Wait + openAnswerMargin
	}
	if turn.Lease < 0 {
		return nil, errors.New("botkit: a turn's Lease is 0 or more")
	}
	if turn.Lease > 0 {
		asked["lease"] = max(int64(turn.Lease/time.Second), 1)
	}
	var arguments []byte
	var err error
	if arguments, err = json.Marshal(asked); err != nil {
		return nil, err
	}
	var result json.RawMessage
	if result, err = session.bot.CallDesktop(callContext, session.self, desktopOpen, arguments, limit); err != nil {
		return nil, err
	}
	var answer struct {
		Session string `json:"session"`
	}
	if err = json.Unmarshal(result, &answer); err != nil || answer.Session == "" {
		return nil, errors.New("botkit: desktop_open answered no session")
	}
	return &Desktop{session: session, name: answer.Session, opened: result}, nil
}

// Session is the desktop session's ID.
func (desktop *Desktop) Session() string {
	return desktop.name
}

// Opened is what desktop_open answered, as JSON: the session, the
// Mac's displays, and its key and name.
func (desktop *Desktop) Opened() json.RawMessage {
	return desktop.opened
}

// Call calls capability, one of the desktop_* of `botropolis
// capabilities manual desktop` other than desktop_open and
// desktop_close, with arguments, a JSON object, the session added to
// them; its answer, as JSON. A turn that ended is refused
// "session_ended".
func (desktop *Desktop) Call(callContext context.Context, capability string, arguments json.RawMessage) (json.RawMessage, error) {
	if !strings.HasPrefix(capability, "desktop_") || capability == desktopOpen || capability == desktopClose {
		return nil, errors.New("botkit: Desktop.Call takes a desktop_* capability other than open and close")
	}
	var fields map[string]json.RawMessage = map[string]json.RawMessage{}
	if len(arguments) > 0 {
		var err error = json.Unmarshal(arguments, &fields)
		if err != nil || fields == nil {
			return nil, errors.New("botkit: a desktop call's arguments are a JSON object")
		}
	}
	return desktop.call(callContext, capability, fields)
}

// Close ends the turn, so the next in line opens and the app that was
// in front before it comes back. A turn already ended is refused
// "session_ended".
func (desktop *Desktop) Close(callContext context.Context) error {
	var err error
	_, err = desktop.call(callContext, desktopClose, map[string]json.RawMessage{})
	return err
}

// call makes capability's call with fields and the session.
func (desktop *Desktop) call(callContext context.Context, capability string, fields map[string]json.RawMessage) (json.RawMessage, error) {
	var named []byte
	var err error
	if named, err = json.Marshal(desktop.name); err != nil {
		return nil, err
	}
	fields["session"] = named
	var arguments []byte
	if arguments, err = json.Marshal(fields); err != nil {
		return nil, err
	}
	return desktop.session.bot.CallDesktop(callContext, desktop.session.self, capability, arguments, 0)
}
