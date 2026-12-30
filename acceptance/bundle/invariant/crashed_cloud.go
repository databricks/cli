package invariant

import (
	"github.com/stretchr/testify/require"
)

// cloudBackend gets a real workspace, which can't be replayed, to a cut with a deploy of its own:
// in a new bundle it redoes the first deploy (CrashedUpdate), then deploys through the proxy, which
// lets the first c.writes node writes through and fails the next write and every request after it.
// Its ids are its own, so its events give the WAL and the local files at the cut.
type cloudBackend struct {
	second func(v Variant)
	// plan is the config's first plan: its types are what a cut may leave behind.
	plan interruptedPlan
	// sampled runs two cuts of each node (sampleCuts).
	sampled bool
	// sweepReference sweeps what the reference deploy leaves behind (sweepReference).
	sweepReference func()
}

func newCloudBackend(v Variant, second func(v Variant)) *cloudBackend {
	t := v.T()
	require.NotNil(t, v.RequestFaults(), "the crashed suites on cloud need a proxy")
	plan := decodeInterruptedPlan(t, v.MustCLI("bundle", "plan", "-o", "json"))
	if reason := cloudUnsweepable(v, plan); reason != "" {
		t.Skipf("on cloud, a leftover couldn't be swept: %s", reason)
	}
	return &cloudBackend{second: second, plan: plan, sampled: cloudSampled(v), sweepReference: sweepReference(v, plan)}
}

// options keeps a cloud run to two cuts of each node, unless asked for all: each cut is a deploy,
// which takes minutes.
func (b *cloudBackend) options() crashOptions { return crashOptions{sampleCuts: b.sampled} }

// recorded destroys the reference: each cut deploys a bundle of its own. The destroy only trashes
// some types, such as dashboards, so the sweep follows.
func (b *cloudBackend) recorded(v Variant, _ *timeline, _ *end) {
	destroy(v)
	b.sweepReference()
}

func (b *cloudBackend) reachCut(v Variant, c crashCut) (*timeline, *end) {
	t := v.T()
	// A deploy cut before its first node write dies at its first write of any kind, the lock or a
	// file upload, which comes before the WAL is opened.
	if c.writes == 0 && c.walChanges > 0 {
		t.Skip("on cloud, a deploy can't be stopped after WAL lines but before its first node write")
	}
	useNewBundle(v)
	got := newEnd(v)
	// Cleanups run last first, so the sweep runs after the destroy, even one that failed.
	t.Cleanup(func() { sweepSubtest(v, b.plan) })
	t.Cleanup(func() {
		w := v.WithoutDeadline()
		if !t.Failed() {
			stdout, stderr, err := w.RunCLI("bundle", "destroy", "--auto-approve")
			if err == nil {
				w.Cleanup(false)
				return
			}
			t.Errorf("bundle destroy failed:\n%s%s", stdout, stderr)
		}
		// The crashed deploy may still hold the lock.
		_, _, _ = w.RunCLI("bundle", "destroy", "--force-lock", "--auto-approve")
		w.Cleanup(false)
	})
	if b.second != nil {
		deployAndNote(v, got)
		b.second(v)
	}
	return recordDeploy(v, b.options(), c.writes), got
}

// finish gives the harness, which runs the config's cleanup hook at the end, a workspace to run it in.
func (b *cloudBackend) finish(v Variant) { useNewBundle(v) }
