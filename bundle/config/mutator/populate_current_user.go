package mutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

type populateCurrentUser struct{}

// currentUserCacheKey keys the cached principal and groups. The workspace ID is part of the
// key because a unified host serves several workspaces: targets that authenticate with the
// same token there read different principals, including workspace-local groups such as
// admins. Version keeps entries written before the current shape, which records the API
// that served them, from being read.
type currentUserCacheKey struct {
	Fingerprint bundle.UserFingerprint
	WorkspaceID string
	Version     int
}

// The key is this struct rather than the bare fingerprint, so entries written under the bare
// fingerprint are not read. Bump the version whenever cachedCurrentUser changes shape.
const currentUserCacheVersion = 1

// cachedCurrentUser is the principal with its groups, cached as one entry. The source flags
// are cached too, so a cache hit records the same metrics as the read that filled the entry.
// GroupsUnknown caches a groups read that failed, so the command that reads the user still
// succeeds and is not re-read on every command while the groups are unavailable.
type cachedCurrentUser struct {
	User           *iam.User          `json:"user"`
	Groups         []iam.ComplexValue `json:"groups"`
	UserFromSCIM   bool               `json:"user_from_scim"`
	GroupsFromSCIM bool               `json:"groups_from_scim"`
	GroupsUnknown  bool               `json:"groups_unknown"`
}

// PopulateCurrentUser sets the `current_user` property on the workspace.
func PopulateCurrentUser() bundle.Mutator {
	return &populateCurrentUser{}
}

func (m *populateCurrentUser) Name() string {
	return "PopulateCurrentUser"
}

func (m *populateCurrentUser) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if b.Config.Workspace.CurrentUser != nil {
		return nil
	}
	w := b.WorkspaceClient(ctx)
	key := currentUserCacheKey{
		Fingerprint: b.GetUserFingerprint(ctx),
		WorkspaceID: w.Config.WorkspaceID,
		Version:     currentUserCacheVersion,
	}

	// The groups are part of the cached value, so a cache hit makes no identity/me or
	// parent-groups request. A failed groups read is cached as unknown groups, not as an error:
	// the command succeeds, and the groups are read again after the cache entry expires.
	cached, err := cache.GetOrCompute(ctx, b.Cache, key, func(ctx context.Context) (cachedCurrentUser, error) {
		r, err := iamutil.GetUserPrincipalAndGroups(ctx, w)
		if err != nil {
			return cachedCurrentUser{}, err
		}
		if r.GroupsErr != nil {
			// Debug, not a warning: the user cannot act on it, and the permission recommendation is
			// withheld through CurrentUserGroupsUnknown.
			log.Debugf(ctx, "Could not read the groups of the current user: %v", r.GroupsErr)
		}
		return cachedCurrentUser{
			User:           r.User,
			Groups:         r.Groups,
			UserFromSCIM:   r.UserFromSCIM,
			GroupsFromSCIM: r.GroupsFromSCIM,
			GroupsUnknown:  r.GroupsErr != nil,
		}, nil
	})
	if err != nil {
		// The deploy event is logged even when the deploy fails, so record the
		// failure here too: this is the path where identity/me and the SCIM
		// fallback both failed.
		b.Telemetry.CurrentUserIdentityMeFailed = iamutil.IdentityMeFailedInProcess()
		return diag.FromErr(err)
	}

	user := cached.User
	user.Groups = cached.Groups
	b.CurrentUserGroupsUnknown = cached.GroupsUnknown
	userFromSCIM, groupsFromSCIM := cached.UserFromSCIM, cached.GroupsFromSCIM

	b.Telemetry.CurrentUserFromSCIMFallback = new(userFromSCIM)
	b.Telemetry.CurrentUserGroupsFromSCIMFallback = new(groupsFromSCIM)
	b.Telemetry.CurrentUserIdentityMeFailed = iamutil.IdentityMeFailedInProcess()

	b.Config.Workspace.CurrentUser = &config.User{
		ShortName:          iamutil.GetShortUserName(user),
		DomainFriendlyName: iamutil.GetShortUserDomainFriendlyName(user),
		User:               user,
	}

	// Configure tagging object now that we know we have a valid client.
	b.Tagging = tags.ForCloud(w.Config)

	return nil
}
