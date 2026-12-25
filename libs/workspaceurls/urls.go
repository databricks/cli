package workspaceurls

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

var resourceURLPatterns = map[string]string{
	"alerts":                  "sql/alerts-v2/%s",
	"apps":                    "apps/%s",
	"catalogs":                "explore/data/%s",
	"cluster_policies":        "compute/policies/%s",
	"clusters":                "compute/clusters/%s",
	"dashboards":              "dashboardsv3/%s/published",
	"database_catalogs":       "explore/data/%s",
	"database_instances":      "compute/database-instances/%s",
	"experiments":             "ml/experiments/%s",
	"features":                "explore/data/features/%s",
	"feature_specs":           "explore/data/functions/%s",
	"genie_spaces":            "genie/rooms/%s",
	"genie_agents":            "genie/rooms/%s",
	"jobs":                    "jobs/%s",
	"mcp_services":            "explore/data/mcp-services/%s",
	"models":                  "ml/models/%s",
	"model_serving_endpoints": "ml/endpoints/%s",
	"model_services":          "explore/data/model-services/%s",
	"model_provider_services": "explore/data/model-provider-services/%s",
	"notebooks":               "editor/notebooks/%s",
	"pipelines":               "pipelines/%s",
	"postgres_catalogs":       "explore/data/%s",
	"postgres_synced_tables":  "explore/data/%s",
	"quality_monitors":        "explore/data/%s",
	"queries":                 "sql/editor/%s",
	"registered_models":       "explore/data/models/%s",
	"schemas":                 "explore/data/%s",
	"secrets":                 "explore/data/%s",
	"synced_database_tables":  "explore/data/%s",
	"vector_search_endpoints": "compute/vector-search/%s",
	"vector_search_indexes":   "explore/data/%s",
	"volumes":                 "explore/data/volumes/%s",
	"warehouses":              "sql/warehouses/%s",
	"instance_pools":          "compute/instance-pools/%s",
}

// resourceAliases lets callers use bundle-config plural names as synonyms for
// canonical URL keys. Canonical names match SDK service groups (e.g. the
// `databricks warehouses` CLI group), bundle plural names match the
// resources.<Type>.ResourceDescription().PluralName values (e.g. "sql_warehouses").
// Aliases do not appear in ResourceTypes() so the completion list stays unambiguous.
var resourceAliases = map[string]string{
	"sql_warehouses": "warehouses",
}

// dotSeparatedResources lists resource types where the identifier is commonly
// provided as a dot-separated name (e.g. "catalog.schema.model") but the URL
// requires slash-separated segments.
var dotSeparatedResources = map[string]bool{
	"catalogs":                true,
	"features":                true,
	"feature_specs":           true,
	"mcp_services":            true,
	"model_services":          true,
	"model_provider_services": true,
	"postgres_synced_tables":  true,
	"quality_monitors":        true,
	"registered_models":       true,
	"schemas":                 true,
	"secrets":                 true,
	"synced_database_tables":  true,
	"vector_search_indexes":   true,
	"volumes":                 true,
}

// ResourceTypes returns a sorted list of all supported resource type names.
func ResourceTypes() []string {
	names := make([]string, 0, len(resourceURLPatterns)+len(postgresURLResources))
	for k := range resourceURLPatterns {
		names = append(names, k)
	}
	for resourceType := range postgresURLResources {
		names = append(names, resourceType)
	}
	slices.Sort(names)
	return names
}

// DeploymentURL returns the workspace URL for a bundle deployment:
// <host>/deployments/<deploymentID>?version=<version>. Version pins the page to the deploy that produced it.
func DeploymentURL(baseURL url.URL, deploymentID string, version int) string {
	if deploymentID == "" {
		return ""
	}

	baseURL.Path = "deployments/" + deploymentID
	if version > 0 {
		values := baseURL.Query()
		values.Set("version", strconv.Itoa(version))
		baseURL.RawQuery = values.Encode()
	}
	return baseURL.String()
}

// JobRunPath returns the modern workspace path for a job run, of the form
//
//	jobs/<jobID>/runs/<runID>
//
// Callers join this onto a workspace base URL. It exists because the Jobs API
// returns a legacy fragment URL (#job/<jobID>/run/<runID>) that relies on
// client-side redirection that only resolves for workspace admins; non-admin
// users with CAN_VIEW are sent to the workspace homepage instead. The modern
// path form resolves for any user permitted to view the run.
// See https://github.com/databricks/cli/issues/5142.
func JobRunPath(jobID, runID string) string {
	return fmt.Sprintf("jobs/%s/runs/%s", jobID, runID)
}

// JobRunURL constructs a workspace URL for a job run. Unlike ResourceURL it takes
// two IDs (parent job and run), so it can't be a single entry in
// resourceURLPatterns.
func JobRunURL(baseURL url.URL, jobID, runID string) string {
	baseURL.Path = JobRunPath(jobID, runID)
	return baseURL.String()
}

// ModernizeJobRunPageURL converts the legacy run URL returned by the Jobs API
//
//	https://<host>/?o=<id>#job/<jobID>/run/<runID>
//
// into the modern path form
//
//	https://<host>/jobs/<jobID>/runs/<runID>?o=<id>
//
// so that non-admin users permitted to view the run are not redirected to the
// workspace homepage. See https://github.com/databricks/cli/issues/5142. The
// workspace selector query param (o) is preserved as-is. The conversion is
// cosmetic, so the original URL is returned on the rare chance the format is
// unexpected.
func ModernizeJobRunPageURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}

	jobID, runID, ok := parseLegacyRunFragment(u.Fragment)
	if !ok {
		return raw
	}

	u.Fragment = ""
	u.Path = "/" + JobRunPath(jobID, runID)
	return u.String()
}

// parseLegacyRunFragment extracts the job and run IDs from a legacy run URL
// fragment of the form "job/<jobID>/run/<runID>".
func parseLegacyRunFragment(fragment string) (jobID, runID string, ok bool) {
	parts := strings.Split(fragment, "/")
	if len(parts) != 4 || parts[0] != "job" || parts[2] != "run" || parts[1] == "" || parts[3] == "" {
		return "", "", false
	}
	return parts[1], parts[3], true
}

// ResourceURL formats a workspace URL without API calls. UID-backed Postgres
// resource types require Resolver.ResourceURL instead.
func ResourceURL(baseURL url.URL, resourceType, id string) string {
	resourceType = resolveAlias(resourceType)
	pattern, ok := resourceURLPatterns[resourceType]
	if !ok {
		return ""
	}
	id = normalizeDotSeparatedID(resourceType, id)
	return formatResourceURL(baseURL, pattern, id)
}

// BuildResourceURL constructs a full workspace URL from a host string, resource
// type name, ID, and workspace ID. It parses the host, appends ?w=<workspace-id>
// when needed, and resolves the resource path, including Postgres metadata reads
// through this command-scoped resolver. An empty workspaceID skips the query
// parameter (use when the workspace ID is unknown or already in the hostname).
func (resolver *Resolver) BuildResourceURL(ctx context.Context, host, resourceType, id, workspaceID string) (string, error) {
	baseURL, err := workspaceBaseURL(host, workspaceID)
	if err != nil {
		return "", err
	}

	return resolver.ResourceURL(ctx, *baseURL, resourceType, id)
}

// SupportsResourceType reports whether the formatter or resolver supports a
// resource type, including aliases; required metadata may still be unavailable.
func SupportsResourceType(resourceType string) bool {
	resourceType = resolveAlias(resourceType)
	_, static := resourceURLPatterns[resourceType]
	_, resolved := postgresURLResources[resourceType]
	return static || resolved
}

func resolveAlias(resourceType string) string {
	if canonical, ok := resourceAliases[resourceType]; ok {
		return canonical
	}
	return resourceType
}

func workspaceBaseURL(host, workspaceID string) (*url.URL, error) {
	baseURL, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("invalid workspace host %q: %w", host, err)
	}

	if workspaceID == "" {
		return baseURL, nil
	}

	if hasWorkspaceIDInHostname(baseURL.Hostname(), workspaceID) {
		return baseURL, nil
	}

	values := baseURL.Query()
	values.Add("w", workspaceID)
	baseURL.RawQuery = values.Encode()

	return baseURL, nil
}

func normalizeDotSeparatedID(resourceType, id string) string {
	if dotSeparatedResources[resourceType] {
		return strings.ReplaceAll(id, ".", "/")
	}
	return id
}

func formatResourceURL(baseURL url.URL, pattern, id string) string {
	resourcePath := fmt.Sprintf(pattern, id)
	if strings.HasPrefix(resourcePath, "#") {
		baseURL.Path = "/"
		baseURL.Fragment = resourcePath[1:]
	} else {
		baseURL.Path = resourcePath
	}

	return baseURL.String()
}

func hasWorkspaceIDInHostname(hostname, workspaceID string) bool {
	remainder, ok := strings.CutPrefix(strings.ToLower(hostname), "adb-"+workspaceID)
	return ok && (remainder == "" || strings.HasPrefix(remainder, "."))
}
