// The OpenCode starter: one session per server, its conversation created
// at the bot's working folder and its event stream opened
// (BotDevTeam's docs/opencode-harness-design.md §How it works).

package opencode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/diagramtale/botropolis-botkit/agent"
)

// The bounds of a session's requests.
const (
	// promptTimeout bounds sending a question, which returns once the
	// message is queued, not when the turn ends.
	promptTimeout time.Duration = 30 * time.Second
	// eventStreamReadBuffer is how much of the event stream is read at once.
	// A line has no bound of its own: a tool call's arguments can be large.
	eventStreamReadBuffer int = 64 * 1024
)

// ErrSessionEnded is returned to a question asked of a session whose server
// has ended.
var ErrSessionEnded error = ErrServerEnded

// ErrUsageNotSupported is returned by Usage: OpenCode's usage API is
// experimental, so plan usage is not reported, and status leaves its usage
// lines out (BotDevTeam's docs/opencode-harness-design.md).
var ErrUsageNotSupported error = errors.New("opencode: plan usage is not reported")

// defaultProgram is the program a request naming no launcher runs.
const defaultProgram string = "opencode"

// OpenCodeStarter starts OpenCode sessions.
type OpenCodeStarter struct {
	// Folder is where each session's OpenCode configuration is written,
	// in a folder of its own; it is required.
	Folder string
	// Launchers resolves a request's Launcher into its command and
	// environment; nil is agent.PlainLaunchers.
	Launchers agent.Launchers
	// launch starts the server; nil starts `opencode serve` through
	// subprocess.Start. Tests replace it with a fake API.
	launch launchServer
}

// Start starts `opencode serve` for the request's folder, creates its
// session, or, when the request continues one, takes up the folder's newest,
// and opens its event stream.
func (starter OpenCodeStarter) Start(request agent.SessionRequest) (agent.Session, error) {
	var model *modelReference
	var err error
	model, err = parseModel(request.Model)
	if err != nil {
		return nil, err
	}
	var server *runningServer
	server, err = startServer(starter.Folder, request, agent.LaunchersOr(starter.Launchers), starter.launch)
	if err != nil {
		return nil, err
	}
	var sessionIdentifier string
	var reportedModel *modelReference
	sessionIdentifier, reportedModel, err = openSession(server.client, request, model)
	if err != nil {
		server.stop()
		return nil, err
	}
	var streamContext context.Context
	var cancelStream context.CancelFunc
	streamContext, cancelStream = context.WithCancel(context.Background())
	var stream io.ReadCloser
	stream, err = server.client.openEvents(streamContext)
	if err != nil {
		cancelStream()
		server.stop()
		return nil, err
	}
	var session *OpenCodeSession = &OpenCodeSession{
		client:       server.client,
		server:       server,
		identifier:   sessionIdentifier,
		stream:       stream,
		cancelStream: cancelStream,
		streamEnded:  make(chan struct{}),
		status:       agent.Status{Model: modelName(reportedModel, request.Model), SessionIdentifier: sessionIdentifier},
		toolNames:    map[string]string{},
	}
	var readEvents func() = func() {
		session.readEvents()
	}
	go readEvents()
	return session, nil
}

// openSession returns the session a start runs on, and the model it runs on.
// With Continue it is the newest session of the bot's working folder, put on
// the request's model when one is named and keeping its own otherwise; a
// folder with no session, or a start without Continue, gets a new session.
func openSession(client *openCodeClient, request agent.SessionRequest, model *modelReference) (string, *modelReference, error) {
	var callContext context.Context
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(context.Background(), serverTimeout)
	defer cancel()
	if request.Continue {
		var existing *sessionInfo
		var err error
		existing, err = client.newestSession(callContext, request.WorkingFolder)
		if err != nil {
			return "", nil, err
		}
		if existing != nil {
			return continueSession(callContext, client, *existing, model)
		}
	}
	var sessionIdentifier string
	var err error
	sessionIdentifier, err = client.createSession(callContext, request.WorkingFolder, model)
	if err != nil {
		return "", nil, err
	}
	return sessionIdentifier, model, nil
}

// continueSession takes up existing, switching it to model when one is
// named. A listed session with no ID fails the start, rather than silently
// beginning a new conversation and losing the one it was to take up.
func continueSession(callContext context.Context, client *openCodeClient, existing sessionInfo, model *modelReference) (string, *modelReference, error) {
	if existing.Identifier == "" {
		return "", nil, errors.New("opencode: the folder's newest session has no id")
	}
	if model == nil {
		return existing.Identifier, existing.Model, nil
	}
	var err error = client.switchModel(callContext, existing.Identifier, model)
	if err != nil {
		return "", nil, err
	}
	return existing.Identifier, model, nil
}

// modelReference names a model as OpenCode's API does: its provider and id,
// and a variant when one is chosen.
type modelReference struct {
	ProviderIdentifier string `json:"providerID"`
	Identifier         string `json:"id"`
	Variant            string `json:"variant,omitempty"`
}

// Name is the model as a launcher's configuration names it,
// provider/model, with its variant when one is chosen.
func (model modelReference) Name() string {
	var name string = model.Identifier
	if model.ProviderIdentifier != "" {
		name = model.ProviderIdentifier + "/" + model.Identifier
	}
	if model.Variant != "" {
		name += "#" + model.Variant
	}
	return name
}

// parseModel reads a launcher's model, provider/model, into the reference
// the API takes; empty names no model.
func parseModel(name string) (*modelReference, error) {
	if strings.TrimSpace(name) == "" {
		return nil, nil
	}
	var provider string
	var rest string
	var found bool
	provider, rest, found = strings.Cut(name, "/")
	if !found || provider == "" || rest == "" {
		return nil, fmt.Errorf("opencode: the model %q is not provider/model", name)
	}
	var reference modelReference = modelReference{ProviderIdentifier: provider, Identifier: rest}
	var before string
	var after string
	var hasVariant bool
	if before, after, hasVariant = strings.Cut(rest, "#"); hasVariant {
		reference.Identifier = before
		reference.Variant = after
	}
	return &reference, nil
}

// modelName is the model a session reports: provider/model with its variant
// when one is chosen, or the configuration's name when no model is named.
func modelName(model *modelReference, configured string) string {
	if model == nil {
		return configured
	}
	return model.Name()
}
