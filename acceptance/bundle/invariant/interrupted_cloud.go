package invariant

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// cloudSweepers delete, by the name the bundle gave it, what a cloud subtest may leave behind of a
// resource type: a resource the engine created again, which no state records, or one whose create
// the state lost, so that bundle destroy didn't delete it. A type that is missing here can't run on
// cloud (cloudSweepable).
var cloudSweepers = map[string]func(v Variant, state map[string]any){
	"jobs": func(v Variant, state map[string]any) {
		var list struct {
			Jobs []struct {
				JobID int64 `json:"job_id"`
			} `json:"jobs"`
		}
		if sweepGet(v, "/api/2.2/jobs/list?name="+url.QueryEscape(str(state["name"])), &list) {
			for _, job := range list.Jobs {
				sweepCLI(v, "api", "post", "/api/2.2/jobs/delete", "--json", fmt.Sprintf(`{"job_id": %d}`, job.JobID))
			}
		}
	},
	"pipelines": func(v Variant, state map[string]any) {
		var list struct {
			Statuses []struct {
				PipelineID string `json:"pipeline_id"`
			} `json:"statuses"`
		}
		filter := "name LIKE '" + str(state["name"]) + "'"
		if sweepGet(v, "/api/2.0/pipelines?filter="+url.QueryEscape(filter), &list) {
			for _, p := range list.Statuses {
				sweepCLI(v, "api", "delete", "/api/2.0/pipelines/"+p.PipelineID)
			}
		}
	},
	"experiments": func(v Variant, state map[string]any) {
		var found struct {
			Experiment struct {
				ExperimentID string `json:"experiment_id"`
			} `json:"experiment"`
		}
		if sweepGet(v, "/api/2.0/mlflow/experiments/get-by-name?experiment_name="+url.QueryEscape(str(state["name"])), &found) {
			sweepCLI(v, "api", "post", "/api/2.0/mlflow/experiments/delete", "--json", fmt.Sprintf(`{"experiment_id": %q}`, found.Experiment.ExperimentID))
		}
	},
	"models": func(v Variant, state map[string]any) {
		sweepCLI(v, "api", "delete", "/api/2.0/mlflow/registered-models/delete?name="+url.QueryEscape(str(state["name"])))
	},
	"registered_models": func(v Variant, state map[string]any) {
		sweepCLI(v, "registered-models", "delete", ucFullName(state))
	},
	"schemas": func(v Variant, state map[string]any) {
		sweepCLI(v, "schemas", "delete", ucFullName(state), "--force")
	},
	"volumes": func(v Variant, state map[string]any) {
		sweepCLI(v, "volumes", "delete", ucFullName(state))
	},
	"secret_scopes": func(v Variant, state map[string]any) {
		sweepCLI(v, "secrets", "delete-scope", str(state["scope"]))
	},
	"cluster_policies": sweepListed("/api/2.0/policies/clusters/list", "policies", "name", "policy_id", func(id string) []string {
		return []string{"cluster-policies", "delete", id}
	}),
	"instance_pools": sweepListed("/api/2.0/instance-pools/list", "instance_pools", "instance_pool_name", "instance_pool_id", func(id string) []string {
		return []string{"instance-pools", "delete", id}
	}),
	"sql_warehouses": sweepListed("/api/2.0/sql/warehouses", "warehouses", "name", "id", func(id string) []string {
		return []string{"warehouses", "delete", id}
	}),
}

// cloudSweepable reports whether every resource in the plan has a sweeper, and names the first
// one that hasn't.
func cloudSweepable(plan interruptedPlan) (bool, string) {
	for key := range plan.Plan {
		if t := resourceType(key); t != "" && cloudSweepers[t] == nil {
			return false, key
		}
	}
	return true, ""
}

// sweepCloud deletes what the subtest may have left behind of the resources in reference. It
// takes their names from the reference's state, with the subtest's unique name and the ids got
// noted in place of the reference's: a name can hold another resource's id.
func sweepCloud(v Variant, reference, got *end) {
	var db map[string]struct {
		State map[string]any `json:"state"`
	}
	pairs := []string{reference.uniqueName, v.UniqueName()}
	for key, id := range reference.ids {
		if gotID := got.ids[key]; gotID != "" && len(id) >= 8 {
			pairs = append(pairs, id, gotID)
		}
	}
	raw := strings.NewReplacer(pairs...).Replace(reference.state)
	if err := json.Unmarshal([]byte(raw), &db); err != nil {
		v.T().Errorf("sweep: invalid reference state: %s", err)
		return
	}
	for key, entry := range db {
		if sweep := cloudSweepers[resourceType(key)]; sweep != nil {
			sweep(v, entry.State)
		}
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

// sweepListed returns a sweeper for a type whose list endpoint returns every resource at once,
// under listField, each with its name and id in nameField and idField.
func sweepListed(listPath, listField, nameField, idField string, deleteArgs func(id string) []string) func(Variant, map[string]any) {
	return func(v Variant, state map[string]any) {
		// The response has other fields too, such as next_page_token.
		var response map[string]json.RawMessage
		var items []map[string]any
		if !sweepGet(v, listPath, &response) || json.Unmarshal(response[listField], &items) != nil {
			v.T().Logf("sweep: cannot list %s, so a leftover %s stays", listPath, str(state[nameField]))
			return
		}
		for _, item := range items {
			if str(item[nameField]) == str(state[nameField]) {
				sweepCLI(v, deleteArgs(str(item[idField]))...)
			}
		}
	}
}

func ucFullName(state map[string]any) string {
	parts := []string{str(state["catalog_name"])}
	if schema := str(state["schema_name"]); schema != "" {
		parts = append(parts, schema)
	}
	return strings.Join(append(parts, str(state["name"])), ".")
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// sweepGet reports whether the GET succeeded and decoded into out. A failed lookup of one resource
// usually means it is gone.
func sweepGet(v Variant, path string, out any) bool {
	stdout, _, err := v.RunCLI("api", "get", path)
	return err == nil && json.Unmarshal([]byte(stdout), out) == nil
}

// sweepCLI runs a delete. It fails when there is nothing left to delete, which is the usual case.
func sweepCLI(v Variant, args ...string) {
	_, _, _ = v.RunCLI(args...)
}
