package invariant_test

import (
	"testing"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/assert"
)

// fakeVariant records the calls RunSuite and the suite make. The embedded Variant is nil: a
// call to any other method panics, so a test notices if RunSuite starts to need one.
type fakeVariant struct {
	invariant.Variant
	readPlan bool
	// failCLI makes every CLI call fail, as a failed require does: it ends the suite's
	// goroutine with runtime.Goexit, which runs deferred calls as a panic does.
	failCLI bool
	calls   []string
}

func (f *fakeVariant) RenderConfig() { f.calls = append(f.calls, "render") }
func (f *fakeVariant) Cleanup(deployed bool) {
	if deployed {
		f.calls = append(f.calls, "destroy")
	}
	f.calls = append(f.calls, "cleanup")
}

func (f *fakeVariant) ReadPlan() bool { return f.readPlan }

func (f *fakeVariant) MustCLI(args ...string) string {
	f.calls = append(f.calls, args[1])
	if f.failCLI {
		panic(args[1] + " failed")
	}
	return ""
}

func (f *fakeVariant) ExecCLI(binary string, env []string, args ...string) (string, error) {
	f.calls = append(f.calls, binary+" "+args[1])
	return "", nil
}

// WithT returns the same fake, so that calls through the copy land in calls.
func (f *fakeVariant) WithT(t *testing.T) invariant.Variant { return f }

func (f *fakeVariant) WithoutDeadline() invariant.Variant { return f }

func (f *fakeVariant) ReplayTFState(requestsFile, tfstateFile string) {
	f.calls = append(f.calls, "replay")
}

func TestRunSuiteDestroysWhatWasDeployed(t *testing.T) {
	v := &fakeVariant{}
	err := invariant.RunSuite(v, func(v invariant.Variant) { v.MustCLI("bundle", "deploy") })
	assert.NoError(t, err)
	assert.Equal(t, []string{"render", "deploy", "destroy", "cleanup"}, v.calls)
}

func TestRunSuiteDestroysNothingIfNothingWasDeployed(t *testing.T) {
	v := &fakeVariant{}
	err := invariant.RunSuite(v, func(v invariant.Variant) { v.MustCLI("bundle", "validate") })
	assert.NoError(t, err)
	assert.Equal(t, []string{"render", "validate", "cleanup"}, v.calls)
}

func TestRunSuiteDestroysADeployThatFailed(t *testing.T) {
	// A deploy that fails partway may have created some resources.
	v := &fakeVariant{failCLI: true}
	assert.Panics(t, func() {
		_ = invariant.RunSuite(v, func(v invariant.Variant) { v.MustCLI("bundle", "deploy") })
	})
	assert.Equal(t, []string{"render", "deploy", "destroy", "cleanup"}, v.calls)
}

func TestRunSuiteCountsOtherDeploys(t *testing.T) {
	// The seed deploy of another CLI binary, and a replayed Terraform deployment.
	for name, suite := range map[string]invariant.Suite{
		"exec":   func(v invariant.Variant) { _, _ = v.ExecCLI("old", nil, "bundle", "deploy") },
		"replay": func(v invariant.Variant) { v.ReplayTFState("a.requests.json", "a.tfstate") },
	} {
		v := &fakeVariant{}
		assert.NoError(t, invariant.RunSuite(v, suite))
		assert.Contains(t, v.calls, "destroy", name)
	}
}

func TestRunSuiteRequiresReadPlanToBeRead(t *testing.T) {
	ignores := func(invariant.Variant) {}
	reads := func(v invariant.Variant) { _ = v.ReadPlan() }

	assert.ErrorContains(t, invariant.RunSuite(&fakeVariant{readPlan: true}, ignores), "never called ReadPlan")
	assert.NoError(t, invariant.RunSuite(&fakeVariant{readPlan: true}, reads))
	assert.NoError(t, invariant.RunSuite(&fakeVariant{}, ignores))
}

func TestRunSuiteCountsWhatSubtestsDo(t *testing.T) {
	v := &fakeVariant{readPlan: true}
	err := invariant.RunSuite(v, func(v invariant.Variant) {
		t.Run("sub", func(t *testing.T) {
			sub := v.WithT(t)
			_ = sub.ReadPlan()
			sub.MustCLI("bundle", "deploy")
		})
	})
	assert.NoError(t, err)
	assert.Equal(t, []string{"render", "deploy", "destroy", "cleanup"}, v.calls)
}
