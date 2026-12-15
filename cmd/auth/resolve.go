package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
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
	params := hostQueryParams(host)
	if hasUnparsedWorkspaceID(host) || hasUnparsedAccountID(host) {
		// Without the ID it names, the URL would match the profiles of every
		// workspace or account of the host.
		return "", fmt.Errorf("cannot read the workspace or account ID in %q. Pass each ID once (?o= takes a number), or pass a profile name", host)
	}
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
	hostProfiles = filterByHostParams(hostProfiles, params)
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
// workspace or account that can't be read (hasUnparsedWorkspaceID,
// hasUnparsedAccountID) records some other one, so it is not kept as a
// profile that records none.
func filterByHostParams(profiles profile.Profiles, params auth.HostParams) profile.Profiles {
	if params.WorkspaceID != "" {
		workspaceID := func(p profile.Profile) string { return comparableWorkspaceID(p, params.WorkspaceID) }
		// A host URL with a workspace that can't be read records one too, so an
		// account profile next to it isn't taken for the only match.
		anyRecorded := false
		for _, p := range profiles {
			anyRecorded = anyRecorded || workspaceID(p) != "" || hasUnparsedWorkspaceID(p.Host)
		}
		profiles = filterByID(profiles, params.WorkspaceID, workspaceID,
			func(p profile.Profile) bool {
				recordsAccount := profileHostParams(p).AccountID != "" || hasUnparsedAccountID(p.Host)
				return workspaceID(p) == "" && !hasUnparsedWorkspaceID(p.Host) && (!recordsAccount || !anyRecorded)
			})
	}
	if params.AccountID != "" {
		profiles = filterByID(profiles, params.AccountID,
			func(p profile.Profile) string { return profileHostParams(p).AccountID },
			func(p profile.Profile) bool {
				return profileHostParams(p).AccountID == "" && !hasUnparsedAccountID(p.Host)
			})
	}
	return profiles
}

// profileHostParams returns the profile's IDs, taking those its host URL
// carries (host = https://...?o=123) when the profile has no explicit field.
// The workspace_id sentinel "none" records no workspace.
func profileHostParams(p profile.Profile) auth.HostParams {
	fromHost := hostQueryParams(p.Host)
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

// hostQueryParams returns the IDs in host's query, with host trimmed as login
// trims it (?o=123/ names 123) and read as an https URL when it has no scheme
// (10.0.0.1:8080/?o=123), as login checks it.
func hostQueryParams(host string) auth.HostParams {
	return auth.ExtractHostQueryParams(withHTTPSScheme(trimLoginHost(host)))
}

// hasUnparsedWorkspaceID reports whether host's query names a workspace that
// hostQueryParams drops, such as a non-numeric or badly escaped ?o=, or one
// behind an empty first value (?o=&o=123).
func hasUnparsedWorkspaceID(host string) bool {
	return hostQueryParams(host).WorkspaceID == "" && hasQueryValue(host, "o", "w", "workspace_id")
}

// hasUnparsedAccountID is hasUnparsedWorkspaceID for the account ID.
func hasUnparsedAccountID(host string) bool {
	return hostQueryParams(host).AccountID == "" && hasQueryValue(host, "a", "account_id")
}

// hasQueryValue reports whether host's query has a non-empty value for one of
// keys. It scans the pairs by hand: url.ParseQuery fails on a bad escape in
// any pair, and Values.Get reads only the first value of a key.
func hasQueryValue(host string, keys ...string) bool {
	host, _, _ = strings.Cut(trimLoginHost(host), "#")
	_, query, ok := strings.Cut(host, "?")
	if !ok {
		return false
	}
	for pair := range strings.SplitSeq(query, "&") {
		key, value, _ := strings.Cut(pair, "=")
		if unescaped, err := url.QueryUnescape(key); err == nil {
			key = unescaped
		}
		if value != "" && slices.Contains(keys, key) {
			return true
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
