// Making the bot's account, once, as the profile it runs as.

package botropolis

import (
	"context"
	"errors"
	"strings"
)

// ErrAccountExists is an account made in a profile that has one already:
// the bot made on an earlier start.
var ErrAccountExists error = errors.New("botropolis account create: the profile has an account already")

// accountExistsWords are what `account create` says of a profile that has
// an account already (freechat crates/core/src/lib.rs, Error::AccountExists).
const accountExistsWords string = "already has an account"

// CreateAccount makes the profile's account, going by the profile's
// name, its keys behind the runner's password; the account ID, or
// ErrAccountExists when the profile has one.
func (commandLine BotropolisCommandLine) CreateAccount(callContext context.Context) (string, error) {
	var output []byte
	var err error
	if output, err = commandLine.run(callContext, nil, false, "account", "create"); err != nil {
		if strings.Contains(err.Error(), accountExistsWords) {
			return "", errors.Join(ErrAccountExists, err)
		}
		return "", err
	}
	var identifier string = strings.TrimSpace(string(output))
	if identifier == "" {
		return "", errors.New("botropolis account create printed no account")
	}
	return identifier, nil
}

// MarkBot says in the profile that the account is a bot.
func (commandLine BotropolisCommandLine) MarkBot(callContext context.Context) error {
	var err error
	_, err = commandLine.run(callContext, nil, false, "profile", "set", "--bot", "true")
	return err
}
