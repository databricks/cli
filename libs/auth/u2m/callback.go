package u2m

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"strconv"

	"github.com/databricks/cli/libs/auth/landing"
)

type oauthResult struct {
	Error            string
	ErrorDescription string
	State            string
	Code             string
	Issuer           string
	// TargetWorkspaceID and PerAccountURL are only set when the server returned
	// an account-level code for a login that picked a workspace on a SPOG host.
	TargetWorkspaceID string
	PerAccountURL     string
	Host              string
}

// callbackServer is a server that listens for the redirect from the Databricks
// identity provider. It renders the landing/page.tmpl template showing the
// result of the authentication attempt.
type callbackServer struct {
	// ctx is the context used when waiting for the redirect from the identity
	// provider. This is needed because the Handler() method from the oauth2
	// library does not accept a context.
	ctx context.Context

	// srv is the server that listens for the redirect from the identity provider.
	srv http.Server

	// browser is a function that opens a browser to the given URL.
	browser func(string) error

	// arg is the OAuth argument used to authenticate.
	arg OAuthArgument

	// renderErrCh is a channel that receives an error if rendering the
	// landing/page.tmpl template fails.
	renderErrCh chan error

	// feedbackCh is a channel that receives the result of the authentication
	// attempt.
	feedbackCh chan oauthResult

	// tmpl is the template used to render the response page after the user is
	// redirected back to the callback server.
	tmpl *template.Template

	// profile is the optional CLI profile name shown in the identity list.
	profile string

	// workspaceID is the optional SPOG workspace ID used to build a clickable
	// workspace URL when authenticating against a unified host.
	workspaceID string

	// card is an optional desktop-only callout band rendered on success pages.
	card *landing.Card
}

// newCallbackServer creates a new callback server that listens for the redirect
// from the Databricks identity provider.
func (a *PersistentAuth) newCallbackServer() (*callbackServer, error) {
	tmpl, err := landing.ParseTemplate()
	if err != nil {
		return nil, err
	}
	cb := &callbackServer{
		feedbackCh:  make(chan oauthResult),
		renderErrCh: make(chan error),
		tmpl:        tmpl,
		ctx:         a.ctx,
		browser:     a.browser,
		arg:         a.oAuthArgument,
		profile:     a.landingPageProfile,
		workspaceID: a.landingPageWorkspaceID,
		card:        a.landingPageCard,
	}
	cb.srv.Handler = cb
	go func() {
		_ = cb.srv.Serve(a.ln)
	}()
	return cb, nil
}

// Close closes the callback server.
func (cb *callbackServer) Close() error {
	return cb.srv.Close()
}

// ServeHTTP handles the OAuth redirect at "/", renders the landing page, and
// forwards the callback parameters to awaitResult. Non-root paths (such as
// browser /favicon.ico requests) receive 404 without signaling feedbackCh.
func (cb *callbackServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	res := oauthResult{
		Error:             r.FormValue("error"),
		ErrorDescription:  r.FormValue("error_description"),
		Code:              r.FormValue("code"),
		State:             r.FormValue("state"),
		Issuer:            r.FormValue("iss"),
		TargetWorkspaceID: r.FormValue("target_workspace_id"),
		PerAccountURL:     r.FormValue("per_account_url"),
		Host:              cb.getHost(),
	}

	nonce, err := landing.GenerateCSPNonce()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		cb.renderErrCh <- err
		return
	}
	var buf bytes.Buffer
	err = landing.Render(&buf, cb.tmpl, cb.landingData(nonce, res))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		cb.renderErrCh <- err
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", landing.CSPHeader(nonce))
	if res.Error != "" {
		w.WriteHeader(http.StatusBadRequest)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	_, _ = w.Write(buf.Bytes())
	// Flush before signaling feedbackCh so cb.Close() does not cut off the
	// buffered response body on immediate error returns.
	_ = http.NewResponseController(w).Flush()
	cb.feedbackCh <- res
}

func (cb *callbackServer) landingData(nonce string, res oauthResult) landing.Data {
	d := landing.Data{
		CSPNonce:         nonce,
		Error:            res.Error,
		ErrorDescription: res.ErrorDescription,
		Profile:          cb.profile,
		WorkspaceID:      cb.workspaceID,
		Card:             cb.card,
	}
	switch a := cb.arg.(type) {
	case WorkspaceOAuthArgument:
		d.WorkspaceHost = a.GetWorkspaceHost()
	case AccountOAuthArgument:
		d.AccountID = a.GetAccountId()
		d.AccountHost = a.GetAccountHost()
	case UnifiedOAuthArgument:
		d.AccountID = a.GetAccountId()
		d.AccountHost = a.GetHost()
	}
	return d
}

func (cb *callbackServer) getHost() string {
	switch a := cb.arg.(type) {
	case AccountOAuthArgument:
		return a.GetAccountHost()
	case WorkspaceOAuthArgument:
		return a.GetWorkspaceHost()
	case UnifiedOAuthArgument:
		return a.GetHost()
	default:
		return ""
	}
}

func (cb *callbackServer) awaitResult(authCodeURL string) (oauthResult, error) {
	err := cb.browser(authCodeURL)
	if err != nil {
		fmt.Printf("Please continue the authentication process in your browser:\n%s\n", authCodeURL)
	}
	select {
	case <-cb.ctx.Done():
		return oauthResult{}, cb.ctx.Err()
	case renderErr := <-cb.renderErrCh:
		return oauthResult{}, renderErr
	case res := <-cb.feedbackCh:
		if res.Error != "" {
			return oauthResult{}, fmt.Errorf("%s: %s", res.Error, res.ErrorDescription)
		}
		return res, nil
	}
}

// Handler opens up a browser waits for redirect to come back from the identity provider
func (cb *callbackServer) Handler(authCodeURL string) (string, string, error) {
	res, err := cb.awaitResult(authCodeURL)
	if err != nil {
		return "", "", err
	}
	return res.Code, res.State, nil
}
