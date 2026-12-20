package engine_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A hand-written step is checked three ways on the bundles of testdata: against the old pipeline
// (the result must be equal), and against the reference interpreter, which runs the rules the step
// claims as the spec writes them. Where the spec and Go differ the step follows Go, and the
// difference is stated here as an edit of the spec text (specFixes): with the edits, the interpreter
// and the step must agree. An edit whose text is no longer in the spec fails the test, so the list
// does not outlive the spec bug it describes.

type stepCase struct {
	dir, target string
}

var permissionCases = []stepCase{
	{"16_permissions", "dev"},
	{"16_permissions", "prod"},
	{"16_permissions", "shared"},
	{"17_run_as", "me"},
	{"17_run_as", "other"},
	{"17_run_as", "group"},
	{"17_run_as", "two"},
	{"18_legacy_run_as", "other"},
	{"18_legacy_run_as", "me"},
}

// specFixes are the places where the spec differs from Go and the steps follow Go.
var specFixes = []struct{ old, fixed, why string }{
	{
		old:   "permission_result(., type, permissions, me)",
		fixed: "permission_result(., type, permissions, user)",
		why: "owner_fix and secret_owner read u.user_name, but me is workspace.current_user, whose field is userName: " +
			"as written no owner entry is ever added. Go fix_permissions.go reads CurrentUser.UserName.",
	},
	{
		old:   `t == "secret_scopes" ? sorted_by_secret_key(max_level_per_principal(secret_owner(with_bundle(legacy_owner(l, t), t, bundle), u)))`,
		fixed: `t == "secret_scopes" ? with_bundle(legacy_owner(l, t), t, bundle)`,
		why: "Go SecretScopeFixups (the MANAGE entry of the deployer, one entry per principal, the sort) runs in the plan phase " +
			"(bundle/phases/plan.go), not in initialize: at the end of initialize a secret scope has only the top-level entries added.",
	},
}

// fixedSpec is the spec with specFixes applied.
func fixedSpec(t *testing.T) string {
	buf, err := os.ReadFile(filepath.Join("..", "initialize.dspec"))
	require.NoError(t, err)
	spec := string(buf)
	for _, f := range specFixes {
		require.Equal(t, 1, strings.Count(spec, f.old), "the spec no longer has %q: drop this fix (%s)", f.old, f.why)
		spec = strings.Replace(spec, f.old, f.fixed, 1)
	}
	return spec
}

var stepUser = &iam.User{UserName: "steve@example.com", DisplayName: "Steve", Id: "1"}

func stepWorkspace(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.0/preview/scim/v2/Me" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"userName":"steve@example.com","displayName":"Steve","id":"1"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func stepBundle(t *testing.T, name, host string) string {
	src := filepath.Join("..", "testdata", name)
	dst := t.TempDir()
	entries, err := os.ReadDir(src)
	require.NoError(t, err)
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		require.NoError(t, err)
		out := strings.ReplaceAll(string(b), "https://acme.test", host)
		require.NoError(t, os.WriteFile(filepath.Join(dst, e.Name()), []byte(out), 0o644))
	}
	return dst
}

// permissionFields are the fields the permission steps write, of a config as JSON: the top-level
// permissions and run_as, and those of every resource.
func permissionFields(t *testing.T, cfg any) map[string]any {
	buf, err := json.Marshal(cfg)
	require.NoError(t, err)
	var root map[string]any
	require.NoError(t, json.Unmarshal(buf, &root))
	out := map[string]any{}
	for _, f := range []string{"permissions", "run_as"} {
		if v, ok := root[f]; ok {
			out[f] = v
		}
	}
	groups, _ := root["resources"].(map[string]any)
	for typ, g := range groups {
		all, _ := g.(map[string]any)
		for key, r := range all {
			fields, _ := r.(map[string]any)
			for _, f := range []string{"permissions", "run_as"} {
				if v, ok := fields[f]; ok {
					out["resources."+typ+"."+key+"."+f] = v
				}
			}
		}
	}
	return out
}

// permissionDiags are the diagnostics of the permission steps, as "severity: summary" lines.
func permissionDiags(ds diag.Diagnostics) []string {
	var out []string
	for _, d := range ds {
		if strings.Contains(d.Summary, "run_as") || strings.Contains(d.Summary, "permission") || strings.Contains(d.Summary, "writable by all workspace users") {
			out = append(out, fmt.Sprintf("%d: %s", d.Severity, d.Summary))
		}
	}
	slices.Sort(out)
	return out
}

// fieldDiffs lists the fields whose values differ, one line per field.
func fieldDiffs(want, got map[string]any) []string {
	keys := map[string]bool{}
	for k := range want {
		keys[k] = true
	}
	for k := range got {
		keys[k] = true
	}
	var out []string
	for k := range keys {
		w, _ := json.Marshal(want[k])
		g, _ := json.Marshal(got[k])
		if string(w) != string(g) {
			out = append(out, fmt.Sprintf("%s: want %s got %s", k, w, g))
		}
	}
	slices.Sort(out)
	return out
}

func TestPermissionStepsThreeWay(t *testing.T) {
	t.Setenv("DATABRICKS_TOKEN", "dapi-offline-test")
	host := stepWorkspace(t)
	spec := fixedSpec(t)
	for _, c := range permissionCases {
		name := c.dir + "/" + c.target
		t.Run(name, func(t *testing.T) {
			dir := stepBundle(t, c.dir, host)
			in := engine.Inputs{Target: c.target, Host: host, User: stepUser}

			ctx := dbr.DetectRuntime(logdiag.InitContext(t.Context()))
			logdiag.SetCollect(ctx, true)
			b, err := bundle.Load(ctx, dir)
			require.NoError(t, err)
			phases.LoadNamedTarget(ctx, b, c.target)
			phases.Initialize(ctx, b)
			oldDiags := logdiag.FlushCollected(ctx)

			cfg, _, engineDiags := engine.Load(t.Context(), dir, in)
			var newDiags diag.Diagnostics
			for _, d := range engineDiags {
				// a warning the spec adds on purpose has no counterpart in the old pipeline
				if d.Rule.Marker == "" {
					newDiags = append(newDiags, d.Diagnostic)
				}
			}
			assert.Equal(t, permissionDiags(oldDiags), permissionDiags(newDiags), "diagnostics: old pipeline and engine")
			if !oldDiags.HasError() {
				assert.Empty(t, fieldDiffs(permissionFields(t, &b.Config), permissionFields(t, cfg)), "old pipeline (want) and engine (got)")
			}

			it, err := interp.New(spec, dir, engine.StageInit, in)
			require.NoError(t, err)
			tree, _ := it.Output()
			if oldDiags.HasError() {
				return
			}
			assert.Empty(t, fieldDiffs(permissionFields(t, tree), permissionFields(t, cfg)), "interpreter (want) and engine (got)")
		})
	}
}
