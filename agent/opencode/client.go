// The HTTP API of one OpenCode server: each request carries the server's
// basic authentication, and its JSON answer is read back
// (BotDevTeam's docs/opencode-harness-design.md §How it works).

package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// answerLimit bounds an answer other than the event stream.
const answerLimit int64 = 1 << 20

// openCodeClient drives one server's API with its per-session password.
type openCodeClient struct {
	baseAddress string
	password    string
	client      *http.Client
}

// newOpenCodeClient is a client of the server at baseAddress.
func newOpenCodeClient(baseAddress string, password string) *openCodeClient {
	return &openCodeClient{baseAddress: baseAddress, password: password, client: &http.Client{}}
}

// do performs one request, with the server's basic authentication, and
// decodes its JSON answer into answer when one is asked for.
func (client *openCodeClient) do(callContext context.Context, method string, path string, body any, answer any) error {
	var reader io.Reader
	if body != nil {
		var encoded []byte
		var err error
		encoded, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("opencode: encoding the request for %s: %w", path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	var request *http.Request
	var err error
	request, err = http.NewRequestWithContext(callContext, method, client.baseAddress+path, reader)
	if err != nil {
		return fmt.Errorf("opencode: making the request for %s: %w", path, err)
	}
	request.SetBasicAuth(serverUsername, client.password)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	var response *http.Response
	response, err = client.client.Do(request)
	if err != nil {
		return fmt.Errorf("opencode: %s %s: %w", method, path, err)
	}
	defer response.Body.Close()
	var said []byte
	said, _ = io.ReadAll(io.LimitReader(response.Body, answerLimit))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("opencode: %s %s: %s: %.200s",
			method, path, response.Status, strings.TrimSpace(string(said)))
	}
	if answer == nil {
		return nil
	}
	err = json.Unmarshal(said, answer)
	if err != nil {
		return fmt.Errorf("opencode: reading %s %s's answer: %w", method, path, err)
	}
	return nil
}

// waitForAPI asks the server's info until it answers, or the server exits,
// or startTimeout passes.
func (client *openCodeClient) waitForServer(process serverProcess) error {
	var deadline time.Time = time.Now().Add(startTimeout)
	for {
		var callContext context.Context
		var cancel context.CancelFunc
		callContext, cancel = context.WithTimeout(context.Background(), serverTimeout)
		var err error = client.do(callContext, http.MethodGet, "/api/info", nil, nil)
		cancel()
		if err == nil {
			return nil
		}
		select {
		case <-process.Exited():
			var waitError error = process.Wait()
			if waitError == nil {
				return fmt.Errorf("opencode: the server exited before answering: %w", ErrServerEnded)
			}
			return fmt.Errorf("opencode: the server exited before answering: %w", waitError)
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("opencode: the server did not answer within %s: %w", startTimeout, err)
		}
		time.Sleep(startPollInterval)
	}
}

// newestSession returns the most recent top-level session of folder, or nil
// when the folder has none: the conversation a continuing session takes up.
// A sub-agent's session, which has a parent, and an archived one are left out.
func (client *openCodeClient) newestSession(callContext context.Context, folder string) (*sessionInfo, error) {
	var query url.Values = url.Values{}
	query.Set("directory", folder)
	query.Set("order", "desc")
	query.Set("limit", "1")
	query.Set("parentID", "null")
	query.Set("archived", "false")
	var answer struct {
		Data []sessionInfo `json:"data"`
	}
	var err error = client.do(callContext, http.MethodGet, "/api/session?"+query.Encode(), nil, &answer)
	if err != nil {
		return nil, err
	}
	if len(answer.Data) == 0 {
		return nil, nil
	}
	return &answer.Data[0], nil
}

// createSession creates a session at folder, on model when one is named, and
// returns its ID.
func (client *openCodeClient) createSession(callContext context.Context, folder string, model *modelReference) (string, error) {
	var body createSessionRequest = createSessionRequest{
		Location: locationReference{Directory: folder},
		Model:    model,
	}
	var answer struct {
		Data sessionInfo `json:"data"`
	}
	var err error = client.do(callContext, http.MethodPost, "/api/session", body, &answer)
	if err != nil {
		return "", err
	}
	if answer.Data.Identifier == "" {
		return "", errors.New("opencode: the created session has no id")
	}
	return answer.Data.Identifier, nil
}

// sendPrompt queues text as the session's next message, delivered as delivery
// and, when one is given, under id; empty for either leaves the server's
// default. It returns once the message is queued, not when the turn ends.
func (client *openCodeClient) sendPrompt(callContext context.Context, sessionIdentifier string, text string, delivery string, identifier string) error {
	var body promptRequest = promptRequest{Identifier: identifier, Text: text, Delivery: delivery}
	return client.do(callContext, http.MethodPost, sessionPath(sessionIdentifier, "prompt"), body, nil)
}

// compact asks the session to compact its conversation under id. It returns
// once the server has queued the compaction, not when it ends. OpenCode's
// compaction takes no instructions of what to keep.
func (client *openCodeClient) compact(callContext context.Context, sessionIdentifier string, identifier string) error {
	var body compactRequest = compactRequest{Identifier: identifier}
	return client.do(callContext, http.MethodPost, sessionPath(sessionIdentifier, "compact"), body, nil)
}

// cancelInbox removes a message steered into the session before the server
// delivers it; one already delivered is left as it is.
func (client *openCodeClient) cancelInbox(callContext context.Context, sessionIdentifier string, inboxIdentifier string) error {
	return client.do(callContext, http.MethodDelete, inboxPath(sessionIdentifier, inboxIdentifier), nil, nil)
}

// openEvents opens the server's event stream, which the caller closes.
func (client *openCodeClient) openEvents(callContext context.Context) (io.ReadCloser, error) {
	var request *http.Request
	var err error
	request, err = http.NewRequestWithContext(callContext, http.MethodGet, client.baseAddress+"/api/event", nil)
	if err != nil {
		return nil, fmt.Errorf("opencode: making the request for the event stream: %w", err)
	}
	request.SetBasicAuth(serverUsername, client.password)
	request.Header.Set("Accept", "text/event-stream")
	var response *http.Response
	response, err = client.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("opencode: opening the event stream: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("opencode: opening the event stream: %s", response.Status)
	}
	return response.Body, nil
}

// interrupt stops the session's running turn.
func (client *openCodeClient) interrupt(callContext context.Context, sessionIdentifier string) error {
	return client.do(callContext, http.MethodPost, sessionPath(sessionIdentifier, "interrupt"), nil, nil)
}

// switchModel changes the model of the session's following turns.
func (client *openCodeClient) switchModel(callContext context.Context, sessionIdentifier string, model *modelReference) error {
	var body struct {
		Model *modelReference `json:"model"`
	} = struct {
		Model *modelReference `json:"model"`
	}{Model: model}
	return client.do(callContext, http.MethodPost, sessionPath(sessionIdentifier, "model"), body, nil)
}

// contextMessages lists the messages of the session's conversation.
func (client *openCodeClient) contextMessages(callContext context.Context, sessionIdentifier string) ([]json.RawMessage, error) {
	var answer struct {
		Data []json.RawMessage `json:"data"`
	}
	var err error = client.do(callContext, http.MethodGet, sessionPath(sessionIdentifier, "context"), nil, &answer)
	if err != nil {
		return nil, err
	}
	return answer.Data, nil
}

// sessionPath is the API path of one of the session's operations.
func sessionPath(sessionIdentifier string, operation string) string {
	return "/api/session/" + url.PathEscape(sessionIdentifier) + "/" + operation
}

// inboxPath is the API path of one message in the session's inbox.
func inboxPath(sessionIdentifier string, inboxIdentifier string) string {
	return "/api/session/" + url.PathEscape(sessionIdentifier) + "/inbox/" + url.PathEscape(inboxIdentifier)
}

// promptRequest is the body that queues a message in a session.
type promptRequest struct {
	Identifier string `json:"id,omitempty"`
	Text       string `json:"text"`
	Delivery   string `json:"delivery,omitempty"`
}

// compactRequest is the body that queues a compaction in a session.
type compactRequest struct {
	Identifier string `json:"id,omitempty"`
}

// createSessionRequest is the body that creates a session.
type createSessionRequest struct {
	Location locationReference `json:"location"`
	Model    *modelReference   `json:"model,omitempty"`
}

// locationReference is the folder a session runs in.
type locationReference struct {
	Directory string `json:"directory"`
}

// sessionInfo is what the API reports about a session.
type sessionInfo struct {
	Identifier string          `json:"id"`
	Model      *modelReference `json:"model"`
}
