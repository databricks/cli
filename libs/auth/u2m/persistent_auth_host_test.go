package u2m

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/databricks-sdk-go/httpclient/fixtures"
	"golang.org/x/oauth2"
)

// The store key is the profile name, which two config files can point at two
// hosts. A token the store holds for another host must not be returned.
func TestToken_RejectsTokenIssuedForAnotherHost(t *testing.T) {
	store := storage.NewMemoryStore()
	valid := &oauth2.Token{AccessToken: "token-for-b", Expiry: time.Now().Add(time.Hour)}
	if err := store.Put("dev", storage.Entry{Token: valid, Host: "https://b.test"}); err != nil {
		t.Fatal(err)
	}
	arg, err := NewProfileWorkspaceOAuthArgument("https://a.test", "dev")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPersistentAuth(t.Context(), WithTokenStore(store), WithOAuthArgument(arg))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	_, err = p.Token()
	mismatch, ok := errors.AsType[*TokenHostMismatchError](err)
	if !ok {
		t.Fatalf("Token(): want *TokenHostMismatchError, got %v", err)
	}
	if mismatch.Key != "dev" || mismatch.StoredHost != "https://b.test" || mismatch.Host != "https://a.test" {
		t.Errorf("Token(): unexpected error fields: %+v", mismatch)
	}
	if _, err := p.ForceRefreshToken(); !isHostMismatch(err) {
		t.Errorf("ForceRefreshToken(): want *TokenHostMismatchError, got %v", err)
	}
}

func isHostMismatch(err error) bool {
	_, ok := errors.AsType[*TokenHostMismatchError](err)
	return ok
}

// jwtWithIssuer builds an unsigned JWT whose payload has the given issuer.
func jwtWithIssuer(iss string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"` + iss + `"}`))
	return header + "." + payload + ".sig"
}

// An entry records the host the token was issued for; an entry written before
// that, with no host, is accepted only when the token's issuer names the host.
func TestToken_HostOfEntryOrIssuer(t *testing.T) {
	for name, tc := range map[string]struct {
		stored string
		token  string
		host   string
		id     string
		accept bool
	}{
		"same host": {
			stored: "https://a.test",
			token:  "opaque",
			host:   "https://a.test",
			accept: true,
		},
		"host differs in case and default port": {
			stored: "https://A.test:443/",
			token:  "opaque",
			host:   "https://a.test",
			accept: true,
		},
		"host starting with oidc": {
			stored: "https://oidc-sso.test",
			token:  "opaque",
			host:   "https://oidc.test",
		},
		"account host with its part": {
			stored: "https://accounts.test/oidc/accounts/xyz",
			token:  "opaque",
			host:   "https://accounts.test",
			id:     "xyz",
			accept: true,
		},
		"account host without its part": {
			stored: "https://accounts.test",
			token:  "opaque",
			host:   "https://accounts.test",
			id:     "xyz",
			accept: true,
		},
		"another account on the same host": {
			stored: "https://accounts.test/oidc/accounts/abc",
			token:  "opaque",
			host:   "https://accounts.test",
			id:     "xyz",
		},
		"legacy, issuer is the host": {
			token:  jwtWithIssuer("https://a.test/oidc"),
			host:   "https://a.test",
			accept: true,
		},
		"legacy, issuer is the account": {
			token:  jwtWithIssuer("https://accounts.test/oidc/accounts/xyz"),
			host:   "https://accounts.test",
			id:     "xyz",
			accept: true,
		},
		"legacy, issuer is another account": {
			token: jwtWithIssuer("https://accounts.test/oidc/accounts/abc"),
			host:  "https://accounts.test",
			id:    "xyz",
		},
		"legacy, issuer is another host": {
			token: jwtWithIssuer("https://b.test/oidc"),
			host:  "https://a.test",
		},
		"legacy, opaque token": {
			token: "opaque",
			host:  "https://a.test",
		},
		"legacy, JWT without issuer": {
			token: jwtWithIssuer(""),
			host:  "https://a.test",
		},
		"recorded host wins over issuer": {
			stored: "https://b.test",
			token:  jwtWithIssuer("https://a.test/oidc"),
			host:   "https://a.test",
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := storage.NewMemoryStore()
			valid := &oauth2.Token{AccessToken: tc.token, Expiry: time.Now().Add(time.Hour)}
			if err := store.Put("dev", storage.Entry{Token: valid, Host: tc.stored}); err != nil {
				t.Fatal(err)
			}
			var arg OAuthArgument
			var err error
			if tc.id != "" {
				arg, err = NewProfileAccountOAuthArgument(tc.host, tc.id, "dev")
			} else {
				arg, err = NewProfileWorkspaceOAuthArgument(tc.host, "dev")
			}
			if err != nil {
				t.Fatal(err)
			}
			p, err := NewPersistentAuth(t.Context(), WithTokenStore(store), WithOAuthArgument(arg))
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			tok, err := p.Token()
			switch {
			case tc.accept && (err != nil || tok.AccessToken != tc.token):
				t.Fatalf("Token(): want the stored token, got %v, %v", tok, err)
			case !tc.accept && !isHostMismatch(err):
				t.Fatalf("Token(): want *TokenHostMismatchError, got %v", err)
			}
		})
	}
}

// A refresh records the host, so an entry a previous CLI version wrote without
// one is bound to its host on the next refresh.
func TestToken_RefreshRecordsHost(t *testing.T) {
	store := storage.NewMemoryStore()
	expired := &oauth2.Token{AccessToken: jwtWithIssuer("https://a.test/oidc"), RefreshToken: "cde", Expiry: time.Now().Add(-time.Minute)}
	if err := store.Put("dev", storage.Entry{Token: expired}); err != nil {
		t.Fatal(err)
	}
	arg, err := NewProfileWorkspaceOAuthArgument("https://a.test", "dev")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPersistentAuth(t.Context(),
		WithTokenStore(store),
		WithOAuthArgument(arg),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{{
			Method:          "POST",
			Resource:        "/oidc/v1/token",
			ExpectedRequest: url.Values{"client_id": {"databricks-cli"}, "grant_type": {"refresh_token"}, "refresh_token": {"cde"}},
			Response:        `access_token=refreshed&refresh_token=def`,
			ResponseHeaders: map[string][]string{"Content-Type": {"application/x-www-form-urlencoded"}},
		}}}),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tok, err := p.Token()
	if err != nil || tok.AccessToken != "refreshed" {
		t.Fatalf("Token(): want the refreshed token, got %v, %v", tok, err)
	}
	e, err := store.Lookup("dev")
	if err != nil || e.Host != "https://a.test" {
		t.Fatalf("Lookup(): want host https://a.test recorded, got %q, %v", e.Host, err)
	}
}

// failingPutStore fails every Put and answers every Lookup with entry, like a
// store another process replaced between the refresh and the failed write.
type failingPutStore struct {
	entry storage.Entry
}

func (s failingPutStore) Put(string, storage.Entry) error      { return errors.New("write failed") }
func (s failingPutStore) Lookup(string) (storage.Entry, error) { return s.entry, nil }
func (s failingPutStore) Delete(string) error                  { return nil }

// After a refresh whose cache write failed, the recovery read must not accept
// a token another host's login stored under the same key in the meantime.
func TestToken_RecoveryReadRejectsTokenIssuedForAnotherHost(t *testing.T) {
	fresh := &oauth2.Token{AccessToken: "token-for-b", RefreshToken: "b", Expiry: time.Now().Add(2 * time.Hour)}
	store := failingPutStore{entry: storage.Entry{Token: fresh, Host: "https://b.test"}}
	arg, err := NewProfileWorkspaceOAuthArgument("https://a.test", "dev")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPersistentAuth(t.Context(),
		WithTokenStore(store),
		WithOAuthArgument(arg),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{{
			Method:          "POST",
			Resource:        "/oidc/v1/token",
			Response:        `access_token=refreshed&refresh_token=def&expires_in=3600`,
			ResponseHeaders: map[string][]string{"Content-Type": {"application/x-www-form-urlencoded"}},
		}}}),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	expired := &oauth2.Token{AccessToken: "expired", RefreshToken: "cde", Expiry: time.Now().Add(-time.Minute)}
	_, err = p.refresh(expired)
	if err == nil || !strings.Contains(err.Error(), "cache update: write failed") {
		t.Fatalf("refresh(): want the cache update error, got %v", err)
	}
}
