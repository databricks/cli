package deployplan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testSession(host string) *fakeworkspace.Session {
	return &fakeworkspace.Session{
		Mode:     fakeworkspace.Mode{Enabled: true, Name: fakeworkspace.InternalName},
		Identity: fakeworkspace.Identity{Host: host},
		Root:     "/bundle",
	}
}

func TestCurrentFakeWorkspaceMarker(t *testing.T) {
	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")

	m, err := CurrentFakeWorkspaceMarker(ctx, testSession("https://a.cloud.databricks.com"))
	require.NoError(t, err)
	assert.Equal(t, &FakeWorkspaceMarker{Name: "internal", Host: "https://a.cloud.databricks.com"}, m)

	// Fake mode without a session fails rather than producing an unmarked plan.
	_, err = CurrentFakeWorkspaceMarker(ctx, nil)
	assert.Error(t, err)
}

func TestCurrentFakeWorkspaceMarkerRealMode(t *testing.T) {
	t.Setenv(fakeworkspace.EnvVar, "")
	require.NoError(t, os.Unsetenv(fakeworkspace.EnvVar))
	ctx := t.Context()

	// The mode comes from the environment, not from the session.
	m, err := CurrentFakeWorkspaceMarker(ctx, testSession("https://a.cloud.databricks.com"))
	require.NoError(t, err)
	assert.Nil(t, m)
}

func TestCheckFakeWorkspace(t *testing.T) {
	a := &FakeWorkspaceMarker{Name: "internal", Host: "https://a.cloud.databricks.com"}
	aOtherSpelling := &FakeWorkspaceMarker{Name: "internal", Host: "https://A.cloud.databricks.com/"}
	b := &FakeWorkspaceMarker{Name: "internal", Host: "https://b.cloud.databricks.com"}
	external := &FakeWorkspaceMarker{Name: "other", Host: "https://a.cloud.databricks.com"}

	tests := []struct {
		name    string
		made    *FakeWorkspaceMarker
		current *FakeWorkspaceMarker
		errMsg  string
	}{
		{name: "real plan, real mode", made: nil, current: nil},
		{name: "fake plan, same fake", made: a, current: a},
		{name: "fake plan, same host spelled differently", made: a, current: aOtherSpelling},
		{name: "fake plan, real mode", made: a, current: nil, errMsg: "cannot be applied to a real workspace"},
		{name: "real plan, fake mode", made: nil, current: a, errMsg: "was not made in fake workspace mode"},
		{name: "fake plan, other host", made: a, current: b, errMsg: "run 'bundle plan' again"},
		{name: "fake plan, other fake", made: a, current: external, errMsg: "run 'bundle plan' again"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &Plan{FakeWorkspace: tc.made}
			err := p.CheckFakeWorkspace(tc.current)
			if tc.errMsg == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tc.errMsg)
			}
		})
	}
}

func writePlan(t *testing.T, p *Plan) string {
	buf, err := json.Marshal(p)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "plan.json")
	require.NoError(t, os.WriteFile(path, buf, 0o600))
	return path
}

func TestFakeWorkspaceMarkerRoundTrip(t *testing.T) {
	p := NewPlanDirect()
	p.FakeWorkspace = &FakeWorkspaceMarker{Name: "internal", Host: "https://a.cloud.databricks.com"}
	loaded, err := LoadPlanFromFile(writePlan(t, p))
	require.NoError(t, err)
	assert.Equal(t, p.FakeWorkspace, loaded.FakeWorkspace)
}

func TestFakeWorkspaceMarkerOmittedInRealMode(t *testing.T) {
	buf, err := json.Marshal(NewPlanDirect())
	require.NoError(t, err)
	assert.NotContains(t, string(buf), "fake_workspace")
}

func TestOlderPlanReaderRejectsMarker(t *testing.T) {
	// A CLI that predates the marker decodes plans the same way, into a Plan without the field.
	type olderPlan struct {
		PlanVersion int                   `json:"plan_version,omitempty"`
		CLIVersion  string                `json:"cli_version,omitempty"`
		Plan        map[string]*PlanEntry `json:"plan,omitzero"`
	}
	p := NewPlanDirect()
	p.FakeWorkspace = &FakeWorkspaceMarker{Name: "internal", Host: "https://a.cloud.databricks.com"}
	f, err := os.Open(writePlan(t, p))
	require.NoError(t, err)
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var older olderPlan
	assert.ErrorContains(t, dec.Decode(&older), `unknown field "fake_workspace"`)
}

func TestRefuseFakePlanFile(t *testing.T) {
	t.Setenv(fakeworkspace.EnvVar, "")
	require.NoError(t, os.Unsetenv(fakeworkspace.EnvVar))
	realCtx := t.Context()
	fakeCtx := env.Set(t.Context(), fakeworkspace.EnvVar, "")

	marked := NewPlanDirect()
	marked.FakeWorkspace = &FakeWorkspaceMarker{Name: "internal", Host: "https://a.cloud.databricks.com"}
	markedPath := writePlan(t, marked)
	unmarkedPath := writePlan(t, NewPlanDirect())

	assert.ErrorContains(t, RefuseFakePlanFile(realCtx, markedPath), "cannot be applied to a real workspace")
	assert.NoError(t, RefuseFakePlanFile(realCtx, unmarkedPath))

	// Fake mode compares fake and host later, once the session is open.
	assert.NoError(t, RefuseFakePlanFile(fakeCtx, markedPath))
	assert.NoError(t, RefuseFakePlanFile(fakeCtx, unmarkedPath))

	// An unreadable file is reported where it always was.
	assert.NoError(t, RefuseFakePlanFile(realCtx, filepath.Join(t.TempDir(), "missing.json")))

	// Only the marker is read: a marked plan the full load would reject is refused here too.
	other := filepath.Join(t.TempDir(), "other.json")
	require.NoError(t, os.WriteFile(other, []byte(`{"plan_version": 99, "unknown": 1, "fake_workspace": {"name": "internal", "host": "h"}}`), 0o600))
	assert.ErrorContains(t, RefuseFakePlanFile(realCtx, other), "cannot be applied to a real workspace")

	// A pipe is not read, so the full load still gets all of it.
	if runtime.GOOS == "windows" {
		return
	}
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()
	assert.NoError(t, RefuseFakePlanFile(realCtx, "/dev/fd/"+strconv.Itoa(int(r.Fd()))))
}
