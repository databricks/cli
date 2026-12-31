package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/aitools/mcp"
)

const (
	authenticateTool = "authenticate"

	codeSignInRequired = -32006
	codeURLElicitation = -32042
)

// urlPattern finds the http and https URLs in a text. A URL ends at a space or at a character that cannot be in one
// here, such as a bracket, a quote or an emphasis mark, so the URL of a markdown link or a `<url>` is found too.
var urlPattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile("https?://[^\\s<>()\\[\\]\"'*`]+")
})

// queueProgressInterval is how often a call that waits for the sign-in ahead of it reports progress. Tests shorten it.
var queueProgressInterval = 2 * time.Second

var listChangedNotification = []byte(`{"jsonrpc":"` + jsonRPCVersion + `","method":"` + methodListChanged + `"}`)

// SignInRequest says how one sign-in runs.
type SignInRequest struct {
	// Open opens the sign-in page. It is false when the page must not open again in this session.
	Open bool
	// Progress is called on each poll of the wait with the sign-in page, so that the client can show where the user
	// finishes, whether or not this attempt opened the page. It is never nil.
	Progress func(pageURL string)
	// Stderr receives the progress lines of the sign-in. Writes to it are serialized with the bridge's diagnostics.
	Stderr io.Writer
}

// SignInFunc runs the sign-in for the authenticate tool and waits for it. It reports alreadySignedIn when the caller
// needed no sign-in, and urlShown when the sign-in page's URL was printed, which is so even when the wait is then
// canceled. Its error is the answer's text.
type SignInFunc func(ctx context.Context, req SignInRequest) (alreadySignedIn, urlShown bool, err error)

// Recorder receives the proxy's telemetry events. The command implements it, so the proxy does not
// build telemetry events itself.
type Recorder interface {
	// SignInPrompted runs after the wait of an authenticate call that showed the sign-in page: one it opened, or one an
	// earlier canceled call opened, which the user may still have open. signedIn reports whether the credential became
	// ACTIVE. A retry after a canceled call reports its own outcome.
	SignInPrompted(ctx context.Context, signedIn bool)
}

// Challenge turns on sign-in handling for a service that needs a provider sign-in.
type Challenge struct {
	// Service is the full name of the MCP service, for example system.ai.github.
	Service string
	// Profile is the bound profile's name.
	Profile string
	// Host is the bound profile's workspace URL. Sign-in URLs must be on this host, or name WorkspaceID.
	Host string
	// WorkspaceID is the ID of the bound workspace, or "" when it is not known. A sign-in URL on any host that names it in
	// o= or w= is this service's sign-in page too, since a gateway may name the workspace by an alias host.
	WorkspaceID string
	// Label names the provider in messages.
	Label string
	// LoginCommand is the command that signs the profile in to the service, as the hints print it.
	LoginCommand string
	// PinnedFile is the config file the server is pinned to, or "" (see mcp.PinnedFile). The auth hint names it.
	PinnedFile string
	// LogoutCommand is the command that removes the profile's sign-in to the service. The answer names it when the service
	// still asks for a sign-in after the credential reads as signed in.
	LogoutCommand string
	// SignIn runs the sign-in. The command provides it, so the proxy never polls or opens a browser itself. Its error is
	// the answer's text, so it names the service, the profile and the fix.
	SignIn SignInFunc
	// Recorder logs the sign-in prompt. The command provides it; it must not be nil.
	Recorder Recorder
}

// signInHooks applies the sign-in rules to the bridge. Services without a challenge get no hooks.
type signInHooks struct {
	c *Challenge
	// stderr is the bridge's stderr, which SignIn writes its progress to.
	stderr io.Writer

	// turn is held by the authenticate call whose sign-in runs, so that the calls run one at a time. It has room for one
	// call. A call waits for it under its own context (see acquire). pageCanceled is read and written under it.
	turn chan struct{}
	// pageCanceled means the last attempt showed the sign-in page and the client canceled it before the sign-in
	// completed. The user may still be on that page, so the next attempt does not open it again. It is guarded by turn,
	// not by stateMu.
	pageCanceled bool

	// stateMu guards the fields below. It is held only briefly, so an answer to a request is not held up by a sign-in.
	stateMu sync.Mutex
	// exposed means the agent's list shows the authenticate tool: a challenge sets it, and a tools/list that passes through
	// unchallenged clears it, unless a call challenge is pending (see callChallenged). The tool is the proxy's only while it
	// is exposed.
	exposed bool
	// ownAuthenticate means the first page of the service's last list had a tool named authenticate, which the proxy neither
	// adds nor intercepts. A challenge that shows the proxy's own list clears it.
	ownAuthenticate bool
	// alreadySignedIn means the last authenticate answered "Already signed in".
	alreadySignedIn bool
	// stillChallenged means the service challenged the session after an "Already signed in" answer: the credential reads as
	// signed in, but the service does not accept it. The next authenticate does not sign in, since the proxy never deletes a
	// credential; it answers with the logout command instead, and clears this.
	stillChallenged bool
	// callChallenged means the last challenge came from a tools/call, and no sign-in has ended and no call has passed
	// since. The agent was told to call authenticate, so a tools/list that passes still lists it.
	callChallenged bool
	// callPending means the last challenge came from a tools/call, and no tools/call has succeeded since. A sign-in that
	// ends does not clear it, so a tools/list that passes does not end the "Already signed in" state of that challenge.
	callPending bool
}

// newSignInHooks returns the sign-in hooks of c. Progress lines of a sign-in are written to stderr.
func newSignInHooks(c *Challenge, stderr io.Writer) *signInHooks {
	return &signInHooks{c: c, stderr: stderr, turn: make(chan struct{}, 1)}
}

// Local answers the authenticate tool call once the session has been challenged. Before that, and for other requests and
// messages that do not decode, the request is forwarded.
func (h *signInHooks) Local(ctx context.Context, request []byte, notify func([]byte)) ([][]byte, bool) {
	var req struct {
		message
		Params struct {
			Name string `json:"name"`
			Meta struct {
				ProgressToken *json.RawMessage `json:"progressToken"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal(request, &req) != nil || !req.isRequest() || req.Method != methodToolsCall || req.Params.Name != authenticateTool {
		return nil, false
	}
	h.stateMu.Lock()
	intercept := h.exposed && !h.ownAuthenticate
	h.stateMu.Unlock()
	if !intercept {
		return nil, false
	}
	var progressToken json.RawMessage
	if req.Params.Meta.ProgressToken != nil {
		progressToken = *req.Params.Meta.ProgressToken
	}
	return h.authenticate(ctx, req.ID, progressToken, notify), true
}

// Result replaces a challenged tools/list answer with the authenticate tool. A challenged tools/call
// answer becomes a sign-in message, followed by tools/list_changed so an agent that cached its list re-lists. A 401 that
// is not a challenge becomes the auth failure (see authFailure). Only the response to the request is read; any other
// message passes through untouched.
func (h *signInHooks) Result(_ context.Context, request []byte, status int, message []byte) ([][]byte, error) {
	req, err := parseMessage(request)
	if err != nil {
		return nil, err
	}
	// Only the responses to tools/list and tools/call are read for a challenge or a success. An HTTP 401 is read for any
	// request, since it is an auth failure unless its body asks for a sign-in.
	if req.Method != methodToolsList && req.Method != methodToolsCall && status != http.StatusUnauthorized {
		return [][]byte{message}, nil
	}
	// A message that is not the response to the request, or whose shape the checks do not read, is neither a challenge nor
	// a success, so it passes through.
	reply, ok := readReply(message, req)
	if !ok {
		return [][]byte{message}, nil
	}
	challenged := h.challenged(&reply)
	if status == http.StatusUnauthorized && !challenged {
		return [][]byte{errorResponse(req.ID, codeUpstream, h.authFailure())}, nil
	}
	if req.Method != methodToolsList && req.Method != methodToolsCall {
		return [][]byte{message}, nil
	}
	if challenged {
		h.recordChallenge(req.Method)
		if req.Method == methodToolsList {
			return [][]byte{h.authenticateList(req.ID)}, nil
		}
		return [][]byte{h.signInRequired(req.ID), listChangedNotification}, nil
	}
	// A result with no error and no isError means the service accepts the caller's credential. An error answer, such as a
	// JSON-RPC error on HTTP 200, a failure the bridge wrote for the request, or an isError result without a sign-in URL,
	// says nothing about it.
	if status/100 == 2 && reply.Error == nil && reply.Result != nil && !reply.Result.IsError {
		msg, err := h.succeeded(request, req.Method, message)
		if err != nil {
			return nil, err
		}
		return [][]byte{msg}, nil
	}
	return [][]byte{message}, nil
}

// recordChallenge records a challenge to a request of method. The authenticate tool is listed from now on, and a challenge
// that follows an "Already signed in" answer leaves the next authenticate with the logout answer.
func (h *signInHooks) recordChallenge(method string) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.exposed = true
	h.callChallenged = method == methodToolsCall
	h.callPending = h.callChallenged
	if method == methodToolsList {
		// The list the agent gets is the proxy's one-tool list, so the service's authenticate tool is not on it.
		h.ownAuthenticate = false
	}
	if h.alreadySignedIn {
		h.stillChallenged = true
		h.alreadySignedIn = false
	}
}

// succeeded records a successful answer to a request of method, and returns the message to write. A successful tools/call
// ends the "Already signed in" state, the pending logout answer, and a call challenge. A tools/list answer ends the first
// two too, unless the pending challenge came from a tools/call, which only a successful tools/call ends. It also takes the
// authenticate tool off the list, since the list is the service's again, unless a call challenge is still pending; then
// the tool stays on it.
func (h *signInHooks) succeeded(request []byte, method string, message []byte) ([]byte, error) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	if method == methodToolsCall {
		h.alreadySignedIn = false
		h.stillChallenged = false
		h.callPending = false
		h.callChallenged = false
		return message, nil
	}
	if !h.callPending {
		h.alreadySignedIn = false
		h.stillChallenged = false
	}
	if !h.callChallenged {
		if err := h.recordOwnAuthenticate(request, message); err != nil {
			return nil, err
		}
		h.exposed = false
		return message, nil
	}
	return h.withAuthenticate(request, message)
}

// recordOwnAuthenticate records whether the first page of a tools/list result that passed has a tool named authenticate.
// A later call challenge relies on it: the agent's list is then the service's, so its authenticate is forwarded and not
// intercepted. Other pages are not the agent's list, so they leave it as it is.
func (h *signInHooks) recordOwnAuthenticate(request, msg []byte) error {
	firstPage, err := isFirstPage(request)
	if err != nil || !firstPage {
		return err
	}
	tools, err := resultTools(msg)
	if err != nil {
		return err
	}
	h.ownAuthenticate, err = hasToolNamed(tools, authenticateTool)
	return err
}

// withAuthenticate adds the authenticate tool to the tools of a tools/list result, which has a result. Only the first page
// gets it, since a page that has no cursor is the start of the list. A list that already has a tool named authenticate
// keeps its own, and the proxy neither adds one nor intercepts calls to it.
func (h *signInHooks) withAuthenticate(request, msg []byte) ([]byte, error) {
	firstPage, err := isFirstPage(request)
	if err != nil {
		return nil, err
	}
	if !firstPage {
		return msg, nil
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal(msg, &env); err != nil {
		return nil, err
	}
	result, err := decodeObject(env[keyResult])
	if err != nil {
		return nil, fmt.Errorf("tools/list result: %w", err)
	}
	var tools []json.RawMessage
	if err := json.Unmarshal(member(result, keyTools), &tools); err != nil {
		return nil, fmt.Errorf("tools/list tools: %w", err)
	}
	own, err := hasToolNamed(tools, authenticateTool)
	if err != nil {
		return nil, err
	}
	h.ownAuthenticate = own
	if own {
		return msg, nil
	}
	tool, err := json.Marshal(h.authenticateToolDef())
	if err != nil {
		return nil, err
	}
	if result[keyTools], err = json.Marshal(append(tools, tool)); err != nil {
		return nil, err
	}
	if env[keyResult], err = json.Marshal(result); err != nil {
		return nil, err
	}
	return json.Marshal(env)
}

// resultTools returns the tools of a tools/list result.
func resultTools(msg []byte) ([]json.RawMessage, error) {
	var env struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(msg, &env); err != nil {
		return nil, fmt.Errorf("tools/list result: %w", err)
	}
	return env.Result.Tools, nil
}

// hasToolNamed reports whether one of tools is named name.
func hasToolNamed(tools []json.RawMessage, name string) (bool, error) {
	for _, raw := range tools {
		var tool struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &tool); err != nil {
			return false, fmt.Errorf("tools/list tool: %w", err)
		}
		if tool.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// isFirstPage reports whether a tools/list request asks for the first page, which has no cursor.
func isFirstPage(request []byte) (bool, error) {
	var req struct {
		Params struct {
			Cursor string `json:"cursor"`
		} `json:"params"`
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return false, err
	}
	return req.Params.Cursor == "", nil
}

// readReply decodes an upstream message as challenge detection reads it. It reports false when the message is not the
// response to request, or when its shape is not one the checks read.
func readReply(message []byte, request message) (upstreamReply, bool) {
	var reply upstreamReply
	if json.Unmarshal(message, &reply) != nil || !reply.isResponseTo(request) {
		return reply, false
	}
	return reply, true
}

// upstreamReply is an upstream message as challenge detection reads it: its envelope, and its error or result.
type upstreamReply struct {
	message
	Error *struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	} `json:"error"`
	Result *struct {
		IsError bool          `json:"isError"`
		Content []textContent `json:"content"`
	} `json:"result"`
}

type textContent struct {
	Text string `json:"text"`
}

// challenged reports whether an upstream answer says the caller must sign in: JSON-RPC -32006, a -32042 whose elicitations
// are all sign-in URLs, or an isError result whose text has one. An HTTP 401 is a challenge only with one of these bodies.
func (h *signInHooks) challenged(reply *upstreamReply) bool {
	if reply.Error != nil {
		switch reply.Error.Code {
		case codeSignInRequired:
			return true
		case codeURLElicitation:
			return h.urlElicitation(reply.Error.Data)
		}
		return false
	}
	return reply.Result != nil && reply.Result.IsError && h.textHasSignInURL(reply.Result.Content)
}

// urlElicitation reports whether data lists one or more URL elicitations, all of them sign-in URLs.
// A mixed challenge, such as an approval request, is not a sign-in.
func (h *signInHooks) urlElicitation(data json.RawMessage) bool {
	var d struct {
		Elicitations []struct {
			Mode string `json:"mode"`
			URL  string `json:"url"`
		} `json:"elicitations"`
	}
	if json.Unmarshal(data, &d) != nil || len(d.Elicitations) == 0 {
		return false
	}
	for _, e := range d.Elicitations {
		if e.Mode != "url" || !h.isSignInURL(e.URL) {
			return false
		}
	}
	return true
}

// textHasSignInURL reports whether one of the texts contains a sign-in URL. Punctuation or emphasis after the URL is the
// sentence's, not part of the URL, unless the URL as it stands is a sign-in URL: a service name may end in "_".
func (h *signInHooks) textHasSignInURL(content []textContent) bool {
	for _, c := range content {
		for _, found := range urlPattern().FindAllString(c.Text, -1) {
			if h.isSignInURL(found) || h.isSignInURL(strings.TrimRight(found, ".,:;!?_")) {
				return true
			}
		}
	}
	return false
}

// isSignInURL reports whether raw is this service's sign-in page: on the profile's host, or on any host when it names the
// bound workspace in o= or w=.
func (h *signInHooks) isSignInURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	base, err := url.Parse(h.c.Host)
	if err != nil {
		return false
	}
	query := u.Query()
	if u.Scheme != base.Scheme || u.Path != mcp.SignInPath || !strings.EqualFold(query.Get("name"), h.c.Service) {
		return false
	}
	namesWorkspace := h.c.WorkspaceID != "" && (query.Get("o") == h.c.WorkspaceID || query.Get("w") == h.c.WorkspaceID)
	return strings.EqualFold(u.Host, base.Host) || namesWorkspace
}

// authFailure is the answer to a 401 that does not ask for a sign-in: the Databricks credential was rejected, and the
// profile's login fixes that. The text is the refresh guard's, so the two read alike.
func (h *signInHooks) authFailure() string {
	cause := errors.New("the MCP service rejected the credential of the profile (HTTP 401)")
	return fmt.Sprintf("%v\nThen restart the MCP server in your agent", mcp.AuthErrorIn(h.c.Profile, h.c.PinnedFile, cause))
}

// authenticateList is the one-tool list a challenged service answers with.
func (h *signInHooks) authenticateList(id json.RawMessage) []byte {
	return resultResponse(id, map[string]any{keyTools: []any{h.authenticateToolDef()}})
}

// authenticateToolDef is the definition of the authenticate tool, as a tools/list result lists it.
func (h *signInHooks) authenticateToolDef() map[string]any {
	return map[string]any{
		"name": authenticateTool,
		"description": fmt.Sprintf("Sign-in is required before this Databricks MCP service (%s, workspace %s, CLI profile %s) can list or run its tools. "+
			"Call this tool when the user asks for this service. It opens a browser for the user to sign in to %s with the same account as the Databricks profile "+
			"and waits until the sign-in completes. After it succeeds, retry the user's original request in the same turn.",
			h.c.Service, h.c.Host, h.c.Profile, h.c.Label),
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	}
}

// signInRequired answers a challenged tool call without opening a browser.
func (h *signInHooks) signInRequired(id json.RawMessage) []byte {
	h.stateMu.Lock()
	ownAuthenticate := h.ownAuthenticate
	stillChallenged := h.stillChallenged
	h.stateMu.Unlock()
	// After an "Already signed in" answer, neither authenticate nor login can fix the challenge, so the call is answered
	// with the logout command, as the next authenticate would be.
	if stillChallenged && !ownAuthenticate {
		return toolResult(id, h.stillChallengedText(), true)
	}
	// A call to the service's own authenticate tool is forwarded, not the sign-in, so the answer then names the login only.
	next := "Call the authenticate tool, or run: " + h.c.LoginCommand
	if ownAuthenticate {
		next = "Run: " + h.c.LoginCommand
	}
	text := fmt.Sprintf("%s on profile %s needs a one-time sign-in to %s. %s. "+
		"If the consent screen says your organization requires approval, share the app name shown there with your Databricks admin.",
		h.c.Service, h.c.Profile, h.c.Label, next)
	return toolResult(id, text, true)
}

// authenticate runs the sign-in and answers the tool call. The page opens unless the last attempt was canceled while its
// page was showing (see pageCanceled). With a progressToken, each poll is reported through notify.
func (h *signInHooks) authenticate(ctx context.Context, id, progressToken json.RawMessage, notify func([]byte)) [][]byte {
	p := &poller{token: progressToken, label: h.c.Label, notify: notify}
	if !h.acquire(ctx, p.report) {
		return nil
	}
	defer h.release()

	// A call that the client canceled leaves the logout answer to the next call.
	h.stateMu.Lock()
	stillChallenged := h.stillChallenged && ctx.Err() == nil
	if stillChallenged {
		h.stillChallenged = false
	}
	h.stateMu.Unlock()
	if stillChallenged {
		// A sign-in cannot change what the service accepts, and the proxy does not delete the credential, so the caller logs
		// out first. The page is not opened.
		return [][]byte{toolResult(id, h.stillChallengedText(), true)}
	}
	if ctx.Err() != nil {
		return nil
	}

	open := !h.pageCanceled
	alreadySignedIn, urlShown, err := h.c.SignIn(ctx, SignInRequest{
		Open: open,
		Progress: func(pageURL string) {
			p.report(ctx, pageURL)
		},
		Stderr: h.stderr,
	})
	// A prompt is a page the user was shown. A caller that was already signed in, or a sign-in that failed before its
	// URL was printed, prompted nobody.
	if !alreadySignedIn && urlShown {
		h.c.Recorder.SignInPrompted(ctx, err == nil)
	}
	h.pageCanceled = urlShown && err != nil && ctx.Err() != nil
	h.stateMu.Lock()
	h.alreadySignedIn = err == nil && alreadySignedIn
	if err == nil {
		// The sign-in ended, so the next list is the service's own, unless it is challenged again.
		h.callChallenged = false
	}
	h.stateMu.Unlock()
	if ctx.Err() != nil {
		// A canceled request is not answered.
		return nil
	}
	switch {
	case err == nil && alreadySignedIn:
		// The credential was there already, for example from `mcp login` in a terminal, while the agent's list still
		// shows only authenticate, so the agent lists again.
		return [][]byte{
			toolResult(id, fmt.Sprintf("Already signed in to %s on profile %s. Tools are available now; retry the user's request in this turn.", h.c.Service, h.c.Profile), false),
			listChangedNotification,
		}
	case err == nil:
		return [][]byte{
			toolResult(id, fmt.Sprintf("Signed in to %s on profile %s. Tools are available now; retry the user's request in this turn.", h.c.Service, h.c.Profile), false),
			listChangedNotification,
		}
	default:
		return [][]byte{toolResult(id, err.Error(), true)}
	}
}

// poller reports the polls of one authenticate call to the client, when the call sent a progress token.
type poller struct {
	token  json.RawMessage
	label  string
	notify func([]byte)
	polls  int
}

// report sends the progress of the next poll. A poll that fires after the client canceled the call reports nothing for it.
func (p *poller) report(ctx context.Context, pageURL string) {
	if len(p.token) == 0 || ctx.Err() != nil {
		return
	}
	p.polls++
	p.notify(progressNotification(p.token, p.polls, p.label, pageURL))
}

// stillChallengedText is the answer to authenticate while the service still asks for a sign-in after the credential
// reads as signed in.
func (h *signInHooks) stillChallengedText() string {
	return fmt.Sprintf("%s on profile %s reads as signed in, but the service still asks for a sign-in. Run: %s, then call authenticate again.",
		h.c.Service, h.c.Profile, h.c.LogoutCommand)
}

// acquire takes the turn that lets an authenticate call run its sign-in. While the call waits for the turn, it reports
// progress every queueProgressInterval, so that a client does not give up on it, and it returns false when ctx is done
// first. A call whose ctx is done once it has the turn gives the turn back and returns false, so a call the client
// canceled before its own attempt starts touches no state.
func (h *signInHooks) acquire(ctx context.Context, report func(ctx context.Context, pageURL string)) bool {
	ticker := time.NewTicker(queueProgressInterval) //nolint:forbidigo // progress report keeps a queued client from giving up, in real time
	defer ticker.Stop()
	for {
		select {
		case h.turn <- struct{}{}:
			if ctx.Err() != nil {
				h.release()
				return false
			}
			return true
		case <-ticker.C:
			report(ctx, "")
		case <-ctx.Done():
			return false
		}
	}
}

// release gives the turn taken by acquire to the next call.
func (h *signInHooks) release() {
	<-h.turn
}

// progressNotification is the notifications/progress message for the n-th poll of a sign-in that the client asked to
// hear about through token. A non-empty pageURL is the page the user finishes at.
func progressNotification(token json.RawMessage, n int, label, pageURL string) []byte {
	message := fmt.Sprintf("Waiting for the sign-in to %s to complete.", label)
	if pageURL != "" {
		message += " Finish at " + pageURL
	}
	// Cannot fail: the token came from a parsed request and the rest holds plain values.
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": jsonRPCVersion,
		"method":  methodProgress,
		"params": map[string]any{
			"progressToken": token,
			"progress":      n,
			"message":       message,
		},
	})
	return b
}

// toolResult builds a tool call result with one text content item.
func toolResult(id json.RawMessage, text string, isError bool) []byte {
	return resultResponse(id, map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
		"isError": isError,
	})
}
