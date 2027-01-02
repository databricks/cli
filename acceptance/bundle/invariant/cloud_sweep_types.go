package invariant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var ucDefaultSchema = url.Values{"catalog_name": {"main"}, "schema_name": {"default"}}

// listMainSchemas lists the schemas of the main catalog, where the configs create theirs.
var listMainSchemas = listPaged("/api/2.1/unity-catalog/schemas", "schemas", "name", "full_name", url.Values{"catalog_name": {"main"}})

// listPaged returns a list sweeper for an endpoint that returns its objects under field, each with
// its name in nameField and what to delete it by in idField, following next_page_token.
func listPaged(listPath, field, nameField, idField string, query url.Values) func(context.Context, SweepAPI, string) ([]SweptObject, error) {
	return func(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
		var found []SweptObject
		q := url.Values{}
		maps.Copy(q, query)
		for {
			var page map[string]json.RawMessage
			if err := api.Do(ctx, "GET", listPath, q, nil, &page); err != nil {
				return nil, err
			}
			var items []map[string]any
			if raw, ok := page[field]; ok {
				if err := json.Unmarshal(raw, &items); err != nil {
					return nil, fmt.Errorf("%s: %w", listPath, err)
				}
			}
			for _, item := range items {
				if name := str(item[nameField]); strings.Contains(name, substr) {
					found = append(found, SweptObject{ID: str(item[idField]), Name: name})
				}
			}
			var next string
			_ = json.Unmarshal(page["next_page_token"], &next)
			if next == "" {
				return found, nil
			}
			q.Set("page_token", next)
		}
	}
}

// listJobs lists every job: the jobs list filters by an exact name only.
// batchMarkerRe matches a batch's marker, which holds the batch's start in Unix seconds (see
// INVARIANT_CLOUD_BATCH_ID in acceptance/invariant_cloud_test.go).
var batchMarkerRe = regexp.MustCompile(`inv([0-9]{10})x`)

// jobRunsKeptFor is how long Jobs keeps a run.
const jobRunsKeptFor = 60 * 24 * time.Hour

// listJobRuns lists the runs whose run_name, the job's name, contains substr. The runs list has no
// name filter, and the shared test workspace starts about 900 runs a day (AWS, 2027-01), so it
// lists the runs started since the batch in substr's marker. A sweep of all batches, the
// janitor's, lists those Jobs still keeps. Without a job_id the list also has the runs of deleted
// jobs (AWS, 2027-01-02).
func listJobRuns(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	from := time.Now().Add(-jobRunsKeptFor)
	if m := batchMarkerRe.FindStringSubmatch(substr); m != nil {
		started, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return nil, err
		}
		from = time.Unix(started, 0)
	}
	var found []SweptObject
	q := url.Values{"limit": {"25"}, "start_time_from": {strconv.FormatInt(from.UnixMilli(), 10)}}
	for {
		var page struct {
			Runs []struct {
				RunID   int64  `json:"run_id"`
				RunName string `json:"run_name"`
			} `json:"runs"`
			NextPageToken string `json:"next_page_token"`
		}
		if err := api.Do(ctx, "GET", "/api/2.2/jobs/runs/list", q, nil, &page); err != nil {
			return nil, err
		}
		for _, r := range page.Runs {
			if strings.Contains(r.RunName, substr) {
				found = append(found, SweptObject{ID: strconv.FormatInt(r.RunID, 10), Name: r.RunName})
			}
		}
		if page.NextPageToken == "" {
			return found, nil
		}
		q.Set("page_token", page.NextPageToken)
	}
}

// removeJobRun cancels the run and deletes it. A delete that fails because the run is still
// ending is repeated by the sweep's next round.
func removeJobRun(ctx context.Context, api SweepAPI, o SweptObject) error {
	id, err := strconv.ParseInt(o.ID, 10, 64)
	if err != nil {
		return err
	}
	cancelErr := api.Do(ctx, "POST", "/api/2.2/jobs/runs/cancel", nil, map[string]any{"run_id": id}, nil)
	if err := api.Do(ctx, "POST", "/api/2.2/jobs/runs/delete", nil, map[string]any{"run_id": id}, nil); err != nil {
		return errors.Join(cancelErr, err)
	}
	return nil
}

func listJobs(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	var found []SweptObject
	q := url.Values{"limit": {"100"}}
	for {
		var page struct {
			Jobs []struct {
				JobID    int64 `json:"job_id"`
				Settings struct {
					Name string `json:"name"`
				} `json:"settings"`
			} `json:"jobs"`
			NextPageToken string `json:"next_page_token"`
		}
		if err := api.Do(ctx, "GET", "/api/2.2/jobs/list", q, nil, &page); err != nil {
			return nil, err
		}
		for _, j := range page.Jobs {
			if strings.Contains(j.Settings.Name, substr) {
				found = append(found, SweptObject{ID: strconv.FormatInt(j.JobID, 10), Name: j.Settings.Name})
			}
		}
		if page.NextPageToken == "" {
			return found, nil
		}
		q.Set("page_token", page.NextPageToken)
	}
}

// listPipelines filters on the server. The marker and unique names are lowercase letters and
// digits, so they need no escaping in LIKE.
func listPipelines(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	return listPaged("/api/2.0/pipelines", "statuses", "name", "pipeline_id", url.Values{
		"filter":      {"name LIKE '%" + substr + "%'"},
		"max_results": {"100"},
	})(ctx, api, substr)
}

// listDashboards lists trashed dashboards too: a trashed one stays for 30 days unless purged.
func listDashboards(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	return listPaged("/api/2.0/lakeview/dashboards", "dashboards", "display_name", "dashboard_id", url.Values{"page_size": {"100"}, "show_trashed": {"true"}})(ctx, api, substr)
}

// removeDashboard trashes a dashboard and purges it: the trash moves its file to the user's Trash
// folder, and a workspace delete of that file deletes the dashboard for good (AWS, 2026-12).
func removeDashboard(ctx context.Context, api SweepAPI, o SweptObject) error {
	var d struct {
		LifecycleState string `json:"lifecycle_state"`
	}
	if err := api.Do(ctx, "GET", "/api/2.0/lakeview/dashboards/"+o.ID, nil, nil, &d); err != nil {
		return err
	}
	if d.LifecycleState != "TRASHED" {
		if err := api.Do(ctx, "DELETE", "/api/2.0/lakeview/dashboards/"+o.ID, nil, nil, nil); err != nil {
			return err
		}
	}
	var trashed struct {
		Path string `json:"path"`
	}
	if err := api.Do(ctx, "GET", "/api/2.0/lakeview/dashboards/"+o.ID, nil, nil, &trashed); err != nil {
		return err
	}
	return api.Do(ctx, "POST", "/api/2.0/workspace/delete", nil, map[string]any{"path": trashed.Path}, nil)
}

// listFeatures lists the features in the schemas of main whose name has substr: the configs create
// a schema of their own for a feature and its source table, and the features list takes a schema.
func listFeatures(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	schemas, err := listMainSchemas(ctx, api, substr)
	if err != nil {
		return nil, err
	}
	var found []SweptObject
	for _, schema := range schemas {
		features, err := listPaged("/api/2.0/feature-engineering/features", "features", "full_name", "full_name", url.Values{"catalog_name": {"main"}, "schema_name": {schema.Name}})(ctx, api, substr)
		if err != nil {
			return nil, err
		}
		found = append(found, features...)
	}
	return found, nil
}

// listMaterializationSets lists the sets with a member whose feature listFeatures finds: a set has
// no name of its own. A set is listed once, however many of its members match. The list refuses a
// call without feature_name, and a page_size above 200 (AWS, 2026-12).
func listMaterializationSets(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	features, err := listFeatures(ctx, api, substr)
	if err != nil {
		return nil, err
	}
	var found []SweptObject
	for _, feature := range features {
		members, err := listPaged("/api/2.0/feature-engineering/materialized-features", "materialized_features", "feature_name", "materialization_set_id", url.Values{"feature_name": {feature.ID}, "page_size": {"200"}})(ctx, api, "")
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			if !slices.ContainsFunc(found, func(o SweptObject) bool { return o.ID == m.ID }) {
				found = append(found, m)
			}
		}
	}
	return found, nil
}

// listVectorSearchIndexes lists the indexes of the endpoints whose name has substr: the indexes
// list takes an endpoint, and the configs put an index on an endpoint of their own.
func listVectorSearchIndexes(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	endpoints, err := listPaged("/api/2.0/vector-search/endpoints", "endpoints", "name", "name", nil)(ctx, api, substr)
	if err != nil {
		return nil, err
	}
	var found []SweptObject
	for _, endpoint := range endpoints {
		indexes, err := listPaged("/api/2.0/vector-search/indexes", "vector_indexes", "name", "name", url.Values{"endpoint_name": {endpoint.Name}})(ctx, api, substr)
		if err != nil {
			return nil, err
		}
		found = append(found, indexes...)
	}
	return found, nil
}

// listExperiments filters on the server. The experiments search pages by page_token.
func listExperiments(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	var found []SweptObject
	body := map[string]any{"filter": "name LIKE '%" + substr + "%'", "max_results": 1000}
	for {
		var page struct {
			Experiments []struct {
				ExperimentID string `json:"experiment_id"`
				Name         string `json:"name"`
			} `json:"experiments"`
			NextPageToken string `json:"next_page_token"`
		}
		if err := api.Do(ctx, "POST", "/api/2.0/mlflow/experiments/search", nil, body, &page); err != nil {
			return nil, err
		}
		for _, e := range page.Experiments {
			found = append(found, SweptObject{ID: e.ExperimentID, Name: e.Name})
		}
		if page.NextPageToken == "" {
			return found, nil
		}
		body["page_token"] = page.NextPageToken
	}
}

func removeExperiment(ctx context.Context, api SweepAPI, o SweptObject) error {
	return api.Do(ctx, "POST", "/api/2.0/mlflow/experiments/delete", nil, map[string]any{"experiment_id": o.ID}, nil)
}

func listModels(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	return listPaged("/api/2.0/mlflow/registered-models/search", "registered_models", "name", "name", url.Values{
		"filter":      {"name LIKE '%" + substr + "%'"},
		"max_results": {"1000"},
	})(ctx, api, substr)
}

// listBundleFiles lists the bundle directories under the current user's ~/.bundle, named after
// the bundle, which carries the unique name.
func listBundleFiles(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
	var me struct {
		UserName string `json:"userName"`
	}
	if err := api.Do(ctx, "GET", "/api/2.0/preview/scim/v2/Me", nil, nil, &me); err != nil {
		return nil, err
	}
	home := "/Users/" + me.UserName
	// Listing the home dir, which always exists, tells whether ~/.bundle does: a list of a missing
	// dir is an error.
	homeObjects, err := listWorkspace(ctx, api, home)
	if err != nil {
		return nil, err
	}
	var found []SweptObject
	for _, p := range homeObjects {
		if path.Base(p) != ".bundle" {
			continue
		}
		bundles, err := listWorkspace(ctx, api, p)
		if err != nil {
			return nil, err
		}
		for _, b := range bundles {
			if name := path.Base(b); strings.Contains(name, substr) {
				found = append(found, SweptObject{ID: b, Name: name})
			}
		}
	}
	return found, nil
}

func listWorkspace(ctx context.Context, api SweepAPI, dir string) ([]string, error) {
	var list struct {
		Objects []struct {
			Path string `json:"path"`
		} `json:"objects"`
	}
	if err := api.Do(ctx, "GET", "/api/2.0/workspace/list", url.Values{"path": {dir}}, nil, &list); err != nil {
		return nil, err
	}
	var paths []string
	for _, o := range list.Objects {
		paths = append(paths, o.Path)
	}
	return paths, nil
}

func removeWorkspacePath(ctx context.Context, api SweepAPI, o SweptObject) error {
	return api.Do(ctx, "POST", "/api/2.0/workspace/delete", nil, map[string]any{"path": o.ID, "recursive": true}, nil)
}

// postID returns a remove that posts the object's id as field, as a number if numeric.
func postID(endpoint, field string, numeric bool) func(context.Context, SweepAPI, SweptObject) error {
	return func(ctx context.Context, api SweepAPI, o SweptObject) error {
		var id any = o.ID
		if numeric {
			n, err := strconv.ParseInt(o.ID, 10, 64)
			if err != nil {
				return err
			}
			id = n
		}
		return api.Do(ctx, "POST", endpoint, nil, map[string]any{field: id}, nil)
	}
}

func deletePath(prefix string) func(context.Context, SweepAPI, SweptObject) error {
	return func(ctx context.Context, api SweepAPI, o SweptObject) error {
		return api.Do(ctx, "DELETE", prefix+url.PathEscape(o.ID), nil, nil, nil)
	}
}

// deleteName returns a remove that deletes an object by its resource name, such as
// agents/{zero_ops_agent_id}, under prefix: the name's slashes are part of the path.
func deleteName(prefix string, query url.Values) func(context.Context, SweepAPI, SweptObject) error {
	return func(ctx context.Context, api SweepAPI, o SweptObject) error {
		return api.Do(ctx, "DELETE", prefix+o.ID, query, nil, nil)
	}
}

func deleteQuery(endpoint, param string) func(context.Context, SweepAPI, SweptObject) error {
	return func(ctx context.Context, api SweepAPI, o SweptObject) error {
		return api.Do(ctx, "DELETE", endpoint, url.Values{param: {o.ID}}, nil, nil)
	}
}

// deleteForce deletes a UC schema or catalog with what is still in it.
func deleteForce(prefix string) func(context.Context, SweepAPI, SweptObject) error {
	return func(ctx context.Context, api SweepAPI, o SweptObject) error {
		return api.Do(ctx, "DELETE", prefix+url.PathEscape(o.ID), url.Values{"force": {"true"}}, nil, nil)
	}
}

// str returns v as a string: a JSON number id, such as a job's, becomes its digits.
func str(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}
