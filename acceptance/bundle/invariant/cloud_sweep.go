package invariant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/env"
)

// A cloud run of the suites leaves objects behind when a bug creates something no state records or
// a subtest fails before its destroy. The sweepers delete them by listing the workspace and
// matching a marker in the object's name, never by bundle state: the state is what such a bug
// loses. Every name a config gives carries $UNIQUE_NAME, which on a by-hand cloud run starts with
// the batch's marker (see INVARIANT_CLOUD_BATCH_ID in acceptance/invariant_cloud_test.go), so a
// sweep by the batch's marker or by a subtest's unique name finds exactly what it created.

// CloudDryRunEnv makes the cloud sweeps only list what they would delete, for a canary batch.
const CloudDryRunEnv = "INVARIANT_CLOUD_DRY_RUN"

// SweepAPI sends a workspace REST request and decodes a JSON response into out, if out is not
// nil. The sweepers use it through the variant's CLI (CLIAPI) or an SDK client.
type SweepAPI interface {
	Do(ctx context.Context, method, path string, query url.Values, body, out any) error
}

// CLIAPI is SweepAPI through the variant's CLI, against the fake server or a workspace.
type CLIAPI struct{ V Variant }

func (a CLIAPI) Do(_ context.Context, method, path string, query url.Values, body, out any) error {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	args := []string{"api", strings.ToLower(method), path}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		args = append(args, "--json", string(raw))
	}
	stdout, stderr, err := a.V.RunCLI(args...)
	if err != nil {
		return fmt.Errorf("%s %s: %w\n%s", method, path, err, stderr)
	}
	if out == nil || strings.TrimSpace(stdout) == "" {
		return nil
	}
	return json.Unmarshal([]byte(stdout), out)
}

// SweptObject is an object a sweeper found: what it deletes it by, and the name it matched.
type SweptObject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sweeper struct {
	// list returns the type's objects whose name contains substr. It filters on the server where
	// the API can, so a list doesn't page through a whole shared workspace.
	list func(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error)
	// remove deletes an object for good. Where the plain delete only trashes it and the trashed
	// object keeps a name or quota taken, it purges it too.
	remove func(ctx context.Context, api SweepAPI, o SweptObject) error
}

// SweepOrder lists the types with a sweeper, children first: a job before the cluster policy it
// uses, a volume before its schema, a schema before its catalog, the bundle's files last.
var SweepOrder = []string{
	"jobs",
	"pipelines",
	"apps",
	"dashboards",
	"model_serving_endpoints",
	"clusters",
	"instance_pools",
	"cluster_policies",
	"sql_warehouses",
	"experiments",
	"models",
	"registered_models",
	"volumes",
	"schemas",
	"catalogs",
	"secret_scopes",
	BundleFilesType,
}

// BundleFilesType names the bundle's own workspace files in SweepOrder and SweepCounts. It is no
// resource type.
const BundleFilesType = "bundle_files"

// cloudSweepers holds a sweeper for each type in SweepOrder.
var cloudSweepers = map[string]sweeper{
	"jobs":      {list: listJobs, remove: postID("/api/2.2/jobs/delete", "job_id", true)},
	"pipelines": {list: listPipelines, remove: deletePath("/api/2.0/pipelines/")},
	// An app stays DELETING for minutes, and keeps counting toward the workspace's app limit.
	"apps":       {list: listPaged("/api/2.0/apps", "apps", "name", "name", nil), remove: deletePath("/api/2.0/apps/")},
	"dashboards": {list: listDashboards, remove: removeDashboard},
	"model_serving_endpoints": {
		list:   listPaged("/api/2.0/serving-endpoints", "endpoints", "name", "name", nil),
		remove: deletePath("/api/2.0/serving-endpoints/"),
	},
	// A deleted cluster is only terminated, and stays listed for 30 days; permanent-delete removes it.
	"clusters": {
		list:   listPaged("/api/2.1/clusters/list", "clusters", "cluster_name", "cluster_id", nil),
		remove: postID("/api/2.1/clusters/permanent-delete", "cluster_id", false),
	},
	"instance_pools": {
		list:   listPaged("/api/2.0/instance-pools/list", "instance_pools", "instance_pool_name", "instance_pool_id", nil),
		remove: postID("/api/2.0/instance-pools/delete", "instance_pool_id", false),
	},
	"cluster_policies": {
		list:   listPaged("/api/2.0/policies/clusters/list", "policies", "name", "policy_id", nil),
		remove: postID("/api/2.0/policies/clusters/delete", "policy_id", false),
	},
	"sql_warehouses": {
		list:   listPaged("/api/2.0/sql/warehouses", "warehouses", "name", "id", nil),
		remove: deletePath("/api/2.0/sql/warehouses/"),
	},
	"experiments": {list: listExperiments, remove: removeExperiment},
	"models":      {list: listModels, remove: deleteQuery("/api/2.0/mlflow/registered-models/delete", "name")},
	// The configs create UC models and volumes in main.default; those in a test schema go with it.
	"registered_models": {
		list:   listPaged("/api/2.1/unity-catalog/models", "registered_models", "name", "full_name", ucDefaultSchema),
		remove: deletePath("/api/2.1/unity-catalog/models/"),
	},
	"volumes": {
		list:   listPaged("/api/2.1/unity-catalog/volumes", "volumes", "name", "full_name", ucDefaultSchema),
		remove: deletePath("/api/2.1/unity-catalog/volumes/"),
	},
	"schemas": {
		list:   listPaged("/api/2.1/unity-catalog/schemas", "schemas", "name", "full_name", url.Values{"catalog_name": {"main"}}),
		remove: deleteForce("/api/2.1/unity-catalog/schemas/"),
	},
	"catalogs": {
		list:   listPaged("/api/2.1/unity-catalog/catalogs", "catalogs", "name", "name", nil),
		remove: deleteForce("/api/2.1/unity-catalog/catalogs/"),
	},
	"secret_scopes": {
		list:   listPaged("/api/2.0/secrets/scopes/list", "scopes", "name", "name", nil),
		remove: postID("/api/2.0/secrets/scopes/delete", "scope", false),
	},
	BundleFilesType: {list: listBundleFiles, remove: removeWorkspacePath},
}

// CloudSkipped names, for each resource type without a sweeper, why. A config that has one doesn't
// run on cloud (cloudSweepable).
var CloudSkipped = map[string]string{
	"alerts":                       "no sweeper yet",
	"data_quality_monitors":        "no sweeper yet",
	"database_catalogs":            "no sweeper yet",
	"database_instances":           "no sweeper yet",
	"external_locations":           "no sweeper yet",
	"feature_specs":                "no sweeper yet",
	"features":                     "no sweeper yet",
	"genie_agents":                 "no sweeper yet",
	"genie_spaces":                 "no sweeper yet",
	"internal_immutable_snapshots": "an internal upload of the bundle's files that no config creates",
	"job_runs":                     "no sweeper yet",
	"materialization_sets":         "no sweeper yet",
	"mcp_services":                 "no sweeper yet",
	"model_provider_services":      "no sweeper yet",
	"model_services":               "no sweeper yet",
	"postgres_branches":            "no sweeper yet",
	"postgres_catalogs":            "no sweeper yet",
	"postgres_data_apis":           "no sweeper yet",
	"postgres_databases":           "no sweeper yet",
	"postgres_endpoints":           "no sweeper yet",
	"postgres_projects":            "no sweeper yet",
	"postgres_roles":               "no sweeper yet",
	"postgres_snapshot_schedules":  "no sweeper yet",
	"postgres_synced_tables":       "no sweeper yet",
	"quality_monitors":             "no sweeper yet",
	"secrets":                      "no sweeper yet",
	"synced_database_tables":       "no sweeper yet",
	"vector_search_endpoints":      "no sweeper yet",
	"vector_search_indexes":        "no sweeper yet",
	"zero_ops_agents":              "no sweeper yet",
}

// cloudSweepable reports whether every resource in the plan has a sweeper, and names the first
// one that hasn't.
func cloudSweepable(plan interruptedPlan) (bool, string) {
	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		if t := resourceType(key); t != "" && cloudSweepers[t].list == nil {
			return false, key
		}
	}
	return true, ""
}

// CloudSweepable reports whether every resource the config plans has a cloud sweeper.
func CloudSweepable(v Variant) bool {
	ok, _ := cloudSweepable(decodeInterruptedPlan(v.T(), v.MustCLI("bundle", "plan", "-o", "json")))
	return ok
}

// ForgetDeploy makes the next deploy of the variant's bundle start from nothing, as one that lost
// both the local and the remote state.
func ForgetDeploy(v Variant) {
	clearBundleDir(v)
	v.RenderConfig()
	// Every config names its bundle test-bundle-$UNIQUE_NAME, and deploys to the default target.
	v.MustCLI("workspace", "delete", "--recursive", "/Workspace/Users/"+v.CurrentUser()+"/.bundle/test-bundle-"+v.UniqueName()+"/default/state")
}

// SweepCounts is how many matching objects of each type a sweep found before it deleted and after.
type SweepCounts struct {
	Before map[string]int `json:"before"`
	After  map[string]int `json:"after"`
	// Leftovers are what the sweep still found after deleting, by type.
	Leftovers map[string][]SweptObject `json:"leftovers,omitempty"`
}

// Sweep deletes the objects of types (of all of SweepOrder if nil, the bundle's files always)
// whose name contains substr and satisfies match. A list that fails is reported in the returned
// error, after the other types are swept. Until each one is gone, up to wait, it lists
// again and deletes what is still there: an app refuses a delete for up to 20 minutes after it
// last changed state, and an app or pipeline delete finishes later. It returns what it found
// before and after. With dryRun it only lists.
func Sweep(ctx context.Context, api SweepAPI, types []string, substr string, match func(name string) bool, dryRun bool, wait time.Duration, logf func(string, ...any)) (SweepCounts, error) {
	counts := SweepCounts{Before: map[string]int{}, After: map[string]int{}}
	order := SweepOrder
	if types != nil {
		order = slices.DeleteFunc(slices.Clone(SweepOrder), func(t string) bool { return t != BundleFilesType && !slices.Contains(types, t) })
	}
	deadline := time.Now().Add(wait)
	var errs []error
	for _, t := range order {
		for attempt := 0; ; attempt++ {
			found, err := listMatching(ctx, api, t, substr, match)
			if err != nil {
				// The other types are still swept: one type's API being off, say the legacy
				// model registry, mustn't leave the rest behind.
				errs = append(errs, err)
				break
			}
			if attempt == 0 {
				counts.Before[t] = len(found)
			}
			counts.After[t] = len(found)
			// Every type gets one round of deletes, also after the deadline went by on an
			// earlier type.
			if len(found) == 0 || dryRun || (attempt > 0 && time.Now().After(deadline)) {
				if len(found) > 0 {
					if counts.Leftovers == nil {
						counts.Leftovers = map[string][]SweptObject{}
					}
					counts.Leftovers[t] = found
				}
				if dryRun {
					for _, o := range found {
						logf("sweep: dry run: would delete %s %s %q", t, o.ID, o.Name)
					}
				}
				break
			}
			if attempt > 0 {
				time.Sleep(pollInterval)
			}
			for _, o := range found {
				if attempt == 0 {
					logf("sweep: delete %s %s %q", t, o.ID, o.Name)
				}
				// A delete of what is already gone fails; the next list decides.
				if err := cloudSweepers[t].remove(ctx, api, o); err != nil {
					logf("sweep: delete %s %s: %s", t, o.ID, err)
				}
			}
		}
	}
	return counts, errors.Join(errs...)
}

// pollInterval is how long Sweep waits between lists of a type whose objects aren't gone yet.
var pollInterval = 15 * time.Second

func listMatching(ctx context.Context, api SweepAPI, t, substr string, match func(string) bool) ([]SweptObject, error) {
	found, err := cloudSweepers[t].list(ctx, api, substr)
	if err != nil {
		return nil, fmt.Errorf("sweep: list %s: %w", t, err)
	}
	return slices.DeleteFunc(found, func(o SweptObject) bool { return !match(o.Name) }), nil
}

// sweepSubtest deletes what a cloud subtest may have left behind of the types in plan: whatever
// has the subtest's unique name. A leftover fails the subtest.
func sweepSubtest(v Variant, plan interruptedPlan) {
	t := v.T()
	// Not nil, which Sweep takes for every type: a plan without resources leaves the bundle's files.
	types := make([]string, 0, len(plan.Plan))
	for key := range plan.Plan {
		if rt := resourceType(key); rt != "" && !slices.Contains(types, rt) {
			types = append(types, rt)
		}
	}
	marker := v.UniqueName()
	// The subtest's context is canceled before its cleanups run.
	ctx := context.WithoutCancel(t.Context())
	dryRun := env.Get(ctx, CloudDryRunEnv) != ""
	counts, err := Sweep(ctx, CLIAPI{V: v}, types, marker, func(name string) bool { return strings.Contains(name, marker) }, dryRun, 30*time.Minute, t.Logf)
	if err != nil {
		t.Errorf("%s", err)
		return
	}
	if dryRun {
		return
	}
	for _, typ := range slices.Sorted(maps.Keys(counts.Leftovers)) {
		t.Errorf("sweep: %d %s left after the sweep: %v", len(counts.Leftovers[typ]), typ, counts.Leftovers[typ])
	}
}

// CountLimited returns how many objects of a limited type the workspace has, a cluster only when
// not terminated: a terminated one stays listed for 30 days but runs nothing.
func CountLimited(ctx context.Context, api SweepAPI, typ string) (int, error) {
	if typ != "clusters" {
		found, err := cloudSweepers[typ].list(ctx, api, "")
		return len(found), err
	}
	n := 0
	q := url.Values{}
	for {
		var page struct {
			Clusters []struct {
				State string `json:"state"`
			} `json:"clusters"`
			NextPageToken string `json:"next_page_token"`
		}
		if err := api.Do(ctx, "GET", "/api/2.1/clusters/list", q, nil, &page); err != nil {
			return 0, err
		}
		for _, c := range page.Clusters {
			if c.State != "TERMINATED" {
				n++
			}
		}
		if page.NextPageToken == "" {
			return n, nil
		}
		q.Set("page_token", page.NextPageToken)
	}
}

// resourceType returns the type of a resource key such as resources.jobs.foo, or "" for the
// permissions and grants of a resource, which go with it.
func resourceType(key string) string {
	parts := strings.Split(key, ".")
	if len(parts) != 3 || parts[0] != "resources" {
		return ""
	}
	return parts[1]
}
