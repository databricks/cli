package zerobus

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestTokenSourceCachesPerTable(t *testing.T) {
	mints := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mints++
		_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
	}))
	defer srv.Close()
	store := storage.NewMemoryStore()
	newSource := func(table string) *TokenSource {
		return &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: table, Creds: Credentials{ClientID: "id", ClientSecret: "s"}, Store: store, HTTPClient: srv.Client()}
	}
	ctx := t.Context()

	a := newSource("c.s.t")
	_, err := a.Token(ctx)
	require.NoError(t, err)
	assert.False(t, a.Cached)

	b := newSource("c.s.t")
	_, err = b.Token(ctx)
	require.NoError(t, err)
	assert.True(t, b.Cached)
	assert.Equal(t, 1, mints)

	c := newSource("c.s.other")
	_, err = c.Token(ctx)
	require.NoError(t, err)
	assert.False(t, c.Cached)
	assert.Equal(t, 2, mints)

	b.Invalidate(ctx, "c.s.t")
	_, err = b.Token(ctx)
	require.NoError(t, err)
	assert.False(t, b.Cached)
	assert.Equal(t, 3, mints)
	d := newSource("c.s.t")
	_, err = d.Token(ctx)
	require.NoError(t, err)
	assert.True(t, d.Cached)
	assert.Equal(t, 3, mints)
}

func TestTokenSourceSkipsNearlyExpiredToken(t *testing.T) {
	mints := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mints++
		_, _ = w.Write([]byte(`{"access_token":"fresh","expires_in":3600}`))
	}))
	defer srv.Close()
	store := storage.NewMemoryStore()
	s := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "id"}, Store: store, HTTPClient: srv.Client()}
	require.NoError(t, store.Put(s.cacheKey(), storage.Entry{Token: &oauth2.Token{AccessToken: "old", Expiry: time.Now().Add(time.Minute)}}))
	tok, err := s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "fresh", tok)
	assert.Equal(t, 1, mints)
}

func TestTokenSourceCacheKey(t *testing.T) {
	s := &TokenSource{Host: "https://ws.test/", WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "id"}}
	assert.Equal(t, "zerobus|https://ws.test|1|id|c.s.t", s.cacheKey())
	for _, other := range []*TokenSource{
		{Host: "https://other.test", WorkspaceID: "1", Table: "c.s.t", Creds: s.Creds},
		{Host: s.Host, WorkspaceID: "2", Table: "c.s.t", Creds: s.Creds},
		{Host: s.Host, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "other"}},
		{Host: s.Host, WorkspaceID: "1", Table: "c.s.other", Creds: s.Creds},
	} {
		assert.NotEqual(t, s.cacheKey(), other.cacheKey())
	}
}

func TestTokenSourceIgnoresUnusableExpiry(t *testing.T) {
	for _, expiry := range []string{``, `,"expires_in":"3600"`, `,"expires_in":null`, `,"expires_in":0`, `,"expires_in":-1`, `,"expires_in":1.5`, `,"expires_in":9223372036854775807`} {
		t.Run(expiry, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"access_token":"tok"` + expiry + `}`))
			}))
			defer srv.Close()
			store := storage.NewMemoryStore()
			s := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Store: store, HTTPClient: srv.Client()}
			tok, err := s.Token(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "tok", tok)
			_, err = store.Lookup(s.cacheKey())
			assert.ErrorIs(t, err, storage.ErrNotFound)
		})
	}
}

var errCache = errors.New("cache failure")

type failingCacheStore struct {
	storage.Store
	lookups int
	deletes int
}

func (s *failingCacheStore) Lookup(string) (storage.Entry, error) {
	s.lookups++
	return storage.Entry{}, errCache
}

func (s *failingCacheStore) Put(string, storage.Entry) error { return errCache }
func (s *failingCacheStore) Delete(string) error {
	s.deletes++
	return errCache
}

func TestTokenSourceCacheFailures(t *testing.T) {
	mints := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mints++
		_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
	}))
	defer srv.Close()
	store := &failingCacheStore{}
	s := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Store: store, HTTPClient: srv.Client()}
	_, err := s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, store.lookups)
	s.Invalidate(t.Context(), s.Table)
	assert.Equal(t, 0, store.deletes)
	_, err = s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, store.deletes)
	assert.Equal(t, 1, store.lookups)
	assert.Equal(t, 2, mints)
}
