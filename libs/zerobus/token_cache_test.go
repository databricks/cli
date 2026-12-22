package zerobus

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestTokenSourceCachesPerTable(t *testing.T) {
	srv, mints := newMintServer(t, okMint)
	store := storage.NewMemoryStore()
	ctx := t.Context()

	a := newCacheSource(srv, store)
	tok, err := a.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok1", tok)

	b := newCacheSource(srv, store)
	tok, err = b.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok1", tok)
	assert.Equal(t, 1, *mints)

	c := newCacheSource(srv, store)
	c.Table = "c.s.other"
	_, err = c.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, *mints)

	b.Invalidate(ctx, "c.s.t")
	tok, err = b.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok3", tok)
	assert.Equal(t, 3, *mints)
	d := newCacheSource(srv, store)
	tok, err = d.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok3", tok)
	assert.Equal(t, 3, *mints)
}

// newMintServer serves token requests. Request n gets status(n) and access token "tok<n>". It returns the server and the request count.
func newMintServer(t *testing.T, status func(n int) int) (*httptest.Server, *int) {
	t.Helper()
	mints := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mints++
		w.WriteHeader(status(mints))
		_, _ = fmt.Fprintf(w, `{"access_token":"tok%d","expires_in":3600}`, mints)
	}))
	t.Cleanup(srv.Close)
	return srv, &mints
}

// okMint answers every token request with 200 OK.
func okMint(int) int { return http.StatusOK }

// newCacheSource returns a TokenSource for table c.s.t that mints at srv and caches in store.
func newCacheSource(srv *httptest.Server, store storage.Store) *TokenSource {
	return &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "id", ClientSecret: "s"}, Store: store, HTTPClient: srv.Client()}
}

func TestTokenSourceReusesOnlyLongLivedToken(t *testing.T) {
	for name, tc := range map[string]struct {
		token  *oauth2.Token
		cached bool
	}{
		"six minutes left is reused": {
			token:  &oauth2.Token{AccessToken: "stored", Expiry: time.Now().Add(6 * time.Minute)},
			cached: true,
		},
		"five minutes less a second is minted": {
			token: &oauth2.Token{AccessToken: "stored", Expiry: time.Now().Add(5*time.Minute - time.Second)},
		},
		"expired token is minted": {
			token: &oauth2.Token{AccessToken: "stored", Expiry: time.Now().Add(-time.Minute)},
		},
		"zero expiry is minted": {
			token: &oauth2.Token{AccessToken: "stored"},
		},
		"empty access token is minted": {
			token: &oauth2.Token{Expiry: time.Now().Add(time.Hour)},
		},
		"nil token is minted": {},
	} {
		t.Run(name, func(t *testing.T) {
			srv, mints := newMintServer(t, okMint)
			store := storage.NewMemoryStore()
			s := newCacheSource(srv, store)
			require.NoError(t, store.Put(s.cacheKey(), storage.Entry{Token: tc.token}))
			tok, err := s.Token(t.Context())
			require.NoError(t, err)
			if tc.cached {
				assert.Equal(t, "stored", tok)
				assert.Equal(t, 0, *mints)
				return
			}
			assert.Equal(t, "tok1", tok)
			assert.Equal(t, 1, *mints)
		})
	}
}

func TestTokenSourceStoresMintedToken(t *testing.T) {
	for _, seconds := range []int{600, 3600, 7200} {
		t.Run(strconv.Itoa(seconds), func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				_, _ = fmt.Fprintf(w, `{"access_token":"tok1","expires_in":%d}`, seconds)
			}))
			defer srv.Close()
			store := storage.NewMemoryStore()
			s := newCacheSource(srv, store)
			before := time.Now()
			_, err := s.Token(t.Context())
			require.NoError(t, err)
			e, err := store.Lookup(s.cacheKey())
			require.NoError(t, err)
			assert.Equal(t, "tok1", e.Token.AccessToken)
			assert.Equal(t, "Bearer", e.Token.TokenType)
			assert.WithinDuration(t, before.Add(time.Duration(seconds)*time.Second), e.Token.Expiry, 5*time.Second)
			assert.Equal(t, 1, calls)
		})
	}
}

func TestTokenSourceKeepsStaleEntryOnFailedMint(t *testing.T) {
	srv, mints := newMintServer(t, func(int) int { return http.StatusUnauthorized })
	store := storage.NewMemoryStore()
	s := newCacheSource(srv, store)
	require.NoError(t, store.Put(s.cacheKey(), storage.Entry{Token: &oauth2.Token{AccessToken: "stale", Expiry: time.Now().Add(time.Minute)}}))
	tok, err := s.Token(t.Context())
	_, ok := errors.AsType[*TokenError](err)
	require.True(t, ok, "%v", err)
	assert.Empty(t, tok)
	assert.Equal(t, 1, *mints)
	e, err := store.Lookup(s.cacheKey())
	require.NoError(t, err)
	assert.Equal(t, "stale", e.Token.AccessToken)
}

func TestTokenSourceDeletesExpiredEntry(t *testing.T) {
	srv, _ := newMintServer(t, func(int) int { return http.StatusUnauthorized })
	store := storage.NewMemoryStore()
	s := newCacheSource(srv, store)
	old := storage.Entry{Token: &oauth2.Token{AccessToken: "expired", Expiry: time.Now().Add(-time.Minute)}}
	require.NoError(t, store.Put(s.cacheKey(), old))
	require.NoError(t, store.Put("login", old))
	other := newCacheSource(srv, store)
	other.Table = "c.s.other"
	require.NoError(t, store.Put(other.cacheKey(), old))
	_, err := s.Token(t.Context())
	require.Error(t, err)
	_, err = store.Lookup(s.cacheKey())
	assert.ErrorIs(t, err, storage.ErrNotFound)
	_, err = store.Lookup("login")
	assert.NoError(t, err)
	_, err = store.Lookup(other.cacheKey())
	assert.NoError(t, err)
}

func TestTokenSourceCacheKey(t *testing.T) {
	s := &TokenSource{Host: "https://ws.test/", WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "id"}}
	assert.Equal(t, "zerobus|v1|https://ws.test|1|id|c.s.t", s.cacheKey())

	srv, mints := newMintServer(t, okMint)
	other, otherMints := newMintServer(t, okMint)
	store := storage.NewMemoryStore()
	seed := newCacheSource(srv, store)
	_, err := seed.Token(t.Context())
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		mutate func(*TokenSource)
		cached bool
	}{
		"trailing slash on the host is the same entry": {
			mutate: func(s *TokenSource) { s.Host += "/" },
			cached: true,
		},
		"other host": {
			mutate: func(s *TokenSource) { s.Host = other.URL },
		},
		"other workspace": {
			mutate: func(s *TokenSource) { s.WorkspaceID = "2" },
		},
		"other client ID": {
			mutate: func(s *TokenSource) { s.Creds.ClientID = "other" },
		},
		"other table": {
			mutate: func(s *TokenSource) { s.Table = "c.s.other" },
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCacheSource(srv, store)
			tc.mutate(b)
			before := *mints + *otherMints
			token, err := b.Token(t.Context())
			require.NoError(t, err)
			entry, err := store.Lookup(b.cacheKey())
			require.NoError(t, err)
			assert.Equal(t, token, entry.Token.AccessToken)
			if tc.cached {
				assert.Equal(t, before, *mints+*otherMints)
			} else {
				assert.Equal(t, before+1, *mints+*otherMints)
			}
		})
	}
	// The seed and the workspace, client ID and table rows mint at srv; the trailing slash row and the other host row do not.
	assert.Equal(t, 4, *mints)
}

func TestTokenSourceInvalidateKeepsOtherTables(t *testing.T) {
	srv, mints := newMintServer(t, okMint)
	store := storage.NewMemoryStore()
	a := newCacheSource(srv, store)
	other := newCacheSource(srv, store)
	other.Table = "c.s.other"
	ctx := t.Context()
	_, err := a.Token(ctx)
	require.NoError(t, err)
	_, err = other.Token(ctx)
	require.NoError(t, err)

	a.Invalidate(ctx, "c.s.t")
	_, err = a.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, *mints)

	reader := newCacheSource(srv, store)
	reader.Table = "c.s.other"
	_, err = reader.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, *mints)
}

func TestTokenSourceIgnoresUnusableExpiry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expiry string
	}{
		{
			name: "missing expires_in",
		},
		{
			name:   "string 3600 not cached",
			expiry: `,"expires_in":"3600"`,
		},
		{
			name:   "null",
			expiry: `,"expires_in":null`,
		},
		{
			name:   "zero",
			expiry: `,"expires_in":0`,
		},
		{
			name:   "negative",
			expiry: `,"expires_in":-1`,
		},
		{
			name:   "five minutes",
			expiry: `,"expires_in":300`,
		},
		{
			name:   "duration overflow",
			expiry: `,"expires_in":9223372037`,
		},
		{
			name:   "fraction",
			expiry: `,"expires_in":1.5`,
		},
		{
			name:   "bool",
			expiry: `,"expires_in":true`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"access_token":"tok"` + tc.expiry + `}`))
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

// errCache is the error countingStore returns for a failing call.
var errCache = errors.New("cache failure")

// countingStore counts the store calls and fails them on request. It keeps the entries in an inner MemoryStore.
// With timeout set, a failing call returns a keyring timeout instead of errCache.
type countingStore struct {
	storage.Store
	lookups, puts, deletes          int
	failLookup, failPut, failDelete bool
	timeout                         bool
}

// failure returns the error of a failing call.
func (s *countingStore) failure() error {
	if s.timeout {
		return &storage.TimeoutError{Op: "get"}
	}
	return errCache
}

// newCountingStore returns a countingStore with an empty MemoryStore.
func newCountingStore() *countingStore {
	return &countingStore{Store: storage.NewMemoryStore()}
}

func (s *countingStore) Lookup(key string) (storage.Entry, error) {
	s.lookups++
	if s.failLookup {
		return storage.Entry{}, s.failure()
	}
	return s.Store.Lookup(key)
}

func (s *countingStore) Put(key string, e storage.Entry) error {
	s.puts++
	if s.failPut {
		return s.failure()
	}
	return s.Store.Put(key, e)
}

func (s *countingStore) Delete(key string) error {
	s.deletes++
	if s.failDelete {
		return s.failure()
	}
	return s.Store.Delete(key)
}

func TestTokenSourceReportsCacheErrors(t *testing.T) {
	srv, _ := newMintServer(t, okMint)
	store := newCountingStore()
	store.failLookup = true
	store.failPut = true
	s := newCacheSource(srv, store)
	var reported []error
	s.CacheError = func(_ context.Context, err error) { reported = append(reported, err) }
	_, err := s.Token(t.Context())
	require.NoError(t, err)
	require.Len(t, reported, 2)
	assert.ErrorIs(t, reported[0], errCache)
	assert.ErrorIs(t, reported[1], errCache)
	store.failDelete = true
	s.Invalidate(t.Context(), "c.s.t")
	s.deleteRejected(t.Context())
	require.Len(t, reported, 3)
	assert.ErrorIs(t, reported[2], errCache)
}

func TestTokenSourceSkipsStoreAfterTimeout(t *testing.T) {
	srv, mints := newMintServer(t, okMint)
	store := newCountingStore()
	store.failLookup = true
	store.timeout = true
	s := newCacheSource(srv, store)
	var reported []error
	s.CacheError = func(_ context.Context, err error) { reported = append(reported, err) }

	tok, err := s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "tok1", tok)
	require.Len(t, reported, 1)
	_, ok := errors.AsType[*storage.TimeoutError](reported[0])
	assert.True(t, ok)
	assert.Equal(t, 0, store.puts, "the mint after a timeout is not cached")

	// The rejected token is not deleted and the next mint is not cached.
	store.failDelete = true
	s.Invalidate(t.Context(), "c.s.t")
	tok, err = s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "tok2", tok)
	assert.Equal(t, 2, *mints)
	assert.Equal(t, 1, store.lookups)
	assert.Equal(t, 0, store.puts)
	assert.Equal(t, 0, store.deletes)
	assert.Len(t, reported, 1)
}

func TestTokenSourceStoreCallsAndErrors(t *testing.T) {
	t.Run("lookup error mints", func(t *testing.T) {
		srv, mints := newMintServer(t, okMint)
		store := newCountingStore()
		store.failLookup = true
		s := newCacheSource(srv, store)
		tok, err := s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok1", tok)
		assert.Equal(t, 1, store.lookups)
		assert.Equal(t, 1, *mints)
	})

	t.Run("put error keeps the token uncached", func(t *testing.T) {
		srv, _ := newMintServer(t, okMint)
		store := newCountingStore()
		store.failPut = true
		s := newCacheSource(srv, store)
		tok, err := s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok1", tok)
		assert.Equal(t, 1, store.puts)
		_, err = store.Store.Lookup(s.cacheKey())
		assert.ErrorIs(t, err, storage.ErrNotFound)
	})

	t.Run("invalidate makes no store call", func(t *testing.T) {
		srv, _ := newMintServer(t, okMint)
		store := newCountingStore()
		s := newCacheSource(srv, store)
		_, err := s.Token(t.Context())
		require.NoError(t, err)
		calls := store.lookups + store.puts + store.deletes
		s.Invalidate(t.Context(), "c.s.t")
		assert.Equal(t, calls, store.lookups+store.puts+store.deletes)
	})

	t.Run("invalidate then token deletes the entry and mints", func(t *testing.T) {
		srv, mints := newMintServer(t, okMint)
		store := newCountingStore()
		s := newCacheSource(srv, store)
		_, err := s.Token(t.Context())
		require.NoError(t, err)
		lookups := store.lookups
		s.Invalidate(t.Context(), "c.s.t")
		tok, err := s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok2", tok)
		assert.Equal(t, 1, store.deletes)
		assert.Equal(t, lookups, store.lookups)
		assert.Equal(t, 2, *mints)
		e, err := store.Store.Lookup(s.cacheKey())
		require.NoError(t, err)
		assert.Equal(t, "tok2", e.Token.AccessToken)
	})

	t.Run("failed delete still mints a new token", func(t *testing.T) {
		srv, _ := newMintServer(t, okMint)
		store := newCountingStore()
		s := newCacheSource(srv, store)
		_, err := s.Token(t.Context())
		require.NoError(t, err)
		lookups := store.lookups
		store.failDelete = true
		s.Invalidate(t.Context(), "c.s.t")
		tok, err := s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok2", tok)
		assert.Equal(t, 1, store.deletes)
		assert.Equal(t, lookups, store.lookups)
		entry, err := store.Store.Lookup(s.cacheKey())
		require.NoError(t, err)
		assert.Equal(t, "tok1", entry.Token.AccessToken)
		store.failDelete = false
		tok, err = s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok2", tok)
		assert.Equal(t, 2, store.deletes)
		_, err = store.Store.Lookup(s.cacheKey())
		assert.ErrorIs(t, err, storage.ErrNotFound)
	})

	t.Run("failed mint after invalidate leaves no entry", func(t *testing.T) {
		srv, mints := newMintServer(t, func(n int) int {
			if n == 2 {
				return http.StatusServiceUnavailable
			}
			return http.StatusOK
		})
		store := newCountingStore()
		s := newCacheSource(srv, store)
		tok, err := s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok1", tok)
		entry, err := store.Store.Lookup(s.cacheKey())
		require.NoError(t, err)
		assert.Equal(t, "tok1", entry.Token.AccessToken)
		lookups := store.lookups
		s.Invalidate(t.Context(), "c.s.t")
		_, err = s.Token(t.Context())
		tokenErr, ok := errors.AsType[*TokenError](err)
		require.True(t, ok, "%v", err)
		assert.True(t, tokenErr.IsRetryable())
		_, err = store.Store.Lookup(s.cacheKey())
		assert.ErrorIs(t, err, storage.ErrNotFound)
		tok, err = s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok3", tok)
		assert.Equal(t, 1, store.deletes)
		assert.Equal(t, lookups, store.lookups)
		assert.Equal(t, 3, *mints)
	})

	t.Run("invalidate twice deletes once", func(t *testing.T) {
		srv, mints := newMintServer(t, okMint)
		store := newCountingStore()
		s := newCacheSource(srv, store)
		_, err := s.Token(t.Context())
		require.NoError(t, err)
		lookups := store.lookups
		s.Invalidate(t.Context(), "c.s.t")
		s.Invalidate(t.Context(), "c.s.t")
		_, err = s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 1, store.deletes)
		assert.Equal(t, lookups, store.lookups)
		assert.Equal(t, 2, *mints)
	})
}

func TestTokenSourceDeleteRejected(t *testing.T) {
	srv, mints := newMintServer(t, okMint)
	store := newCountingStore()
	s := newCacheSource(srv, store)
	ctx := t.Context()

	s.deleteRejected(ctx)
	assert.Zero(t, store.deletes)
	tok, err := s.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok1", tok)
	s.Invalidate(ctx, "c.s.t")
	tok, err = s.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok2", tok)
	entry, err := store.Store.Lookup(s.cacheKey())
	require.NoError(t, err)
	assert.Equal(t, "tok2", entry.Token.AccessToken)
	s.Invalidate(ctx, "c.s.t")
	s.deleteRejected(ctx)
	s.deleteRejected(ctx)
	_, err = store.Store.Lookup(s.cacheKey())
	assert.ErrorIs(t, err, storage.ErrNotFound)
	assert.Equal(t, 2, store.deletes)
	assert.Equal(t, 2, *mints)
}

func TestTokenSourceKeepsTokenInMemory(t *testing.T) {
	srv, mints := newMintServer(t, okMint)
	store := newCountingStore()
	s := newCacheSource(srv, store)
	require.NoError(t, store.Store.Put(s.cacheKey(), storage.Entry{Token: &oauth2.Token{AccessToken: "stored", Expiry: time.Now().Add(time.Hour)}}))
	tok, err := s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "stored", tok)

	require.NoError(t, store.Store.Delete(s.cacheKey()))
	lookups := store.lookups
	tok, err = s.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "stored", tok)
	assert.Equal(t, lookups, store.lookups)
	assert.Equal(t, 0, *mints)
}

func TestTokenSourceLeavesLoginEntries(t *testing.T) {
	t.Run("invalidate and mint keep the login entry", func(t *testing.T) {
		srv, _ := newMintServer(t, okMint)
		store := storage.NewMemoryStore()
		require.NoError(t, store.Put(srv.URL, storage.Entry{Token: &oauth2.Token{AccessToken: "login", Expiry: time.Now().Add(time.Hour)}}))
		s := newCacheSource(srv, store)
		_, err := s.Token(t.Context())
		require.NoError(t, err)
		s.Invalidate(t.Context(), "c.s.t")
		_, err = s.Token(t.Context())
		require.NoError(t, err)
		e, err := store.Lookup(srv.URL)
		require.NoError(t, err)
		assert.Equal(t, "login", e.Token.AccessToken)
	})

	t.Run("login entry is not reused", func(t *testing.T) {
		srv, mints := newMintServer(t, okMint)
		store := storage.NewMemoryStore()
		require.NoError(t, store.Put(srv.URL, storage.Entry{Token: &oauth2.Token{AccessToken: "login", Expiry: time.Now().Add(time.Hour)}}))
		s := newCacheSource(srv, store)
		tok, err := s.Token(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "tok1", tok)
		assert.Equal(t, 1, *mints)
	})
}
