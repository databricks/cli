package skills

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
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
}

// slowServer answers every request after delay.
func slowServer(t *testing.T, delay time.Duration, fsys fs.FS) {
	t.Helper()
	files := http.StripPrefix("/v1.2.0/", http.FileServer(http.FS(fsys)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)
	t.Setenv("DATABRICKS_SKILLS_REF", "v1.2.0")
}

// A server that answers each request in 200 ms is slow, not hung. The refresh
// takes longer than the 300 ms first-answer wait in all, and still completes
// and is cached, so a slow network that works converges.
func TestChainSlowServerStillRefreshesTheCache(t *testing.T) {
	slowServer(t, 200*time.Millisecond, os.DirFS("testdata/release"))
	c, now := newTestChain(t, NewReleaseSource(), &fakeSource{catalog: release("0.9.0")})
	require.NoError(t, c.cache.putCatalog(fetchedAt(release("1.0.0"), t0)))
	*now = t0.Add(catalogFreshFor + time.Minute)

	start := time.Now()
	cat, err := c.Catalog(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", cat.Version)
	assert.False(t, cat.Stale)
	assert.Greater(t, time.Since(start), 300*time.Millisecond, "the refresh outlasts the first-answer wait")
	latest, ok := c.cache.Latest()
	require.True(t, ok)
	assert.Equal(t, "1.2.0", latest.Version, "the refresh is stored")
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
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)

	c.live = &hangSource{}
	*now = now.Add(catalogFreshFor + time.Minute)
	start := time.Now()
	cat, err := c.Catalog(budgetCtx(t, "50ms"))
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 50*time.Millisecond+200*time.Millisecond)
	assert.Equal(t, "1.0.0", cat.Version)
	assert.Equal(t, cacheLabel, cat.Label)
	assert.True(t, cat.Stale)
	assert.Equal(t, "live source timed out after 50ms", cat.Reason)
}

func TestChainColdTimeoutServesBundledCopyWithReason(t *testing.T) {
	c, _ := newTestChain(t, &hangSource{}, &fakeSource{catalog: release("0.9.0")})

	start := time.Now()
	cat, err := c.Catalog(budgetCtx(t, "50ms"))
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 50*time.Millisecond+200*time.Millisecond)
	assert.Equal(t, "0.9.0", cat.Version)
	assert.True(t, cat.Stale)
	assert.Equal(t, "live source timed out after 50ms", cat.Reason)
	assert.Contains(t, ProvenanceLine(cat, t0), "The live release was not used: live source timed out after 50ms.")
}

func TestChainReadFileTimeoutFallsBackToBundledCopyWithReason(t *testing.T) {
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
	assert.Less(t, time.Since(start), 50*time.Millisecond+200*time.Millisecond)
	assert.Equal(t, "bundled body", string(data))
	served := Served(c)
	assert.True(t, served.Stale)
	assert.Equal(t, "live source timed out after 50ms", served.Reason)
}

func TestChainColdReadFileTimeoutMakesOneLiveCall(t *testing.T) {
	hang := &hangSource{}
	bundled := &fakeSource{catalog: release("0.9.0"), files: map[string]string{"alpha/SKILL.md": "bundled body"}}
	c, _ := newTestChain(t, hang, bundled)

	start := time.Now()
	data, err := c.ReadFile(budgetCtx(t, "50ms"), "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 50*time.Millisecond+200*time.Millisecond)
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
