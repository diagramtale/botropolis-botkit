// Validate the captured Codex thread and its active model at both ends
// of an exact resume.

package codex

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// CodexResumeError identifies an exact resume failure separately from
// launcher configuration and effort errors.
type CodexResumeError struct {
	Reason string
	Cause  error
}

// Error describes the failed resume check.
func (failure *CodexResumeError) Error() string {
	var message string = "codex: exact resume: " + failure.Reason
	if failure.Cause != nil {
		return message + ": " + failure.Cause.Error()
	}
	return message
}

// Unwrap preserves the underlying app-server error.
func (failure *CodexResumeError) Unwrap() error { return failure.Cause }

var threadIdentifierPattern *regexp.Regexp = regexp.MustCompile("(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func validateResume(request *agent.SessionRequest) error {
	if request.CodexResumeThreadIdentifier == nil {
		return nil
	}
	var identifier string = *request.CodexResumeThreadIdentifier
	if !threadIdentifierPattern.MatchString(identifier) || identifier == "00000000-0000-0000-0000-000000000000" {
		return &CodexResumeError{Reason: "invalid thread identifier"}
	}
	if request.Model == "" || !utf8.ValidString(request.Model) || strings.IndexFunc(request.Model, unicode.IsSpace) >= 0 || strings.IndexFunc(request.Model, unicode.IsControl) >= 0 {
		return &CodexResumeError{Reason: "invalid model"}
	}
	request.CodexResumeThreadIdentifier = &identifier
	return nil
}

func checkResume(parameters threadParameters, answer threadAnswer, err error) error {
	if err != nil {
		var failure *rpcError
		var reason string = "resume unavailable"
		if errors.As(err, &failure) {
			var message string = strings.ToLower(failure.Message)
			if strings.Contains(message, "thread not found") || strings.Contains(message, "no rollout found for thread") {
				reason = "thread not found"
			}
		}
		return &CodexResumeError{Reason: reason, Cause: err}
	}
	switch {
	case strings.TrimSpace(answer.Thread.Identifier) == "":
		return &CodexResumeError{Reason: "missing thread identifier"}
	case answer.Thread.Identifier != parameters.ThreadIdentifier:
		return &CodexResumeError{Reason: "thread identifier mismatch"}
	case strings.TrimSpace(answer.Model) == "":
		return &CodexResumeError{Reason: "missing model"}
	case answer.Model != parameters.Model:
		return &CodexResumeError{Reason: "model mismatch"}
	}
	return nil
}
