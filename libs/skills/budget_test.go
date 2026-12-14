package skills

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hangSource never answers until the caller's context ends.
type hangSource struct {
	calls int
}

func (h *hangSource) Catalog(ctx context.Context) (*Catalog, error) {
	h.calls++
	<-ctx.Done()
	return nil, ctx.Err()
}

func (h *hangSource) ReadFile(ctx context.Context, _, _ string) ([]byte, error) {
	h.calls++
	<-ctx.Done()
	return nil, ctx.Err()
}

func budgetCtx(t *testing.T, budget string) context.Context {
	return env.Set(t.Context(), liveTimeoutEnv, budget)
}

func TestPlanBudget(t *testing.T) {
	plan := func(ctx context.Context, cached, bundled bool) budgetPlan {
		p, err := planBudget(ctx, cached, bundled)
		require.NoError(t, err)
		return p
	}
	ctx := t.Context()
	assert.Equal(t, budgetPlan{300 * time.Millisecond, 1500 * time.Millisecond}, plan(ctx, true, true), "a cached catalog: short wait for the first answer, long total")
	assert.Equal(t, budgetPlan{1500 * time.Millisecond, 1500 * time.Millisecond}, plan(ctx, false, true), "only the bundled copy")
	assert.Equal(t, budgetPlan{5 * time.Second, 5 * time.Second}, plan(ctx, false, false), "nothing can stand in")
	assert.Equal(t, budgetPlan{2 * time.Second, 2 * time.Second}, plan(budgetCtx(t, "2s"), true, true))
	assert.Equal(t, budgetPlan{2 * time.Second, 2 * time.Second}, plan(budgetCtx(t, "2s"), false, false))
}

func TestPlanBudgetRejectsAnInvalidOverride(t *testing.T) {
	for _, bad := range []string{"soon", "0s", "-1s", "5"} {
		_, err := planBudget(budgetCtx(t, bad), true, true)
		assert.ErrorContains(t, err, liveTimeoutEnv+"="+`"`+bad+`"`, bad)
	}
	live := &fakeSource{catalog: release("1.0.0")}
	c, _ := newTestChain(t, live, &fakeSource{})
	_, err := c.Catalog(budgetCtx(t, "soon"))
	require.ErrorContains(t, err, liveTimeoutEnv)
	assert.NotErrorIs(t, err, ErrSourceUnreachable, "a bad override is not a reason to fall back")
	assert.Zero(t, live.calls)

	require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	_, err = c.Catalog(budgetCtx(t, "soon"))
	require.ErrorContains(t, err, liveTimeoutEnv, "a fresh cache must not hide invalid configuration")
	assert.Zero(t, live.calls)
}

// slowServer serves the release in fsys to HTTPClient, and delays the first
// request it receives by first and every later one by rest. It must run in a
// synctest bubble: the server and the client talk over net.Pipe, and a
// goroutine blocked on a pipe is durably blocked, unlike one blocked on a
// loopback socket. The fake clock then moves only by the delays and the budget
// timers, so how long a loaded runner takes to deliver an answer does not
// matter. The test must not run in parallel, since it replaces HTTPClient.
func slowServer(t *testing.T, first, rest time.Duration, fsys fs.FS) {
	t.Helper()
	files := http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(fsys)))
	var seen atomic.Bool
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen.Swap(true) {
			time.Sleep(rest)
		} else {
			time.Sleep(first)
		}
		files.ServeHTTP(w, r)
	})}
	listener := newPipeListener()
	go func() { _ = server.Serve(listener) }()
	transport := &http.Transport{DialContext: listener.dial}
	client := &http.Client{Transport: transport}
	oldClient := HTTPClient
	HTTPClient = func() *http.Client { return client }
	t.Cleanup(func() {
		HTTPClient = oldClient
		transport.CloseIdleConnections()
		// Shutdown waits for a handler that still sleeps, which Close does
		// not: a call that timed out returns before the server answers, and
		// the bubble must not end with the handler still running. t.Context
		// is canceled before cleanups run, so the wait must not depend on it.
		_ = server.Shutdown(context.WithoutCancel(t.Context()))
	})
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "http://skills.test")
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
}

// pipeListener is a net.Listener whose connections are net.Pipe pairs that its
// dial method makes.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	close  func()
}

func newPipeListener() *pipeListener {
	closed := make(chan struct{})
	return &pipeListener{
		conns:  make(chan net.Conn),
		closed: closed,
		close:  sync.OnceFunc(func() { close(closed) }),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.close()
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

func (l *pipeListener) dial(ctx context.Context, _, _ string) (_ net.Conn, err error) {
	server, client := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		err = net.ErrClosed
	case <-ctx.Done():
		err = ctx.Err()
	}
	server.Close()
	client.Close()
	return nil, err
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

// A server that has answered once is slow, not hung. The refresh takes longer
// than the first-answer wait in all, and still completes and is cached, so a
// slow network that works converges. The catalog read makes a second request
// (RULES.md, from catalog_rules in the manifest), and only that one is slow.
func TestChainSlowServerStillRefreshesTheCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rest := liveFirstAnswerWait + 100*time.Millisecond
		slowServer(t, 0, rest, os.DirFS("testdata/release"))
		c, now := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("0.9.0")})
		require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
		*now = t0.Add(catalogFreshFor + time.Minute)

		start := time.Now()
		cat, err := c.Catalog(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "1.2.0", cat.Version)
		assert.False(t, cat.Stale, cat.Reason)
		assert.Equal(t, rest, time.Since(start), "the refresh waits out the slow second answer, past the first-answer wait")
		latest, ok := c.cache.Latest()
		require.True(t, ok)
		assert.Equal(t, "1.2.0", latest.Version, "the refresh is stored")
	})
}

// A catalog older than catalogLongWaitAfter waits the whole liveBudget for the
// first answer, not liveFirstAnswerWait.
func TestChainOldCatalogRefreshesWithASlowFirstAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delay := liveFirstAnswerWait + 50*time.Millisecond
		slowServer(t, delay, delay, os.DirFS("testdata/release"))
		c, now := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("0.9.0")})
		require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
		*now = t0.Add(catalogLongWaitAfter)

		start := time.Now()
		cat, err := c.Catalog(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "1.2.0", cat.Version)
		assert.False(t, cat.Stale, cat.Reason)
		assert.Equal(t, 2*delay, time.Since(start), "both requests are answered, within liveBudget")
		cached, ok := c.cache.Latest()
		require.True(t, ok)
		assert.Equal(t, "1.2.0", cached.Version)
	})
}

// An independent client represents the compatibility-manifest fetch. Receiving
// headers stops only the first-answer timer; a stalled body still has a cap.
// The first-answer wait leaves a loaded CI runner over a second to connect
// (with TLS for http2) and receive the headers.
func TestLiveBudgetBoundsAStalledBodyFromAnyHTTPClient(t *testing.T) {
	for _, http2 := range []bool{false, true} {
		name := "http1"
		if http2 {
			name = "http2"
		}
		t.Run(name, func(t *testing.T) {
			// The plan is explicit, not the package variables, so the
			// subtests can wait out their budgets side by side.
			t.Parallel()
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			server.EnableHTTP2 = http2
			if http2 {
				server.StartTLS()
			} else {
				server.Start()
			}
			t.Cleanup(server.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			plan := budgetPlan{firstAnswer: 1500 * time.Millisecond, total: 2 * time.Second}
			_, err := withLiveBudget(ctx, plan, func(ctx context.Context) ([]byte, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
				if err != nil {
					return nil, err
				}
				resp, err := server.Client().Do(req)
				if err != nil {
					return nil, err
				}
				defer resp.Body.Close()
				return io.ReadAll(resp.Body)
			})
			timeout, ok := errors.AsType[*timeoutError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, plan.total, timeout.budget)
			assert.ErrorContains(t, err, "live source timed out after 2s")
		})
	}
}

func TestChainFileWithoutABundledCopyKeepsTheLongBudget(t *testing.T) {
	for _, missing := range []string{"skill", "file"} {
		t.Run(missing, func(t *testing.T) {
			// In fake time, the 1.6s read and the 5s budget it must fit in
			// don't depend on how loaded the CI runner is.
			synctest.Test(t, func(t *testing.T) {
				bundled := &fakeSource{catalog: release("0.9.0")}
				if missing == "skill" {
					bundled.catalog.Skills = nil
				} else {
					bundled.catalog.Skills[0].Files = nil
				}
				live := &fakeSource{catalog: release("1.0.0")}
				c, _ := newTestChain(t, live, bundled)
				_, err := c.Catalog(t.Context())
				require.NoError(t, err)
				c.live = &delayedFileSource{delay: 1600 * time.Millisecond}
				data, err := c.ReadFile(t.Context(), "alpha", "SKILL.md")
				require.NoError(t, err)
				assert.Equal(t, "live file", string(data))
			})
		})
	}
}

type delayedFileSource struct {
	fakeSource
	delay time.Duration
}

func (s *delayedFileSource) ReadFile(ctx context.Context, _, _ string) ([]byte, error) {
	select {
	case <-time.After(s.delay):
		return []byte("live file"), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// A catalog call that ran out of time with a cached release served still tries
// the file live at that release: the server may be slow rather than down.
func TestChainCatalogTimeoutStillReadsTheFileLive(t *testing.T) {
	live := &catalogHangSource{files: map[string]string{"alpha/SKILL.md": "live body"}}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})
	require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	*now = t0.Add(catalogFreshFor + time.Minute)

	ctx := budgetCtx(t, "50ms")
	cat, err := c.Catalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", cat.Version)
	assert.True(t, cat.Stale)

	data, err := c.ReadFile(ctx, "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "live body", string(data))
}

// catalogHangSource never answers a catalog call, and serves files.
type catalogHangSource struct {
	files map[string]string
}

func (s *catalogHangSource) Catalog(ctx context.Context) (*Catalog, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (s *catalogHangSource) ReadFile(_ context.Context, skill, file string) ([]byte, error) {
	return []byte(s.files[skill+"/"+file]), nil
}

// This test and the next three run in a synctest bubble: their live source
// hangs until the budget's timer fires, and the fake clock moves straight to
// it, so the call takes exactly its budget however loaded the CI runner is.
func TestChainWarmCacheTimeoutServesCachedCopyWithReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live := &fakeSource{catalog: release("1.0.0")}
		c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})
		_, err := c.Catalog(t.Context())
		require.NoError(t, err)

		c.live = &hangSource{}
		*now = now.Add(catalogFreshFor + time.Minute)
		start := time.Now()
		cat, err := c.Catalog(budgetCtx(t, "50ms"))
		require.NoError(t, err)
		assert.Equal(t, 50*time.Millisecond, time.Since(start), "the call returns at its budget")
		assert.Equal(t, "1.0.0", cat.Version)
		assert.Equal(t, cacheLabel, cat.Label)
		assert.True(t, cat.Stale)
		assert.Equal(t, "live source timed out after 50ms", cat.Reason)
	})
}

func TestChainColdTimeoutServesBundledCopyWithReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _ := newTestChain(t, &hangSource{}, &fakeSource{catalog: release("0.9.0")})

		start := time.Now()
		cat, err := c.Catalog(budgetCtx(t, "50ms"))
		require.NoError(t, err)
		assert.Equal(t, 50*time.Millisecond, time.Since(start), "the call returns at its budget")
		assert.Equal(t, "0.9.0", cat.Version)
		assert.True(t, cat.Stale)
		assert.Equal(t, "live source timed out after 50ms", cat.Reason)
		assert.Contains(t, ProvenanceLine(cat, t0), "The live release was not used: live source timed out after 50ms.")
	})
}

func TestChainReadFileTimeoutFallsBackToBundledCopyWithReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bundled := &fakeSource{catalog: release("1.0.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
		c, now := newTestChain(t, &fakeSource{catalog: release("1.0.0")}, bundled)
		_, err := c.Catalog(t.Context())
		require.NoError(t, err)
		// The catalog is fresh, so only the file read goes live, and it hangs.
		c.live = &hangSource{}
		*now = now.Add(time.Minute)

		ctx := budgetCtx(t, "50ms")
		_, err = c.Catalog(ctx)
		require.NoError(t, err)
		start := time.Now()
		data, err := c.ReadFile(ctx, "alpha", "SKILL.md")
		require.NoError(t, err)
		assert.Equal(t, 50*time.Millisecond, time.Since(start), "the call returns at its budget")
		assert.Equal(t, "bundled body", string(data))
		served := Served(c)
		assert.True(t, served.Stale)
		assert.Equal(t, "live source timed out after 50ms", served.Reason)
	})
}

func TestChainColdReadFileTimeoutMakesOneLiveCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hang := &hangSource{}
		bundled := &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
		c, _ := newTestChain(t, hang, bundled)

		start := time.Now()
		data, err := c.ReadFile(budgetCtx(t, "50ms"), "alpha", "SKILL.md")
		require.NoError(t, err)
		assert.Equal(t, 50*time.Millisecond, time.Since(start), "the call returns at its budget")
		assert.Equal(t, "bundled body", string(data))
		assert.Equal(t, 1, hang.calls, "the catalog timed out, so the file is not asked for")
	})
}

func TestChainCallerDeadlineIsNotTheBudget(t *testing.T) {
	c, _ := newTestChain(t, &hangSource{}, &fakeSource{catalog: release("0.9.0")})

	ctx, cancel := context.WithTimeout(budgetCtx(t, "10s"), 30*time.Millisecond)
	defer cancel()
	_, err := c.Catalog(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded, "the caller's own deadline is returned, not served from the bundle")
	assert.NotContains(t, err.Error(), "timed out after")
}

// lateNotFoundSource waits for the budget to run out, then answers with a 404.
type lateNotFoundSource struct{}

func (lateNotFoundSource) Catalog(ctx context.Context) (*Catalog, error) {
	<-ctx.Done()
	return nil, errReleaseNotFound
}

func (lateNotFoundSource) ReadFile(ctx context.Context, _, _ string) ([]byte, error) {
	<-ctx.Done()
	return nil, errReleaseNotFound
}

// An error that is not the deadline, such as a 404 that arrives after the
// budget ran out, is not a timeout and does not fall back.
func TestChainLateNotFoundIsNotATimeout(t *testing.T) {
	c, now := newTestChain(t, lateNotFoundSource{}, &fakeSource{catalog: release("0.9.0")})
	require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	*now = t0.Add(catalogFreshFor + time.Minute)

	ctx := budgetCtx(t, "50ms")
	_, err := c.Catalog(ctx)
	require.ErrorIs(t, err, errReleaseNotFound)
	assert.False(t, isTimeout(err))

	fresh, _ := newTestChain(t, lateNotFoundSource{}, &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled"}})
	require.NoError(t, fresh.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	_, err = fresh.Catalog(t.Context())
	require.NoError(t, err)
	_, err = fresh.ReadFile(ctx, "alpha", "SKILL.md")
	require.ErrorIs(t, err, errReleaseNotFound)
	assert.False(t, isTimeout(err))
}
