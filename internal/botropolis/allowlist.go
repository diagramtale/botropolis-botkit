// What the bot does as its own account: say who it is, let people in
// through its allowlist or take them off it, accept one ahead, and remove
// a contact.

package botropolis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// AccountIdentifier is the profile's account ID.
func (commandLine BotropolisCommandLine) AccountIdentifier(callContext context.Context) (string, error) {
	var output []byte
	var err error
	if output, err = commandLine.run(callContext, nil, false, "id"); err != nil {
		return "", err
	}
	var identifier string = strings.TrimSpace(string(output))
	if identifier == "" {
		return "", errors.New("botropolis id printed nothing")
	}
	return identifier, nil
}

// AllowlistAdd puts the account on the profile's allowlist: its contact
// request is then accepted on its own, and no one else's is.
func (commandLine BotropolisCommandLine) AllowlistAdd(callContext context.Context, account string) error {
	var err error
	_, err = commandLine.run(callContext, nil, false, "allowlist", "add", account)
	return err
}

// Preaccept makes the profile's acceptance of the account, holding for
// the seconds given, as `contact preaccept` prints it.
func (commandLine BotropolisCommandLine) Preaccept(callContext context.Context, account string, seconds int) (json.RawMessage, error) {
	var output []byte
	var err error
	if output, err = commandLine.run(callContext, nil, false, "contact", "preaccept", account, "--for", strconv.Itoa(seconds)); err != nil {
		return nil, err
	}
	var trimmed []byte = bytes.TrimSpace(output)
	if !json.Valid(trimmed) {
		return nil, errors.New("botropolis contact preaccept printed no JSON")
	}
	return json.RawMessage(trimmed), nil
}

// AllowlistRemove takes the account off the profile's allowlist, so a
// later contact request of theirs is no longer accepted on its own.
func (commandLine BotropolisCommandLine) AllowlistRemove(callContext context.Context, account string) error {
	var err error
	_, err = commandLine.run(callContext, nil, false, "allowlist", "remove", account)
	return err
}

// RemoveContact removes the account from the profile's contacts, on both
// sides, deleting the chat with it; one that is no contact, as the person
// removed it first, is settled.
func (commandLine BotropolisCommandLine) RemoveContact(callContext context.Context, account string) error {
	var err error
	_, err = commandLine.run(callContext, nil, false, "contact", "remove", account)
	if err != nil && strings.Contains(err.Error(), notAContactWords) {
		return nil
	}
	return err
}

// notAContactWords are what `contact remove` says of an account that is
// no contact.
const notAContactWords string = "not a contact"
