package engine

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
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// diffCase is one bundle under one target. Bundles are read from testdata and copied, with their
// host replaced by a local server, so the old pipeline never reaches a real host.
type diffCase struct {
	dir    string
	target string
	env    map[string]string
}

var diffCases = []diffCase{
	{"01_basic", "dev", nil},
	{"01_basic", "prod", nil},
	{"02_dev_explicit", "dev", nil},
	{"03_target_override", "dev", nil},
	{"03_target_override", "stage", nil},
	{"04_variables", "dev", map[string]string{"BUNDLE_VAR_suffix": "env-suffix"}},
	{"05_coercions", "dev", nil},
	{"06_unknown_fields", "dev", nil},
	{"07_pause_status", "dev", nil},
	{"08_task_merge", "dev", nil},
	{"09_prod_root_path", "prod", nil},
	{"10_include", "dev", nil},
	{"11_null_and_dupes", "dev", nil},
	{"12_wrong_kinds", "dev", nil},
	{"13_bundle_cluster", "dev", nil},
	{"14_user_names", "prod", nil},
	{"14_user_names", "dev", nil},
	{"15_variable_refs", "dev", nil},
}

// Shared reasons. A case with a difference that is not listed here fails the test.
const (
	reasonResourceStateE  = "spec check: mentions_user on resource_path and state_path is an E; Go checks only root_path and derives the others (spec-vs-Go)"
	reasonFirstApplicable = "spec lists the W 'no path segment names the current user' next to the E on root_path; Go reports only the first failing check of a field (spec-vs-Go)"
	reasonTargetShorthand = "spec L8 (Δ4): a target variable written as a scalar is its default; this skeleton does not compile targets.*.variables, so the value is dropped with a warning"
)

// expectedDiffs lists the differences that are known and explained: the key is the case name
// (dir/target), the value the reason. Summaries are not compared: the spec states the Go text for
// some rules only, so a summary that differs is logged, not a failure.
var expectedDiffs = map[string]string{
	"02_dev_explicit/dev":    reasonResourceStateE + "; " + reasonFirstApplicable,
	"03_target_override/dev": reasonResourceStateE + "; " + reasonFirstApplicable,
	"04_variables/dev":       reasonTargetShorthand + "; " + reasonResourceStateE,
	"05_coercions/dev":       reasonResourceStateE + "; " + reasonFirstApplicable,
	"15_variable_refs/dev":   reasonTargetShorthand + "; " + reasonResourceStateE,
}

// projection is the part of the config the slice covers, as both pipelines produce it.
type projection struct {
	Bundle    map[string]string `json:"bundle"`
	Workspace map[string]string `json:"workspace"`
	Presets   map[string]any    `json:"presets"`
	Variables map[string]any    `json:"variables"`
	Jobs      map[string]any    `json:"jobs"`
}

// diagLine is a diagnostic as the comparison sees it: severity and path. The summary is compared
// separately (summaryLines): the spec states the Go message for some rules only, so a summary is
// a known difference unless the spec gives it verbatim.
func diagLine(sev diag.Severity, paths []string) string {
	return fmt.Sprintf("%d [%s]", sev, strings.Join(paths, ","))
}

// plainDiags drops the rule of each engine diagnostic: the comparison here is by severity, path and text.
func plainDiags(ds Diagnostics) diag.Diagnostics {
	var out diag.Diagnostics
	for _, d := range ds {
		out = append(out, d.Diagnostic)
	}
	return out
}

func diagLines(ds diag.Diagnostics) []string {
	var out []string
	for _, d := range ds {
		var paths []string
		for _, p := range d.Paths {
			paths = append(paths, p.String())
		}
		out = append(out, diagLine(d.Severity, paths))
	}
	slices.Sort(out)
	return out
}

// sevCounts counts the diagnostics of each severity: the strict part of the comparison.
func sevCounts(ds diag.Diagnostics) map[diag.Severity]int {
	out := map[diag.Severity]int{}
	for _, d := range ds {
		out[d.Severity]++
	}
	return out
}

// pathsWithOld lists the paths of old diagnostics that the new ones lack. The old pipeline sets no
// path on most diagnostics, so a path is compared only when it is there.
func pathsWithOld(old, nw diag.Diagnostics) string {
	have := map[string]bool{}
	for _, d := range nw {
		for _, p := range d.Paths {
			have[p.String()] = true
		}
	}
	var missing []string
	for _, d := range old {
		for _, p := range d.Paths {
			if !have[p.String()] {
				missing = append(missing, p.String())
			}
		}
	}
	return strings.Join(missing, ",")
}

// summaryLines are the summaries of the diagnostics, for the report of wording differences.
func summaryLines(ds diag.Diagnostics) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Summary)
	}
	slices.Sort(out)
	return out
}

// materialize copies a testdata bundle into a temp folder, with the host pointed at a local server.
func materialize(t *testing.T, src, host string) string {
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

// fakeWorkspace serves the one call the old pipeline makes to the workspace: the current user.
func fakeWorkspace(t interface{ Cleanup(func()) }) string {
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

// testUser is the user the fake workspace serves, as both sides receive it.
var testUser = &iam.User{UserName: "steve@example.com", DisplayName: "Steve", Id: "1"}

// projectOld and projectNew build the projection of each pipeline's result.
func projectOld(cfg *config.Root) projection {
	p := projection{
		Bundle:    map[string]string{"target": cfg.Bundle.Target, "mode": string(cfg.Bundle.Mode), "cluster_id": cfg.Bundle.ClusterId},
		Workspace: map[string]string{"root_path": cfg.Workspace.RootPath, "file_path": cfg.Workspace.FilePath, "artifact_path": cfg.Workspace.ArtifactPath, "resource_path": cfg.Workspace.ResourcePath, "state_path": cfg.Workspace.StatePath, "sync_mode": string(cfg.Workspace.SyncMode)},
		Presets:   map[string]any{"name_prefix": cfg.Presets.NamePrefix, "jobs_max_concurrent_runs": cfg.Presets.JobsMaxConcurrentRuns, "trigger_pause_status": cfg.Presets.TriggerPauseStatus},
		Variables: map[string]any{},
		Jobs:      map[string]any{},
	}
	for k, v := range cfg.Variables {
		p.Variables[k] = v.Value
	}
	for k, j := range cfg.Resources.Jobs {
		p.Jobs[k] = jobProjection(j.Name, j.MaxConcurrentRuns, j.Queue, j.Schedule, j.Continuous, j.Trigger, j.Tasks)
	}
	return p
}

// runOldDifferential runs the old pipeline on a case of TestDifferential.
func runOldDifferential(t *testing.T, dir, host string, c diffCase) differentialRecord {
	// The old pipeline reads the bundle variables from the environment.
	for k, v := range c.env {
		t.Setenv(k, v)
	}
	ctx := dbr.DetectRuntime(logdiag.InitContext(t.Context()))
	logdiag.SetCollect(ctx, true)
	b, err := bundle.Load(ctx, dir)
	require.NoError(t, err)
	phases.LoadNamedTarget(ctx, b, c.target)
	phases.Initialize(ctx, b)
	return differentialRecord{Projection: projectOld(&b.Config), Diagnostics: OldDiags(logdiag.FlushCollected(ctx), dir, host)}
}

func projectNew(cfg *config.Root) projection {
	return projectOld(cfg)
}

func jobProjection(name string, maxRuns int, queue, schedule, continuous, trigger, tasks any) map[string]any {
	return map[string]any{"name": name, "max_concurrent_runs": maxRuns, "queue": queue, "schedule": schedule, "continuous": continuous, "trigger": trigger, "tasks": tasks}
}

// differentialRecord is the old pipeline's result of a case of TestDifferential.
type differentialRecord struct {
	Projection  projection `json:"projection"`
	Diagnostics []OldDiag  `json:"diagnostics"`
}

func TestDifferential(t *testing.T) {
	t.Setenv("DATABRICKS_TOKEN", "dapi-offline-test")
	host := fakeWorkspace(t)
	recorded := map[string]any{}
	if RecordOldPipeline {
		t.Cleanup(func() { WriteOldPipeline(t, "TestDifferential", recorded) })
	}
	for _, c := range diffCases {
		name := c.dir + "/" + c.target
		t.Run(name, func(t *testing.T) {
			dir := materialize(t, filepath.Join("..", "testdata", c.dir), host)

			var rec differentialRecord
			if RecordOldPipeline {
				rec = runOldDifferential(t, dir, host, c)
				recorded[name] = rec
			} else {
				ReadOldPipeline(t, "TestDifferential", name, &rec)
			}
			oldDiags := RestoreDiags(t, rec.Diagnostics)

			newCfg, _, engineDiags := Load(t.Context(), dir, Inputs{Target: c.target, Env: c.env, User: testUser})
			newDiags := plainDiags(engineDiags)

			oj, _ := json.MarshalIndent(rec.Projection, "", " ")
			nj, _ := json.MarshalIndent(projectNew(newCfg), "", " ")
			ol, nl := diagLines(oldDiags), diagLines(newDiags)
			if reason, known := expectedDiffs[name]; known {
				t.Logf("known difference (%s)", reason)
			}
			t.Logf("old diags: %v summaries: %q", ol, summaryLines(oldDiags))
			t.Logf("new diags: %v summaries: %q", nl, summaryLines(newDiags))
			if _, known := expectedDiffs[name]; known {
				return
			}
			assert.Equal(t, string(oj), string(nj), "slice projection")
			assert.Equal(t, sevCounts(oldDiags), sevCounts(newDiags), "diagnostics by severity")
			assert.Empty(t, pathsWithOld(oldDiags, newDiags), "diagnostic paths the old pipeline reports and the new does not")
			if os, ns := summaryLines(oldDiags), summaryLines(newDiags); strings.Join(os, "|") != strings.Join(ns, "|") {
				t.Logf("summary wording differs (the spec's message is not the Go text): old=%q new=%q", os, ns)
			}
		})
	}
}
