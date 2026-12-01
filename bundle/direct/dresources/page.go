package dresources

import (
	"context"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/knowledge"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// Unity Catalog page.
// API: https://docs.databricks.com/api/workspace/knowledge
type ResourcePage struct {
	client *knowledge.Client

	// createRequestIDs holds the request ID of a create that is being retried, keyed by the
	// state it creates. The engine repeats DoCreate with the same state after a retrySafe error,
	// and the repeat must carry the same request ID for the API to return the page the first
	// attempt may have created. An entry is removed once the create succeeds or fails for good.
	mu               sync.Mutex
	createRequestIDs map[*knowledge.Page]string
}

func (*ResourcePage) New(client *databricks.WorkspaceClient) *ResourcePage {
	r := &ResourcePage{client: nil, mu: sync.Mutex{}, createRequestIDs: map[*knowledge.Page]string{}}
	// The client is nil when only the types of the resource are inspected (refschema).
	if client == nil {
		return r
	}

	pages, err := knowledge.NewClient(client)
	if err != nil {
		panic(err)
	}
	r.client = pages
	return r
}

// PrepareState trims the title, as the API does. Otherwise a padded title would differ
// from what the API returns and show as changed on every plan.
func (*ResourcePage) PrepareState(input *resources.Page) *knowledge.Page {
	state := input.Page
	state.DisplayName = strings.TrimSpace(state.DisplayName)
	return &state
}

func (r *ResourcePage) DoRead(ctx context.Context, id string) (*knowledge.Page, error) {
	return r.client.GetPage(ctx, knowledge.PageResourceNamePrefix+id)
}

func (r *ResourcePage) DoCreate(ctx context.Context, config *knowledge.Page) (string, *knowledge.Page, error) {
	requestID, err := r.createRequestID(config)
	if err != nil {
		return "", nil, err
	}
	page, err := r.client.CreatePage(ctx, *config, requestID)
	if err != nil {
		// A slow create is answered with a 504 that does not say whether the page was created.
		// The request ID makes the create idempotent, so the engine can repeat it: with the same
		// ID the API returns the page the first attempt created, or creates it now.
		if isUncertainCreateError(ctx, err) {
			return "", nil, retrySafe(err)
		}
		r.forgetCreateRequestID(config)
		return "", nil, err
	}
	r.forgetCreateRequestID(config)
	return strings.TrimPrefix(page.Name, knowledge.PageResourceNamePrefix), page, nil
}

// createRequestID returns the request ID for creating config: the one of a retried create, or
// a new one.
func (r *ResourcePage) createRequestID(config *knowledge.Page) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id, ok := r.createRequestIDs[config]; ok {
		return id, nil
	}
	id, err := knowledge.NewRequestID()
	if err != nil {
		return "", err
	}
	r.createRequestIDs[config] = id
	return id, nil
}

func (r *ResourcePage) forgetCreateRequestID(config *knowledge.Page) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.createRequestIDs, config)
}

var (
	pageDomainPath   = structpath.MustParsePath("domain")
	pageStatePath    = structpath.MustParsePath("state")
	pageOwnerIdsPath = structpath.MustParsePath("owner_ids")
)

// pageUpdateMask returns the fields to write on update. The API has no wildcard, so the
// content fields are always written. Three fields are an action rather than content and
// are written only when the plan changes them:
//   - state: writing PUBLISHED publishes a new version of the page, also when the page is
//     already published.
//   - domain: moving a page to another domain can be disabled for the account, and needs
//     access to the destination.
//   - owner_ids: changing the owner needs more access than editing the page.
func pageUpdateMask(entry *PlanEntry) []string {
	mask := []string{"display_name", "body", "synonyms", "description"}
	if entry.Changes.HasChange(pageDomainPath) {
		mask = append(mask, "domain")
	}
	if entry.Changes.HasChange(pageStatePath) {
		mask = append(mask, "state")
	}
	if entry.Changes.HasChange(pageOwnerIdsPath) {
		mask = append(mask, "owner_ids")
	}
	return mask
}

func (r *ResourcePage) DoUpdate(ctx context.Context, id string, config *knowledge.Page, entry *PlanEntry) (*knowledge.Page, error) {
	page := *config
	page.Name = knowledge.PageResourceNamePrefix + id
	return r.client.UpdatePage(ctx, page, pageUpdateMask(entry))
}

func (r *ResourcePage) DoDelete(ctx context.Context, id string, _ *knowledge.Page) error {
	return r.client.DeletePage(ctx, knowledge.PageResourceNamePrefix+id)
}
