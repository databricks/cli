package deployplan

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/libs/fakeworkspace"
)

// FakeWorkspaceMarker is set on a plan made in fake workspace mode. It names the fake and the
// workspace the fake stood in for, so that the plan is never applied anywhere else. An older CLI
// rejects the unknown field when it loads the plan.
type FakeWorkspaceMarker struct {
	// Name is the mode's name: the built-in fake or an external one.
	Name string `json:"name"`

	// Host is the workspace the fake stood in for.
	Host string `json:"host"`
}

// CurrentFakeWorkspaceMarker returns the marker of plans made or applied by this command: nil
// outside fake workspace mode, otherwise the marker of s, the fake the bundle talks to. The mode
// comes from the environment, so that a missing session fails instead of producing an unmarked
// plan.
func CurrentFakeWorkspaceMarker(ctx context.Context, s *fakeworkspace.Session) (*FakeWorkspaceMarker, error) {
	if !fakeworkspace.GetMode(ctx).Enabled {
		return nil, nil
	}
	if s == nil {
		return nil, errors.New("fake workspace mode: the bundle has no fake workspace")
	}
	return &FakeWorkspaceMarker{Name: s.Mode.Name, Host: s.Identity.Host}, nil
}

// RefuseFakePlanFile rejects, outside fake workspace mode and before the bundle is loaded, a plan
// file made in fake workspace mode. Loading the bundle runs its scripts, which could act on the
// real workspace before a later refusal. A file that cannot be loaded passes: loading it again
// later reports the error where it always has. Everything else is checked by CheckFakeWorkspace
// once the fake is open.
func RefuseFakePlanFile(ctx context.Context, path string) error {
	if fakeworkspace.GetMode(ctx).Enabled {
		return nil
	}
	if plan, err := LoadPlanFromFile(path); err == nil {
		return plan.CheckFakeWorkspace(nil)
	}
	return nil
}

// CheckFakeWorkspace rejects a plan that was not made where it is about to be applied. current is
// the marker of this command: nil outside fake workspace mode.
func (p *Plan) CheckFakeWorkspace(current *FakeWorkspaceMarker) error {
	made := p.FakeWorkspace
	switch {
	case made == nil && current == nil:
		return nil
	case current == nil:
		return fmt.Errorf("this plan was made in fake workspace mode (fake %q standing in for %s) and cannot be applied to a real workspace", made.Name, made.Host)
	case made == nil:
		return fmt.Errorf("this plan was not made in fake workspace mode and cannot be applied to fake %q standing in for %s; run 'bundle plan' again", current.Name, current.Host)
	case made.Name != current.Name || fakeworkspace.HostKey(made.Host) != fakeworkspace.HostKey(current.Host):
		return fmt.Errorf("this plan was made for fake %q standing in for %s, not for fake %q standing in for %s; run 'bundle plan' again", made.Name, made.Host, current.Name, current.Host)
	default:
		return nil
	}
}
