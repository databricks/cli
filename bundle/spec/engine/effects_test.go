package engine

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// effectsBundle reads every effect: the user (the workspace root, a lookup that names it), git, and
// lookups that are independent, one that fails, and one that waits for the user.
const effectsBundle = `
bundle:
  name: effects
variables:
  a:
    lookup:
      cluster: a
  b:
    lookup:
      job: b
  c:
    lookup:
      warehouse: c
  d:
    lookup:
      pipeline: d
  failing:
    lookup:
      job: missing
  mine:
    lookup:
      service_principal: ${workspace.current_user.userName}
resources:
  jobs:
    j:
      name: ${var.a}-${var.b}-${var.c}-${var.d}-${var.mine}
`

// fakeEffects are the three calls, each after a delay that rnd picks, so the calls complete in a
// different order from run to run.
func fakeEffects(rnd *rand.Rand) InitInputs {
	var mu sync.Mutex
	delay := func() time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return time.Duration(rnd.IntN(3000)) * time.Microsecond
	}
	return InitInputs{
		Command: "validate",
		Host:    "https://acme.test",
		CurrentUser: func(context.Context) (*iam.User, error) {
			time.Sleep(delay())
			return testUser, nil
		},
		GitDetails: func(context.Context) (*GitInfo, error) {
			time.Sleep(delay())
			return &GitInfo{Branch: "main", Commit: "abc", OriginURL: "https://git.test/r.git"}, nil
		},
		Lookup: func(_ context.Context, l *variable.Lookup) (string, error) {
			time.Sleep(delay())
			if l.Job == "missing" {
				return "", errors.New("no job named missing")
			}
			return "id-of-" + l.String(), nil
		},
	}
}

// runEffects is the tree as JSON and the diagnostics of one session.
func runEffects(t *testing.T, dir string, in InitInputs) string {
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	diags := se.Init(in)
	res := se.Result()
	out, err := AppendJSON(nil, res.Config, res.Meta, true)
	require.NoError(t, err)
	var sb strings.Builder
	sb.Write(out)
	for _, d := range diags {
		fmt.Fprintf(&sb, "\n%d %s %s %v", d.Severity, d.Summary, d.Detail, d.Paths)
	}
	return sb.String()
}

// The calls complete in any order: the tree and the diagnostics are the same, byte for byte, and
// the same as with the results given as values. Run with -race.
func TestEffectsCompleteInAnyOrder(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": effectsBundle})
	want := runEffects(t, dir, fakeEffects(rand.New(rand.NewPCG(0, 0))))
	assert.Contains(t, want, "no job named missing")
	assert.Contains(t, want, "id-of-service-principal: steve@example.com")
	for i := range 20 {
		got := runEffects(t, dir, fakeEffects(rand.New(rand.NewPCG(uint64(i), 1))))
		require.Equal(t, want, got, "run %d", i)
	}
	given := fakeEffects(rand.New(rand.NewPCG(0, 0)))
	given.User, given.Git = testUser, &GitInfo{Branch: "main", Commit: "abc", OriginURL: "https://git.test/r.git"}
	assert.Equal(t, want, runEffects(t, dir, given))
}

// An error of a rule that stops the phase (spec G5), found before the user is read, ends the phase
// without waiting for the call, which is canceled; the tree is the one of the selection, as Go has
// it when it stops there.
func TestEffectsStopErrorDoesNotWait(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": "bundle:\n  name: stalled\n  engine: other\n"})
	var canceled atomic.Bool
	stall := func(ctx context.Context) (*iam.User, error) {
		<-ctx.Done()
		canceled.Store(true)
		return nil, ctx.Err()
	}
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	done := make(chan Diagnostics)
	go func() {
		done <- se.Init(InitInputs{Command: "validate", CurrentUser: stall})
	}()
	select {
	case diags := <-done:
		assert.Equal(t, []string{`invalid value "other" for bundle.engine (expected "direct")`}, summaries(diags, diag.Error))
		assert.Len(t, diags, 1)
	case <-time.After(10 * time.Second):
		t.Fatal("Init waited for the stalled call")
	}
	assert.Nil(t, se.Result().Config.Workspace.CurrentUser)
	assert.Empty(t, se.Result().Config.Workspace.RootPath)
	assert.Eventually(t, canceled.Load, 10*time.Second, time.Millisecond, "the call is canceled")
}

// Any other error leaves the phase going on: the user is awaited, and the rules after the error run.
func TestEffectsOtherErrorWaits(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": "bundle:\n  name: waits\nvariables:\n  a:\n    default: x\n"})
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	diags := se.Init(InitInputs{Command: "validate", Vars: []string{"a=one", "a=two"}, CurrentUser: func(context.Context) (*iam.User, error) { return testUser, nil }})
	assert.Equal(t, []string{"failed to assign two to a: variable has already been assigned value: one"}, summaries(diags, diag.Error))
	require.NotNil(t, se.Result().Config.Workspace.CurrentUser)
	assert.Equal(t, testUser.UserName, se.Result().Config.Workspace.CurrentUser.UserName)
}

// The lookups whose names are final when Init starts run at the same time: each call waits until
// all five are in flight, which a sequence of calls never reaches. The one that names the user
// starts once its name is resolved.
func TestEffectsLookupsRunTogether(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": effectsBundle})
	const independent = 5
	var inFlight, peak atomic.Int32
	all := make(chan struct{})
	closeAll := sync.OnceFunc(func() { close(all) })
	lookup := func(ctx context.Context, l *variable.Lookup) (string, error) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		if n == independent {
			closeAll()
		}
		if l.ServicePrincipal != "" {
			return "x", nil
		}
		select {
		case <-all:
			return "id", nil
		case <-time.After(10 * time.Second):
			return "", errors.New("the lookups did not run together")
		}
	}
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	diags := se.Init(InitInputs{Command: "validate", Host: "https://acme.test", User: testUser, Lookup: lookup})
	assert.Empty(t, summaries(diags, diag.Error))
	assert.Equal(t, int32(independent), peak.Load())
}
