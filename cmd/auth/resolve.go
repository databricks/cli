package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/config"
)

var errNoProfileFound = errors.New("no matching profile found")

// looksLikeHost returns true if the argument looks like a host URL rather than
// a profile name. Profile names are short identifiers (e.g., "logfood",
// "DEFAULT"), while host URLs contain dots or start with "http".
func looksLikeHost(arg string) bool {
	if strings.Contains(arg, ".") || strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://") {
		return true
	}
	// Match host:port pattern without dots or scheme (e.g., localhost:8080).
	if i := strings.LastIndex(arg, ":"); i > 0 {
		if _, err := strconv.Atoi(arg[i+1:]); err == nil {
			return true
		}
	}
	return false
}

// resolvePositionalArg resolves a positional argument to either a profile name
// or a host. It tries the argument as a profile name first. If no profile
// matches and the argument looks like a host URL, it returns it as a host. If
// no profile matches and the argument does not look like a host, it returns an
// error.
func resolvePositionalArg(ctx context.Context, arg string, profiler profile.Profiler) (profileName, host string, err error) {
	candidateProfile, err := loadProfileByName(ctx, arg, profiler)
	if err != nil {
		return "", "", err
	}
	if candidateProfile != nil {
		return arg, "", nil
	}

	if looksLikeHost(arg) {
		return "", arg, nil
	}

	return "", "", fmt.Errorf("%w: %q", errNoProfileFound, arg)
}

// resolveHostToProfile resolves a host URL to a profile name. If multiple
// profiles match the host, it prompts the user to select one (or errors in
// non-interactive mode). If no profiles match, it returns an error.
func resolveHostToProfile(ctx context.Context, host string, profiler profile.Profiler) (string, error) {
	// A URL copied from the browser names the workspace (?o=) or account (?a=),
	// which tells apart the profiles of a host shared by several workspaces.
	// It is read as login reads it, so ?o=123/ names 123.
	params := auth.ExtractHostQueryParams(trimLoginHost(host))
	if params.WorkspaceID == profile.WorkspaceIDNone {
		params.WorkspaceID = ""
	}
	canonicalHost := (&config.Config{Host: host}).CanonicalHostName()
	hostProfiles, err := profiler.LoadProfiles(ctx, profile.WithHost(canonicalHost))
	if err != nil {
		return "", err
	}
	// Same spelling first: the IDs must not pick a profile that the spelling
	// rule already ruled out.
	hostProfiles = profile.PreferSameHostSpelling(hostProfiles, canonicalHost)
	hostMatches := hostProfiles.Names()
	if hasUnparsedWorkspaceID(host) {
		// Without the workspace it names, the URL would match the profiles of
		// every workspace of the host.
		hostProfiles = nil
	} else {
		hostProfiles = filterByHostParams(hostProfiles, params)
	}
	if len(hostProfiles) == 0 && len(hostMatches) > 0 {
		return "", fmt.Errorf("no profile for host %q has the workspace or account ID in %q. Profiles for this host: %s", canonicalHost, host, strings.Join(hostMatches, ", "))
	}

	switch len(hostProfiles) {
	case 1:
		return hostProfiles[0].Name, nil
	case 0:
		allProfiles, err := profiler.LoadProfiles(ctx, profile.MatchAllProfiles)
		if err != nil {
			return "", fmt.Errorf("no profile found matching host %q", host)
		}
		names := strings.Join(allProfiles.Names(), ", ")
		return "", fmt.Errorf("no profile found matching host %q. Available profiles: %s", host, names)
	default:
		// Prefer the configured default profile when it's one of the host
		// matches, so commands that pass --host don't trip the picker for
		// users who already picked a default.
		if defaultProfile, _ := databrickscfg.GetDefaultProfile(ctx, env.Get(ctx, "DATABRICKS_CONFIG_FILE")); defaultProfile != "" {
			for _, p := range hostProfiles {
				if p.Name == defaultProfile {
					log.Debugf(ctx, "multiple profiles match host %q; using default profile %q", host, defaultProfile)
					return p.Name, nil
				}
			}
		}
		if cmdio.IsPromptSupported(ctx) {
			selected, err := profile.SelectProfile(ctx, profile.SelectConfig{
				Label:             fmt.Sprintf("Multiple profiles found for %q. Select one to use", host),
				Profiles:          hostProfiles,
				StartInSearchMode: len(hostProfiles) > 5,
				ActiveTemplate:    "▸ {{.PaddedName | bold}}{{if .AccountID}} (account: {{.AccountID}}){{else}} ({{.Host}}){{end}}",
				InactiveTemplate:  "  {{.PaddedName}}{{if .AccountID}} (account: {{.AccountID | faint}}){{else}} ({{.Host | faint}}){{end}}",
				SelectedTemplate:  `{{ "Selected profile" | faint }}: {{ .Name | bold }}`,
			})
			if err != nil {
				return "", err
			}
			return selected, nil
		}
		names := strings.Join(hostProfiles.Names(), ", ")
		return "", fmt.Errorf("multiple profiles found matching host %q: %s. Please specify the profile name directly", host, names)
	}
}

// filterByHostParams keeps the profiles whose workspace and account IDs equal
// the ones the URL names. When no profile records the ID, it keeps the
// profiles that record none: a classic workspace profile has only a host, and
// its URL from the browser still carries ?o=. A profile with an account_id and
// no workspace_id is an account profile and doesn't match a workspace ID when
// another profile of the host records one; otherwise it may be a workspace
// profile with a leftover account_id. A profile whose host URL names a
// workspace that can't be read (hasUnparsedWorkspaceID) records some other
// workspace, so it matches no workspace ID.
func filterByHostParams(profiles profile.Profiles, params auth.HostParams) profile.Profiles {
	if params.WorkspaceID != "" {
		workspaceID := func(p profile.Profile) string { return comparableWorkspaceID(p, params.WorkspaceID) }
		anyRecorded := false
		for _, p := range profiles {
			anyRecorded = anyRecorded || workspaceID(p) != ""
		}
		profiles = filterByID(profiles, params.WorkspaceID, workspaceID,
			func(p profile.Profile) bool {
				return workspaceID(p) == "" && !hasUnparsedWorkspaceID(p.Host) && (profileHostParams(p).AccountID == "" || !anyRecorded)
			})
	}
	if params.AccountID != "" {
		profiles = filterByID(profiles, params.AccountID,
			func(p profile.Profile) string { return profileHostParams(p).AccountID },
			func(p profile.Profile) bool { return profileHostParams(p).AccountID == "" })
	}
	return profiles
}

// profileHostParams returns the profile's IDs, taking those its host URL
// carries (host = https://...?o=123) when the profile has no explicit field.
// The host URL is read as login reads it, so ?o=123/ records 123. The
// workspace_id sentinel "none" records no workspace.
func profileHostParams(p profile.Profile) auth.HostParams {
	fromHost := auth.ExtractHostQueryParams(trimLoginHost(p.Host))
	ids := auth.HostParams{
		Host:        fromHost.Host,
		WorkspaceID: cmp.Or(p.WorkspaceID, fromHost.WorkspaceID),
		AccountID:   cmp.Or(p.AccountID, fromHost.AccountID),
	}
	if ids.WorkspaceID == profile.WorkspaceIDNone {
		ids.WorkspaceID = ""
	}
	return ids
}

// comparableWorkspaceID returns the profile's workspace ID, or "" when it is
// of the other kind than urlID: a numeric ID and a connection-style one
// (?w=) can't be compared, so such a profile counts as recording none.
func comparableWorkspaceID(p profile.Profile, urlID string) string {
	id := profileHostParams(p).WorkspaceID
	if isNumericID(id) != isNumericID(urlID) {
		return ""
	}
	return id
}

// hasUnparsedWorkspaceID reports whether host names a workspace in its query
// that ExtractHostQueryParams drops, such as a non-numeric ?o=, or has a query
// that can't be parsed at all.
func hasUnparsedWorkspaceID(host string) bool {
	trimmed := trimLoginHost(host)
	if auth.ExtractHostQueryParams(trimmed).WorkspaceID != "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return true
	}
	// URL.Query drops pairs with invalid escaping, such as ?o=%zz.
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return true
	}
	// Every value counts: Get reads only the first, so ?o=&o=1002 would hide one.
	for _, key := range []string{"o", "w", "workspace_id"} {
		for _, v := range q[key] {
			if v != "" {
				return true
			}
		}
	}
	return false
}

func isNumericID(id string) bool {
	_, err := strconv.ParseInt(id, 10, 64)
	return err == nil
}

func filterByID(profiles profile.Profiles, id string, idOf func(profile.Profile) string, unknown func(profile.Profile) bool) profile.Profiles {
	var exact, fallback profile.Profiles
	for _, p := range profiles {
		if idOf(p) == id {
			exact = append(exact, p)
		} else if unknown(p) {
			fallback = append(fallback, p)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return fallback
}
