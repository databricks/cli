package skills

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hangSource never answers until the caller's context ends.
type hangSource struct {
	calls int
	// connect is the connect timeout the last call's context asked for.
	connect time.Duration
}

func (h *hangSource) Catalog(ctx context.Context) (*Catalog, error) {
	h.calls++
	h.connect, _ = connectTimeout(ctx)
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

func TestLiveBudget(t *testing.T) {
	budget := func(ctx context.Context, cached bool) time.Duration {
		d, err := liveBudget(ctx, cached)
		require.NoError(t, err)
		return d
	}
	ctx := t.Context()
	assert.Equal(t, 300*time.Millisecond, budget(ctx, true))
	assert.Equal(t, 1500*time.Millisecond, budget(ctx, false))
	assert.Equal(t, 2*time.Second, budget(budgetCtx(t, "2s"), true))
	assert.Equal(t, 2*time.Second, budget(budgetCtx(t, "2s"), false))
}

func TestLiveBudgetRejectsAnInvalidOverride(t *testing.T) {
	for _, bad := range []string{"soon", "0s", "-1s", "5"} {
		_, err := liveBudget(budgetCtx(t, bad), true)
		assert.ErrorContains(t, err, liveTimeoutEnv+"="+`"`+bad+`"`, bad)
	}
	live := &fakeSource{catalog: release("1.0.0")}
	c, _ := newTestChain(t, live, &fakeSource{})
	_, err := c.Catalog(budgetCtx(t, "soon"))
	require.ErrorContains(t, err, liveTimeoutEnv)
	assert.NotErrorIs(t, err, ErrSourceUnreachable, "a bad override is not a reason to fall back")
	assert.Zero(t, live.calls)
}

func TestChainWarmCacheTimeoutServesCachedCopyWithReason(t *testing.T) {
	live := &fakeSource{catalog: release("1.0.0")}
	c, now := newTestChain(t, live, &fakeSource{catalog: release("0.9.0")})
	_, err := c.Catalog(t.Context())
	require.NoError(t, err)

	hang := &hangSource{}
	c.live = hang
	*now = now.Add(catalogFreshFor + time.Minute)
	start := time.Now()
	cat, err := c.Catalog(budgetCtx(t, "50ms"))
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 50*time.Millisecond+200*time.Millisecond)
	assert.Equal(t, "1.0.0", cat.Version)
	assert.Equal(t, cacheLabel, cat.Label)
	assert.True(t, cat.Stale)
	assert.Equal(t, "live source timed out after 50ms", cat.Reason)
	assert.Equal(t, liveConnectTimeout, hang.connect)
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
