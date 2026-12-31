// Calling the bot's own desktop_* capabilities, answered by its `listen
// --computer-use` on the Mac it runs on (freechat's
// docs/computer-use-design.md, Bots taking turns on their own Mac).

package botropolis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"
)

// desktopTimeout bounds a desktop_* call other than an open waiting its
// turn: its `listen` answers it within a minute, or it is given up.
const desktopTimeout time.Duration = 2 * time.Minute

// DesktopRefused is a desktop_* call refused, by its code alone, such as
// "busy" or "session_ended": its words may quote what the call carried,
// typed text among them, so they are never kept.
type DesktopRefused struct {
	Code string
}

// Error names the refusal by its code.
func (refused DesktopRefused) Error() string {
	return "botropolis desktop: " + refused.Code
}

// CallDesktop calls capability, one of the bot's own desktop_*, on self,
// the bot's account, as both the conversation and the account called:
// its `listen` on this Mac answers it, never through the network. Its
// arguments, one JSON object, go on standard input; its result comes
// within limit, or desktopTimeout when limit is 0. A refusal is a
// DesktopRefused.
func (commandLine BotropolisCommandLine) CallDesktop(callContext context.Context, self string, capability string, arguments json.RawMessage, limit time.Duration) (json.RawMessage, error) {
	if limit == 0 {
		limit = desktopTimeout
	}
	var output []byte
	var err error
	output, err = commandLine.runWith(callContext, limit, nil, arguments, true, "capabilities", "call", self, self, capability, "--args", "-")
	if err != nil {
		var code string
		var refused bool
		if code, refused = refusalCode(err); refused {
			return nil, DesktopRefused{Code: code}
		}
		return nil, err
	}
	var printed resultPrinted
	if err = json.Unmarshal(bytes.TrimSpace(output), &printed); err != nil || len(printed.Result) == 0 {
		return nil, errors.New("botropolis capabilities call printed no result")
	}
	return printed.Result, nil
}
