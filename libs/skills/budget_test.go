package skills

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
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

// slowServer delays the first request it receives by first and every later
// one by rest.
func slowServer(t *testing.T, first, rest time.Duration, fsys fs.FS) {
	t.Helper()
	files := http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(fsys)))
	var seen atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen.Swap(true) {
			time.Sleep(rest)
		} else {
			time.Sleep(first)
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
}

// setLiveBudget overrides the package variables liveFirstAnswerWait and
// liveBudget for one test. liveBudget is also both waits of the bundled-only
// plan (cold or stale catalogs and file reads), so the override applies there
// too. A test that calls it must not run in parallel.
func setLiveBudget(t *testing.T, firstAnswer, total time.Duration) {
	oldFirst, oldTotal := liveFirstAnswerWait, liveBudget
	liveFirstAnswerWait, liveBudget = firstAnswer, total
	t.Cleanup(func() { liveFirstAnswerWait, liveBudget = oldFirst, oldTotal })
}

// timeoutSlack is how long past its budget a call that timed out may take to
// return. Loaded Windows CI runners have taken more than 400ms past a 50ms
// budget, so the slack is generous. It only has to tell a call that stopped at
// its budget from one that waited for a longer one: the tests that use it
// widen the default budgets to a minute (setLiveBudget), and
// liveBudgetNoStandIn is 5s, both past the slack.
const timeoutSlack = 2 * time.Second

// assertReturnedAtBudget checks that a call that started at start and timed
// out after budget returned within timeoutSlack of it.
func assertReturnedAtBudget(t *testing.T, start time.Time, budget time.Duration) {
	t.Helper()
	assert.Less(t, time.Since(start), budget+timeoutSlack, "the call returns at its budget")
}

// A server that has answered once is slow, not hung. The refresh takes longer
// than the first-answer wait in all, and still completes and is cached, so a
// slow network that works converges. The catalog read makes a second request
// (RULES.md, from catalog_rules in the manifest), and only that one is slow.
// The first is answered at once, but a loaded CI runner has delivered it later
// than the default 300ms wait, so the wait is widened here.
func TestChainSlowServerStillRefreshesTheCache(t *testing.T) {
	setLiveBudget(t, time.Second, 5*time.Second)
	slowServer(t, 0, liveFirstAnswerWait+100*time.Millisecond, os.DirFS("testdata/release"))
	c, now := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("0.9.0")})
	require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	*now = t0.Add(catalogFreshFor + time.Minute)

	start := time.Now()
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", cat.Version)
	assert.False(t, cat.Stale)
	assert.Greater(t, time.Since(start), liveFirstAnswerWait, "the refresh outlasts the first-answer wait")
	latest, ok := c.cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "1.2.0", latest.Version, "the refresh is stored")
}

// A catalog older than catalogLongWaitAfter waits the whole liveBudget for the
// first answer, not liveFirstAnswerWait. The budget is widened so that the two
// slow requests fit in it with seconds to spare on a loaded CI runner.
func TestChainOldCatalogRefreshesWithASlowFirstAnswer(t *testing.T) {
	setLiveBudget(t, 100*time.Millisecond, 5*time.Second)
	slowServer(t, liveFirstAnswerWait+250*time.Millisecond, liveFirstAnswerWait+250*time.Millisecond, os.DirFS("testdata/release"))
	c, now := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("0.9.0")})
	require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	*now = t0.Add(catalogLongWaitAfter)

	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", cat.Version)
	assert.False(t, cat.Stale)
	cached, ok := c.cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "1.2.0", cached.Version)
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

func TestChainWarmCacheTimeoutServesCachedCopyWithReason(t *testing.T) {
	setLiveBudget(t, time.Minute, time.Minute)
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)

	c.live = &hangSource{}
	*now = now.Add(catalogFreshFor + time.Minute)
	start := time.Now()
	cat, err := c.Catalog(budgetCtx(t, "50ms"))
	require.NoError(t, err)
	assertReturnedAtBudget(t, start, 50*time.Millisecond)
	assert.Equal(t, "1.0.0", cat.Version)
	assert.Equal(t, cacheLabel, cat.Label)
	assert.True(t, cat.Stale)
	assert.Equal(t, "live source timed out after 50ms", cat.Reason)
}

func TestChainColdTimeoutServesBundledCopyWithReason(t *testing.T) {
	setLiveBudget(t, time.Minute, time.Minute)
	c, _ := newTestChain(t, &hangSource{}, &fakeSource{catalog: release("0.9.0")})

	start := time.Now()
	cat, err := c.Catalog(budgetCtx(t, "50ms"))
	require.NoError(t, err)
	assertReturnedAtBudget(t, start, 50*time.Millisecond)
	assert.Equal(t, "0.9.0", cat.Version)
	assert.True(t, cat.Stale)
	assert.Equal(t, "live source timed out after 50ms", cat.Reason)
	assert.Contains(t, ProvenanceLine(cat, t0), "The live release was not used: live source timed out after 50ms.")
}

func TestChainReadFileTimeoutFallsBackToBundledCopyWithReason(t *testing.T) {
	setLiveBudget(t, time.Minute, time.Minute)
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
	assertReturnedAtBudget(t, start, 50*time.Millisecond)
	assert.Equal(t, "bundled body", string(data))
	served := Served(c)
	assert.True(t, served.Stale)
	assert.Equal(t, "live source timed out after 50ms", served.Reason)
}

func TestChainColdReadFileTimeoutMakesOneLiveCall(t *testing.T) {
	setLiveBudget(t, time.Minute, time.Minute)
	hang := &hangSource{}
	bundled := &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, hang, bundled)

	start := time.Now()
	data, err := c.ReadFile(budgetCtx(t, "50ms"), "alpha", "SKILL.md")
	require.NoError(t, err)
	assertReturnedAtBudget(t, start, 50*time.Millisecond)
	assert.Equal(t, "bundled body", string(data))
	assert.Equal(t, 1, hang.calls, "the catalog timed out, so the file is not asked for")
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
