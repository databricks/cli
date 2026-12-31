package u2m

import (
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth/landing"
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
		feedbackCh: make(chan oauthResult, 2),
		tmpl:       template.Must(template.New("page").Parse("")),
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

func newTestLandingCallbackServer(t *testing.T, tmpl *template.Template, arg OAuthArgument) *callbackServer {
	t.Helper()
	return &callbackServer{
		ctx:         t.Context(),
		browser:     func(string) error { return nil },
		arg:         arg,
		feedbackCh:  make(chan oauthResult, 1),
		tmpl:        tmpl,
		profile:     "dev",
		workspaceID: "987654",
		card: &landing.Card{
			Title: "Test tip",
			Command: landing.Command{
				Text: "databricks bundle init",
			},
		},
	}
}

func TestCallbackServer_LandingPageHeadersAndFavicon(t *testing.T) {
	tmpl, err := landing.ParseTemplate()
	require.NoError(t, err)
	unifiedArg, err := NewBasicUnifiedOAuthArgument("https://unified.databricks.test", "acct-1")
	require.NoError(t, err)

	t.Run("ignores favicon requests without signaling feedbackCh", func(t *testing.T) {
		cb := newTestLandingCallbackServer(t, tmpl, unifiedArg)
		rec := httptest.NewRecorder()
		cb.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
		assert.Equal(t, http.StatusNotFound, rec.Code)
		select {
		case res := <-cb.feedbackCh:
			t.Fatalf("unexpected feedbackCh signal: %+v", res)
		default:
		}
	})

	t.Run("sets matching style and script CSP nonces and renders unified host", func(t *testing.T) {
		cb := newTestLandingCallbackServer(t, tmpl, unifiedArg)
		rec := httptest.NewRecorder()
		cb.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?code=abc&state=xyz", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
		assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		assert.Equal(t, strconv.Itoa(rec.Body.Len()), rec.Header().Get("Content-Length"))

		csp := rec.Header().Get("Content-Security-Policy")
		assert.NotContains(t, csp, "unsafe-inline")
		m := regexp.MustCompile(`style-src 'nonce-([^']+)'; script-src 'nonce-([^']+)'`).FindStringSubmatch(csp)
		require.Len(t, m, 3)
		require.NotEmpty(t, m[1])
		assert.Equal(t, m[1], m[2])
		assert.Contains(t, rec.Body.String(), `<style nonce="`+m[1]+`">`)
		assert.Contains(t, rec.Body.String(), `<script nonce="`+m[1]+`">`)
		assert.Contains(t, rec.Body.String(), `<dt class="identity-label">Workspace</dt>`)
		assert.Contains(t, rec.Body.String(), `href="https://unified.databricks.test/?w=987654"`)
		assert.Contains(t, rec.Body.String(), `<dt class="identity-label">Account ID</dt>`)
		assert.Contains(t, rec.Body.String(), "acct-1")

		select {
		case res := <-cb.feedbackCh:
			assert.Equal(t, "abc", res.Code)
			assert.Equal(t, "https://unified.databricks.test", res.Host)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for feedbackCh")
		}
	})

	t.Run("error callback returns 400 with security headers, escaped description, and no card", func(t *testing.T) {
		cb := newTestLandingCallbackServer(t, tmpl, unifiedArg)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/?error=access_denied&error_description=%3Cscript%3Ealert(1)%3C/script%3E", nil)
		cb.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
		assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		assert.Contains(t, rec.Body.String(), "Access denied")
		assert.Contains(t, rec.Body.String(), "&lt;script&gt;alert(1)&lt;/script&gt;")
		assert.NotContains(t, rec.Body.String(), `<aside class="tip-band"`)

		select {
		case res := <-cb.feedbackCh:
			assert.Equal(t, "access_denied", res.Error)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for feedbackCh")
		}
	})

	t.Run("classic account arg ignores workspaceID and links to account host", func(t *testing.T) {
		acctArg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "acct-1")
		require.NoError(t, err)
		cb := newTestLandingCallbackServer(t, tmpl, acctArg)
		rec := httptest.NewRecorder()
		cb.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?code=abc&state=xyz", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `<dt class="identity-label">Account</dt>`)
		assert.Contains(t, rec.Body.String(), `href="https://accounts.cloud.databricks.test"`)
		assert.NotContains(t, rec.Body.String(), "?w=")
	})

	t.Run("template error or nil template falls back to plain text and still delivers OAuth callback", func(t *testing.T) {
		for _, badTmpl := range []*template.Template{
			template.Must(template.New("broken").Parse("{{.NonExistentField}}")),
			nil,
		} {
			cb := newTestLandingCallbackServer(t, badTmpl, unifiedArg)
			rec := httptest.NewRecorder()
			cb.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?code=abc&state=xyz", nil))
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.Contains(t, rec.Body.String(), "Authenticated.")
			select {
			case res := <-cb.feedbackCh:
				assert.Equal(t, "abc", res.Code)
				assert.Equal(t, "xyz", res.State)
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for feedbackCh")
			}
		}
	})
}
