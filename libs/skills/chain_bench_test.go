package skills

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// BenchmarkChainCatalog measures what the chain adds to a command that lists
// skills, with the live source in each state. Every iteration is a new chain, as
// every command is.
//
// Run: go test ./libs/skills -run '^$' -bench BenchmarkChainCatalog -benchtime 10x
func BenchmarkChainCatalog(b *testing.B) {
	mux := http.NewServeMux()
	mux.Handle("/v1.2.0/", http.StripPrefix("/v1.2.0/", http.FileServer(http.Dir("testdata/release"))))
	fastServer := httptest.NewServer(mux)
	b.Cleanup(fastServer.Close)

	slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		mux.ServeHTTP(w, r)
	}))
	b.Cleanup(slowServer.Close)

	stop := make(chan struct{})
	hungServer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	b.Cleanup(func() {
		close(stop)
		hungServer.Close()
	})
	refusedServer := httptest.NewServer(http.NotFoundHandler())
	refusedURL := refusedServer.URL
	refusedServer.Close()

	start := time.Now()
	tests := []struct {
		name   string
		server string
		// cached says the cache has a catalog fetched at start, and age is the
		// time between that and each call.
		cached bool
		age    time.Duration
		// advance moves the clock by age on every call, so a catalog the previous
		// call wrote is outside the freshness window again.
		advance bool
	}{
		{"warm cache inside the window", fastServer.URL, true, time.Minute, false},
		{"warm cache outside the window, fast server", fastServer.URL, true, time.Hour, true},
		{"warm cache outside the window, slow server (200 ms per request)", slowServer.URL, true, time.Hour, true},
		{"warm cache outside the window, hung server", hungServer.URL, true, time.Hour, false},
		{"cold, hung server", hungServer.URL, false, 0, false},
		{"offline", refusedURL, false, 0, false},
	}
	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			b.Setenv("DATABRICKS_SKILLS_PREVIEW", "1")
			b.Setenv("DATABRICKS_SKILLS_TEST_PINNED_CACHE", "1")
			b.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
			b.Setenv("DATABRICKS_SKILLS_BASE_URL", tt.server)
			b.Setenv("DATABRICKS_CACHE_DIR", b.TempDir())
			ctx := b.Context()
			if tt.cached {
				cat := release("1.2.0")
				cat.FetchedAt = start
				require.NoError(b, NewCache(ctx).putCatalog(cat))
			}
			bundled := &fakeSource{catalog: release("0.9.0")}
			now := start.Add(tt.age)
			for b.Loop() {
				c := newChain(NewReleaseSource(), NewCache(ctx), bundled, func() time.Time { return now })
				_, err := c.Catalog(ctx)
				require.NoError(b, err)
				if tt.advance {
					now = now.Add(tt.age)
				}
			}
		})
	}
}
