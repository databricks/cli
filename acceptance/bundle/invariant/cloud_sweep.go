package invariant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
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
	// listSince replaces list for a type whose list can't filter by name and would page through
	// all the workspace has: it lists only what started since then (SweepOptions.Since).
	listSince func(ctx context.Context, api SweepAPI, substr string, since time.Time) ([]SweptObject, error)
	// remove deletes an object for good. Where the plain delete only trashes it and the trashed
	// object keeps a name or quota taken, it purges it too.
	remove func(ctx context.Context, api SweepAPI, o SweptObject) error
}

// lists reports whether the sweeper can find the type's objects, with list or listSince.
func (s sweeper) lists() bool { return s.list != nil || s.listSince != nil }

// SweepOrder lists the types with a sweeper, children first: a job before the cluster policy it
// uses, a volume before its schema, a schema before its catalog, the bundle's files last.
var SweepOrder = []string{
	"zero_ops_agents",
	"job_runs",
	"jobs",
	"pipelines",
	"apps",
	"dashboards",
	"model_serving_endpoints",
	"vector_search_indexes",
	"vector_search_endpoints",
	"clusters",
	"instance_pools",
	"cluster_policies",
	"sql_warehouses",
	"experiments",
	"models",
	"registered_models",
	"model_provider_services",
	"secrets",
	"volumes",
	"materialization_sets",
	"features",
	"schemas",
	"catalogs",
	"postgres_projects",
	"secret_scopes",
	BundleFilesType,
}

// BundleFilesType names the bundle's own workspace files in SweepOrder and SweepCounts. It is no
// resource type.
const BundleFilesType = "bundle_files"

// cloudSweepers holds a sweeper for each type in SweepOrder.
var cloudSweepers = map[string]sweeper{
	// A deleted job's runs stay, an active one running (seen on AWS, 2027-01-02).
	"job_runs":  {listSince: listJobRuns, remove: removeJobRun},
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
		list:   listMainSchemas,
		remove: deleteForce("/api/2.1/unity-catalog/schemas/"),
	},
	"catalogs": {
		list:   listPaged("/api/2.1/unity-catalog/catalogs", "catalogs", "name", "name", nil),
		remove: deleteForce("/api/2.1/unity-catalog/catalogs/"),
	},
	// A config may leave the agent's id to the backend, so the marker is only in its display name.
	"zero_ops_agents": {
		list:   listPaged("/api/zero-ops/v1/agents", "zero_ops_agents", "display_name", "name", nil),
		remove: deleteName("/api/zero-ops/v1/", nil),
	},
	"vector_search_indexes": {list: listVectorSearchIndexes, remove: deletePath("/api/2.0/vector-search/indexes/")},
	"vector_search_endpoints": {
		list:   listPaged("/api/2.0/vector-search/endpoints", "endpoints", "name", "name", nil),
		remove: deletePath("/api/2.0/vector-search/endpoints/"),
	},
	"model_provider_services": {
		list:   listPaged("/api/2.1/unity-catalog/model-provider-services", "model_provider_services", "name", "name", url.Values{"parent": {"schemas/main.default"}}),
		remove: deleteName("/api/2.1/unity-catalog/", nil),
	},
	"secrets": {
		list:   listPaged("/api/2.1/unity-catalog/secrets", "secrets", "name", "full_name", ucDefaultSchema),
		remove: deletePath("/api/2.1/unity-catalog/secrets/"),
	},
	// Deleting a set deletes its materialized features and the jobs they run (AWS, 2026-12).
	"materialization_sets": {list: listMaterializationSets, remove: deletePath("/api/2.0/feature-engineering/materialization-sets/")},
	"features":             {list: listFeatures, remove: deletePath("/api/2.0/feature-engineering/features/")},
	// A deleted project is only soft-deleted for 7 days, which keeps its id taken: a create of the
	// same id fails until a delete with purge (AWS, 2026-12). The list shows it with show_deleted.
	"postgres_projects": {
		list:   listPaged("/api/2.0/postgres/projects", "projects", "name", "name", url.Values{"show_deleted": {"true"}, "page_size": {"100"}}),
		remove: deleteName("/api/2.0/postgres/", url.Values{"purge": {"true"}}),
	},
	"secret_scopes": {
		list:   listPaged("/api/2.0/secrets/scopes/list", "scopes", "name", "name", nil),
		remove: postID("/api/2.0/secrets/scopes/delete", "scope", false),
	},
	BundleFilesType: {list: listBundleFiles, remove: removeWorkspacePath},
}

// sweptWith names, for a type that goes with another, that type: a postgres snapshot schedule is a
// setting of a branch, which a project's purge deletes, and a feature spec is a UC function, which
// a schema's force delete drops (AWS, 2026-12). The configs put their feature specs in a schema
// of their own, named after the variant.
var sweptWith = map[string]string{
	"feature_specs":               "schemas",
	"postgres_snapshot_schedules": "postgres_projects",
}

// sweeperType returns the type whose sweeper deletes typ's objects.
func sweeperType(typ string) string {
	if parent, ok := sweptWith[typ]; ok {
		return parent
	}
	return typ
}

// CloudSkipped names, for each resource type without a sweeper, why. A config that has one doesn't
// run on cloud (cloudUnsweepable).
var CloudSkipped = map[string]string{
	"alerts":                "no sweeper yet",
	"data_quality_monitors": "no sweeper yet",
	"database_catalogs":     "no sweeper yet",
	"database_instances":    "no sweeper yet",
	"external_locations":    "no sweeper yet",
	// A trashed space or agent is no longer listed, and has no purge: a second delete does nothing,
	// purge=true is refused, and it has no workspace object to delete (AWS, 2026-12).
	"genie_agents":                 "a delete only trashes it, with no purge",
	"genie_spaces":                 "a delete only trashes it, with no purge",
	"internal_immutable_snapshots": "an internal upload of the bundle's files that no config creates",
	"mcp_services":                 "no sweeper yet",
	"model_services":               "no sweeper yet",
	"postgres_branches":            "no sweeper yet",
	"postgres_catalogs":            "no sweeper yet",
	"postgres_data_apis":           "no sweeper yet",
	"postgres_databases":           "no sweeper yet",
	"postgres_endpoints":           "no sweeper yet",
	"postgres_roles":               "no sweeper yet",
	"postgres_synced_tables":       "no sweeper yet",
	"quality_monitors":             "no sweeper yet",
	"synced_database_tables":       "no sweeper yet",
}

// SweepCounts is how many matching objects of each type a sweep found before it deleted and after.
type SweepCounts struct {
	Before map[string]int `json:"before"`
	After  map[string]int `json:"after"`
	// Leftovers are what the sweep still found after deleting, by type.
	Leftovers map[string][]SweptObject `json:"leftovers,omitempty"`
}

// SweepOptions are what Sweep deletes and how long it waits.
type SweepOptions struct {
	// Types are the types to sweep, nil for all of SweepOrder. The bundle's files are always swept.
	Types []string
	// Substr is what the name has; Match, if not nil, must also accept it.
	Substr string
	Match  func(name string) bool
	// Since is the earliest the swept objects were made, such as the start of the batch or of the
	// subtest, for the types with listSince. Zero is any time, for a sweep of old batches.
	Since time.Time
	// DryRun only lists.
	DryRun bool
	// Wait is how long Sweep keeps deleting what is still there, Poll how long it waits before it
	// lists again.
	Wait, Poll time.Duration
	Logf       func(format string, args ...any)
}

// CloudPoll is the Poll for a real workspace, where an app or pipeline delete finishes later.
const CloudPoll = 15 * time.Second

// Sweep deletes the objects whose name has opts.Substr. Until each one is gone, up to opts.Wait,
// it lists again and deletes what is still there: an app refuses a delete for up to 20 minutes
// after it last changed state, and an app or pipeline delete finishes later. Every type gets one
// round of deletes, even after the wait ran out on an earlier one. A list that fails listAttempts
// times is reported in the returned error, after the other types are swept. It returns what it found before and
// after.
func Sweep(ctx context.Context, api SweepAPI, opts SweepOptions) (SweepCounts, error) {
	types, substr, dryRun, logf := opts.Types, opts.Substr, opts.DryRun, opts.Logf
	match := opts.Match
	if match == nil {
		match = func(string) bool { return true }
	}
	counts := SweepCounts{Before: map[string]int{}, After: map[string]int{}}
	order := SweepOrder
	if types != nil {
		order = slices.DeleteFunc(slices.Clone(SweepOrder), func(t string) bool { return t != BundleFilesType && !slices.Contains(types, t) })
	}
	deadline := time.Now().Add(opts.Wait)
	var errs []error
	for _, t := range order {
		for attempt := 0; ; attempt++ {
			found, err := listMatching(ctx, api, t, substr, opts.Since, match, logf, opts.Poll)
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
			for _, o := range found {
				if attempt == 0 {
					logf("sweep: delete %s %s %q", t, o.ID, o.Name)
				}
				// A delete of what is already gone fails; the next list decides.
				if err := cloudSweepers[t].remove(ctx, api, o); err != nil {
					logf("sweep: delete %s %s: %s", t, o.ID, err)
				}
			}
			// The next list waits, so a delete that finishes in the background, such as an app's,
			// has time to.
			time.Sleep(opts.Poll)
		}
	}
	return counts, errors.Join(errs...)
}

// listAttempts is how many times a list is tried: a list can fail while other runs delete their own
// objects, as Unity Catalog's model list does on a model deleted midway.
const listAttempts = 3

func listMatching(ctx context.Context, api SweepAPI, t, substr string, since time.Time, match func(string) bool, logf func(string, ...any), poll time.Duration) ([]SweptObject, error) {
	found, err := retryList(ctx, t, logf, poll, func() ([]SweptObject, error) {
		if s := cloudSweepers[t]; s.listSince != nil {
			return s.listSince(ctx, api, substr, since)
		}
		return cloudSweepers[t].list(ctx, api, substr)
	})
	if err != nil {
		return nil, fmt.Errorf("sweep: %w", err)
	}
	return slices.DeleteFunc(found, func(o SweptObject) bool { return !match(o.Name) }), nil
}

// retryList calls list until it succeeds, listAttempts times at most, poll apart, and not after ctx
// is done. It logs each failed attempt.
func retryList[T any](ctx context.Context, t string, logf func(string, ...any), poll time.Duration, list func() (T, error)) (T, error) {
	for i := 1; ; i++ {
		v, err := list()
		if err == nil {
			return v, nil
		}
		if i == listAttempts || ctx.Err() != nil {
			return v, fmt.Errorf("list %s, after %d attempts: %w", t, i, err)
		}
		logf("sweep: list %s, attempt %d: %s", t, i, err)
		select {
		case <-ctx.Done():
			// The list's own error, not the canceled context's of one more try.
			return v, fmt.Errorf("list %s, after %d attempts: %w", t, i, err)
		case <-time.After(poll):
		}
	}
}

// CountLimited returns how many objects of a limited type the workspace has, a cluster only when
// not terminated: a terminated one stays listed for 30 days but runs nothing. It leaves out serving
// endpoints whose name starts with "databricks-": those are the foundation models Databricks hosts
// in every workspace, one more with each model release. A list is retried as in Sweep.
func CountLimited(ctx context.Context, api SweepAPI, typ string, logf func(string, ...any), poll time.Duration) (int, error) {
	return retryList(ctx, typ, logf, poll, func() (int, error) { return countLimited(ctx, api, typ) })
}

func countLimited(ctx context.Context, api SweepAPI, typ string) (int, error) {
	if typ != "clusters" {
		found, err := cloudSweepers[typ].list(ctx, api, "")
		if typ == "model_serving_endpoints" {
			found = slices.DeleteFunc(found, func(o SweptObject) bool { return strings.HasPrefix(o.Name, "databricks-") })
		}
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

// CloudDryRun reports whether CloudDryRunEnv asks the cloud sweeps only to list.
func CloudDryRun(ctx context.Context) (bool, error) {
	return envBool(ctx, CloudDryRunEnv)
}

// envBool parses a switch in the environment; unset is false.
func envBool(ctx context.Context, name string) (bool, error) {
	v := env.Get(ctx, name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s=%q: %w", name, v, err)
	}
	return b, nil
}
