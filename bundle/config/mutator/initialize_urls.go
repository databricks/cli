package mutator

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	bundleresources "github.com/databricks/cli/bundle/resources"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/workspaceurls"
)

// postgresURLLookupBudget bounds the best-effort Postgres metadata reads of InitializeURLs, which
// would otherwise inherit the bundle client's long retry on 429 and 503 responses.
const postgresURLLookupBudget = 30 * time.Second

var errPostgresURLLookupBudget = errors.New("lookup budget for Postgres URLs exceeded")

type initializeURLs struct {
	resourceKey string
}

// InitializeURLs makes sure the URL field of each resource is configured.
// It resolves the workspace ID and Postgres UIDs through API calls, so callers
// should only run it when all resource URLs are needed, such as bundle summary.
func InitializeURLs() bundle.Mutator {
	return &initializeURLs{}
}

// InitializeResourceURL resolves only the selected resource's URL. Lookup failures
// are errors, unlike the best-effort warnings returned by InitializeURLs.
func InitializeResourceURL(key string) bundle.Mutator {
	return &initializeURLs{resourceKey: key}
}

func (m *initializeURLs) Name() string {
	return "InitializeURLs"
}

func (m *initializeURLs) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	resourceKey := ""
	if m.resourceKey != "" {
		ref, err := bundleresources.Lookup(b, m.resourceKey)
		if err != nil {
			return diag.FromErr(err)
		}
		resourceKey = ref.KeyWithType
	}

	client := b.WorkspaceClient(ctx)
	host := client.Config.CanonicalHostName()
	resolver := workspaceurls.NewResolver(client.Postgres)

	// A configured, non-numeric workspace ID (a UUID connection-style
	// identifier) can't be validated against CurrentWorkspaceID, which
	// strictly parses the org ID header as an integer and would error on a
	// UUID. Skip the API call entirely and pass it through unchanged.
	cfgID := client.Config.WorkspaceID
	if cfgID != "" && cfgID != profile.WorkspaceIDNone {
		if _, err := strconv.ParseInt(cfgID, 10, 64); err != nil {
			return initializeForWorkspace(ctx, b, resolver, cfgID, host, resourceKey)
		}
	}

	// Otherwise, always resolve the workspace ID from the API. This is the
	// only way to detect a numeric workspace ID that is stale or mis-scoped
	// (e.g. a leftover value from a different profile or an old pasted SPOG
	// URL): if the configured value disagrees with the org ID the workspace
	// actually reports, embedding it in ?w= would silently navigate to the
	// wrong workspace, so we error out instead.
	apiID, err := client.CurrentWorkspaceID(ctx)
	if err != nil {
		return diag.FromErr(err)
	}
	orgID := strconv.FormatInt(apiID, 10)

	if cfgID != "" && cfgID != profile.WorkspaceIDNone && cfgID != orgID {
		return diag.Errorf(
			"workspace_id %s in your configuration does not match the connected workspace (ID: %s); "+
				"remove or correct workspace_id in your profile or bundle config to disambiguate",
			cfgID, orgID,
		)
	}

	return initializeForWorkspace(ctx, b, resolver, orgID, host, resourceKey)
}

func initializeForWorkspace(ctx context.Context, b *bundle.Bundle, resolver *workspaceurls.Resolver, workspaceID, host, resourceKey string) diag.Diagnostics {
	baseURL, err := url.Parse(host)
	if err != nil {
		return diag.FromErr(err)
	}

	// Add ?w=<workspace id> only if <workspace id> wasn't in the subdomain
	// already. The parameter is needed when vanity URLs / legacy workspace
	// URLs are used. If it's not needed we prefer to leave it out since these
	// URLs are rather long for most terminals.
	//
	// The legacy ?o= spelling is also accepted by the platform; we emit ?w=
	// here to match the new workspace addressing convention.
	if !strings.Contains(baseURL.Hostname(), workspaceID) {
		values := baseURL.Query()
		values.Add("w", workspaceID)
		baseURL.RawQuery = values.Encode()
	}

	newDiagnostic := diag.Warningf
	if resourceKey != "" {
		newDiagnostic = diag.Errorf
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, postgresURLLookupBudget, errPostgresURLLookupBudget)
		defer cancel()
	}
	for _, project := range b.Config.Resources.PostgresProjects {
		if project.ID != "" {
			resolver.RecordProjectUID(project.ID, project.Uid)
		}
	}

	var diags diag.Diagnostics
	lookupsInterrupted := false
	// ResourceURL preserves cached ancestor error identity so each shared failure is reported once.
	reportedErrors := make(map[error]bool)
	b.ResourceURLUnavailable = make(map[string]bool)
	for _, group := range b.Config.Resources.AllResources() {
		for _, key := range slices.Sorted(maps.Keys(group.Resources)) {
			qualifiedKey := group.Description.PluralName + "." + key
			if resourceKey != "" && qualifiedKey != resourceKey {
				continue
			}
			resource := group.Resources[key]
			resource.InitializeURL(*baseURL)
			id, target := postgresURLTarget(resource)
			if target == nil {
				continue
			}
			// Drop a configured or stale URL so only a resolved URL or "(URL unavailable)" is shown.
			*target = ""
			if id == "" {
				continue
			}
			if resourceKey == "" && ctx.Err() != nil {
				b.ResourceURLUnavailable[qualifiedKey] = true
				lookupsInterrupted = true
				continue
			}
			resolved, err := resolver.ResourceURL(ctx, *baseURL, group.Description.PluralName, id)
			if err != nil {
				b.ResourceURLUnavailable[qualifiedKey] = true
				if resourceKey == "" && ctx.Err() != nil {
					lookupsInterrupted = true
					continue
				}
				if reportedErrors[err] {
					continue
				}
				reportedErrors[err] = true
				diags = diags.Extend(newDiagnostic("Cannot determine workspace URL for resources.%s: %v", qualifiedKey, err))
				continue
			}
			*target = resolved
		}
	}
	if lookupsInterrupted {
		if errors.Is(context.Cause(ctx), errPostgresURLLookupBudget) {
			diags = diags.Extend(diag.Warningf("Stopped looking up Lakebase workspace URLs after %s; the remaining URLs are unavailable", postgresURLLookupBudget))
		} else {
			diags = diags.Extend(diag.Warningf("Cannot determine remaining Lakebase workspace URLs: %v", ctx.Err()))
		}
	}

	return diags
}

func postgresURLTarget(resource config.ConfigResource) (string, *string) {
	switch resource := resource.(type) {
	case *resources.PostgresProject:
		return resource.ID, &resource.URL
	case *resources.PostgresBranch:
		return resource.ID, &resource.URL
	case *resources.PostgresEndpoint:
		return resource.ID, &resource.URL
	case *resources.PostgresRole:
		return resource.ID, &resource.URL
	case *resources.PostgresDatabase:
		return resource.ID, &resource.URL
	case *resources.PostgresSnapshotSchedule:
		return resource.ID, &resource.URL
	default:
		return "", nil
	}
}
