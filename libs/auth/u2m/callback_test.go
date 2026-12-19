package u2m

import (
	"context"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/geniecode"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/databricks-sdk-go/httpclient/fixtures"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestCallbackServer_AwaitResultBindsIssuerToResult(t *testing.T) {
	browserOpened := make(chan string, 1)
	cb := &callbackServer{
		ctx: t.Context(),
		browser: func(redirect string) error {
			browserOpened <- redirect
			return nil
		},
		renderErrCh: make(chan error),
		feedbackCh:  make(chan oauthResult, 2),
		tmpl:        template.Must(template.New("page").Parse("")),
	}

	const authCodeURL = "https://login.databricks.test/?destination_url=%2Foidc%2Fv1%2Fauthorize"
	legitimate := struct {
		code   string
		state  string
		issuer string
	}{
		code:   "legit-code",
		state:  "legit-state",
		issuer: "https://adb-123.azuredatabricks.test/oidc",
	}

	serveCallback := func(code, state, issuer string) {
		callbackURL := fmt.Sprintf("/?code=%s&state=%s&iss=%s",
			url.QueryEscape(code), url.QueryEscape(state), url.QueryEscape(issuer))
		req := httptest.NewRequest(http.MethodGet, callbackURL, nil)
		rec := httptest.NewRecorder()
		cb.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("ServeHTTP status = %d, want %d", rec.Code, http.StatusOK)
		}
	}

	// Queue two callbacks with different code/state/iss; the handler must
	// return the values from the first result and not interleave.
	serveCallback(legitimate.code, legitimate.state, legitimate.issuer)
	serveCallback("second-code", "second-state", "https://other.example/oidc")

	res, err := cb.awaitResult(authCodeURL)
	if err != nil {
		t.Fatalf("awaitResult(): %v", err)
	}
	code, state, issuer := res.Code, res.State, res.Issuer
	if code != legitimate.code {
		t.Errorf("code = %q, want %q", code, legitimate.code)
	}
	if state != legitimate.state {
		t.Errorf("state = %q, want %q", state, legitimate.state)
	}
	if issuer != legitimate.issuer {
		t.Errorf("issuer = %q, want %q", issuer, legitimate.issuer)
	}

	select {
	case got := <-browserOpened:
		if got != authCodeURL {
			t.Errorf("browser opened %q, want %q", got, authCodeURL)
		}
	default:
		t.Fatal("browser was not opened")
	}
}

func TestCallbackServer_ExtractsIssuer(t *testing.T) {
	ctx := t.Context()

	browserOpened := make(chan string)
	browser := func(redirect string) error {
		browserOpened <- redirect
		return nil
	}
	tokenCache := &tokenStoreMock{
		store: func(key string, tok *oauth2.Token) error {
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}

	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(tokenCache),
		WithBrowser(browser),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `access_token=__ACCESS__&refresh_token=__REFRESH__`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	// Start a listener so we can create the callback server.
	err = p.startListener(ctx)
	if err != nil {
		t.Fatalf("startListener(): %v", err)
	}

	cb, err := p.newCallbackServer()
	if err != nil {
		t.Fatalf("newCallbackServer(): %v", err)
	}
	defer cb.Close()

	// Fire a callback with iss parameter.
	issuerURL := "https://adb-123.azuredatabricks.test/oidc"
	resp, err := http.Get(fmt.Sprintf("http://%s?code=xxx&state=yyy&iss=%s", p.redirectAddr, issuerURL))
	if err != nil {
		t.Fatalf("http.Get(): %v", err)
	}
	defer resp.Body.Close()

	res := <-cb.feedbackCh
	if got := res.Issuer; got != issuerURL {
		t.Fatalf("result Issuer: want %q, got %q", issuerURL, got)
	}
}

func TestCallbackServer_NoIssuer(t *testing.T) {
	ctx := t.Context()

	tokenCache := &tokenStoreMock{
		store: func(key string, tok *oauth2.Token) error {
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}

	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(tokenCache),
		WithBrowser(func(string) error { return nil }),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	err = p.startListener(ctx)
	if err != nil {
		t.Fatalf("startListener(): %v", err)
	}

	cb, err := p.newCallbackServer()
	if err != nil {
		t.Fatalf("newCallbackServer(): %v", err)
	}
	defer cb.Close()

	// Fire a callback without iss parameter.
	resp, err := http.Get(fmt.Sprintf("http://%s?code=xxx&state=yyy", p.redirectAddr))
	if err != nil {
		t.Fatalf("http.Get(): %v", err)
	}
	defer resp.Body.Close()

	res := <-cb.feedbackCh
	if got := res.Issuer; got != "" {
		t.Fatalf("result Issuer: want %q, got %q", "", got)
	}
}

func TestCallbackServer_IssuerWithAccountPath(t *testing.T) {
	ctx := t.Context()

	tokenCache := &tokenStoreMock{
		store: func(key string, tok *oauth2.Token) error {
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}

	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(tokenCache),
		WithBrowser(func(string) error { return nil }),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	err = p.startListener(ctx)
	if err != nil {
		t.Fatalf("startListener(): %v", err)
	}

	cb, err := p.newCallbackServer()
	if err != nil {
		t.Fatalf("newCallbackServer(): %v", err)
	}
	defer cb.Close()

	// Fire a callback with iss containing an account path.
	issuerURL := "https://nike.databricks.test/oidc/accounts/abc-123-def"
	resp, err := http.Get(fmt.Sprintf("http://%s?code=xxx&state=yyy&iss=%s", p.redirectAddr, issuerURL))
	if err != nil {
		t.Fatalf("http.Get(): %v", err)
	}
	defer resp.Body.Close()

	res := <-cb.feedbackCh
	if got := res.Issuer; got != issuerURL {
		t.Fatalf("result Issuer: want %q, got %q", issuerURL, got)
	}
}

// serveCallbackPage sends one redirect with the given query to a real callback
// server. It returns the page it rendered and whether it called the
// WithGenieCodeInstallCardShown function.
func serveCallbackPage(t *testing.T, ctx context.Context, query string) (int, string, bool) {
	t.Helper()
	arg, err := NewBasicWorkspaceOAuthArgument("https://myworkspace.cloud.databricks.test")
	require.NoError(t, err)
	shown := make(chan struct{}, 1)
	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(&tokenStoreMock{}),
		WithBrowser(func(string) error { return nil }),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
		WithGenieCodeInstallCardShown(func() { shown <- struct{}{} }),
	)
	require.NoError(t, err)
	defer p.Close()
	require.NoError(t, p.startListener(ctx))
	cb, err := p.newCallbackServer()
	require.NoError(t, err)
	defer cb.Close()

	// ServeHTTP doesn't return until the result is read.
	go func() { <-cb.feedbackCh }()
	resp, err := http.Get(fmt.Sprintf("http://%s?%s", p.redirectAddr, query))
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	// The handler calls the function before it returns, so before the body ends.
	select {
	case <-shown:
		return resp.StatusCode, string(body), true
	default:
		return resp.StatusCode, string(body), false
	}
}

// defaultInstallTab returns the ID of the install tab the page selects on this
// OS, and of the other tab.
func defaultInstallTab() (selected, other string) {
	if runtime.GOOS == "windows" {
		return "windows", "unix"
	}
	return "unix", "windows"
}

func TestCallbackServer_GenieCodeCard(t *testing.T) {
	const (
		success = "code=xxx&state=yyy"
		failure = "error=access_denied&error_description=The+user+denied+access"
		heading = "Try Genie Code CLI"
		ready   = "Genie Code CLI is ready."
	)
	selected, other := defaultInstallTab()
	// The page HTML-escapes the quotes in the Windows command.
	unix := template.HTMLEscapeString(geniecode.InstallCommandUnix)
	windows := template.HTMLEscapeString(geniecode.InstallCommandWindows)
	for _, tc := range []struct {
		name       string
		query      string
		installed  bool
		disabled   bool
		wantStatus int
		want       []string
		notWant    []string
		// wantReported is whether the server reported the install card.
		wantReported bool
	}{
		{
			name:       "suggests installing Genie Code CLI with a tab per OS",
			query:      success,
			wantStatus: http.StatusOK,
			want: []string{
				heading,
				`>macOS / Linux</button>`,
				`>Windows</button>`,
				unix,
				windows,
				geniecode.DocsURL,
				// The tab for the OS the CLI runs on is selected, and the other tab's command is hidden.
				fmt.Sprintf(`aria-controls="genie-code-install-%s" aria-selected="true"`, selected),
				fmt.Sprintf(`aria-controls="genie-code-install-%s" aria-selected="false"`, other),
				fmt.Sprintf(`id="genie-code-install-%s" aria-labelledby="genie-code-tab-%s">`, selected, selected),
				fmt.Sprintf(`id="genie-code-install-%s" aria-labelledby="genie-code-tab-%s" hidden>`, other, other),
			},
			notWant:      []string{ready},
			wantReported: true,
		},
		{
			name:       "says Genie Code CLI is ready when it is installed",
			query:      success,
			installed:  true,
			wantStatus: http.StatusOK,
			want:       []string{ready},
			notWant:    []string{heading, unix, windows},
		},
		{
			name:       "stays silent when agent features are disabled",
			query:      success,
			disabled:   true,
			wantStatus: http.StatusOK,
			want:       []string{"Authenticated"},
			notWant:    []string{"Genie Code CLI"},
		},
		{
			name:       "never shows on the error page",
			query:      failure,
			wantStatus: http.StatusBadRequest,
			want:       []string{"The user denied access"},
			notWant:    []string{"Genie Code CLI"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir()
			if tc.installed {
				genie := filepath.Join(path, geniecode.Binary)
				if runtime.GOOS == "windows" {
					genie += ".exe"
				}
				require.NoError(t, os.WriteFile(genie, []byte("#!/bin/sh\n"), 0o755))
			}
			t.Setenv("PATH", path)

			// Set either way so the runner's own environment can't flip the case.
			ctx := env.Set(t.Context(), skills.AgentFeaturesDisabledEnv, strconv.FormatBool(tc.disabled))
			status, page, reported := serveCallbackPage(t, ctx, tc.query)

			assert.Equal(t, tc.wantStatus, status)
			for _, s := range tc.want {
				assert.Contains(t, page, s)
			}
			for _, s := range tc.notWant {
				assert.NotContains(t, page, s)
			}
			assert.Equal(t, tc.wantReported, reported)
		})
	}
}

func TestNewGenieCodeCard_SelectsTheInstallTabOfThisOS(t *testing.T) {
	card := newGenieCodeCard(env.Set(t.Context(), skills.AgentFeaturesDisabledEnv, "false"))
	require.NotNil(t, card)
	var selected []string
	for _, tab := range card.InstallTabs {
		if tab.Selected {
			selected = append(selected, tab.Command)
		}
	}
	assert.Equal(t, []string{geniecode.InstallCommand()}, selected)
}
