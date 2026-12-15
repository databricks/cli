package profile

import (
	"context"
	"net/url"
	"strings"

	"github.com/databricks/databricks-sdk-go/config"
)

type ProfileMatchFunction func(Profile) bool

func MatchWorkspaceProfiles(p Profile) bool {
	// Workspace profile: has workspace_id (covers both classic and SPOG profiles),
	// or is a regular workspace host (no account_id).
	// workspace_id = "none" is a sentinel for "skip workspace", so it does NOT count.
	return (p.WorkspaceID != "" && p.WorkspaceID != WorkspaceIDNone) || p.AccountID == ""
}

func MatchAccountProfiles(p Profile) bool {
	// Account profile: has host and account_id but no workspace_id.
	// workspace_id = "none" is a sentinel for account-level access, treated as empty.
	// This covers classic accounts.* profiles, legacy unified-host account profiles,
	// and new SPOG account profiles.
	return p.Host != "" && p.AccountID != "" && (p.WorkspaceID == "" || p.WorkspaceID == WorkspaceIDNone)
}

func MatchAllProfiles(p Profile) bool {
	return true
}

// MatchProfileNames returns a match function that matches profiles by name.
func MatchProfileNames(names ...string) ProfileMatchFunction {
	nameSet := make(map[string]struct{}, len(names))
	for _, n := range names {
		nameSet[n] = struct{}{}
	}
	return func(p Profile) bool {
		_, ok := nameSet[p.Name]
		return ok
	}
}

func WithName(name string) ProfileMatchFunction {
	return func(p Profile) bool {
		return p.Name == name
	}
}

// WithHost returns a ProfileMatchFunction that matches profiles whose
// canonical host equals the given host.
func WithHost(host string) ProfileMatchFunction {
	target := CanonicalHost(host)
	return func(p Profile) bool {
		return p.Host != "" && CanonicalHost(p.Host) == target
	}
}

// WithHostAndAccountID returns a ProfileMatchFunction that matches profiles
// by both canonical host and account ID.
func WithHostAndAccountID(host, accountID string) ProfileMatchFunction {
	target := CanonicalHost(host)
	return func(p Profile) bool {
		return p.Host != "" && CanonicalHost(p.Host) == target && p.AccountID == accountID
	}
}

// WithHostAccountIDAndWorkspaceID returns a ProfileMatchFunction that matches
// profiles by canonical host, account ID, and workspace ID. This is used for
// SPOG workspace profiles where multiple workspaces share the same host and
// account ID.
func WithHostAccountIDAndWorkspaceID(host, accountID, workspaceID string) ProfileMatchFunction {
	target := CanonicalHost(host)
	return func(p Profile) bool {
		return p.Host != "" && CanonicalHost(p.Host) == target && p.AccountID == accountID && p.WorkspaceID == workspaceID
	}
}

// CanonicalHost returns the form of host used to compare it with profile hosts:
// the SDK's canonical host name (scheme and host only, https:// added when the
// scheme is missing) without the scheme's default port, so that
// "https://h:443" and "https://h" select the same profiles.
func CanonicalHost(host string) string {
	canonical := (&config.Config{Host: host}).CanonicalHostName()
	u, err := url.Parse(canonical)
	// The SDK returns the input unchanged when it can't find a host in it.
	if err != nil || u.Hostname() == "" {
		return canonical
	}
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
	}
	return u.String()
}

// PreferSameHostSpelling narrows profiles that a WithHost* matcher returned
// for host to those whose host is also spelled like host when the default port
// is kept. Two profiles that differ only by an explicit default port both match
// under CanonicalHost; this keeps selecting the one written like host. If none
// is, profiles is returned unchanged.
func PreferSameHostSpelling(profiles Profiles, host string) Profiles {
	if len(profiles) < 2 {
		return profiles
	}
	want := (&config.Config{Host: host}).CanonicalHostName()
	var same Profiles
	for _, p := range profiles {
		if (&config.Config{Host: p.Host}).CanonicalHostName() == want {
			same = append(same, p)
		}
	}
	if len(same) == 0 {
		return profiles
	}
	return same
}

type Profiler interface {
	LoadProfiles(context.Context, ProfileMatchFunction) (Profiles, error)
	GetPath(context.Context) (string, error)
}

var DefaultProfiler = FileProfilerImpl{}
