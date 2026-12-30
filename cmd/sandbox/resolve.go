package sandbox

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"uuid"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
)

// cacheProfile returns the key the local sandbox cache is stored under: the
// profile name if set, else the host.
func cacheProfile(w *databricks.WorkspaceClient) string {
	if w.Config.Profile != "" {
		return w.Config.Profile
	}
	return w.Config.Host
}

// resolveLocalID maps a user-typed argument to a sandbox ID using only
// the local state cache — no API calls. Resolution order:
//
//  1. Exact ID match → return arg unchanged. Anyone scripting against
//     IDs (or pasting an ID they already know) gets the fast path.
//  2. Exact name match in the cache:
//     - One match → return that sandbox's ID.
//     - Several matches → error with the candidate IDs, since the
//     server allows multiple sandboxes to share a `--name` and the
//     CLI must not silently guess which one was meant.
//  3. No match → pass the arg through. It's either an ID the cache
//     hasn't seen yet (fresh sandbox created elsewhere; the user just
//     hasn't run `sandbox list` since) or a typo. Either way the next
//     API call surfaces a clean 404 instead of us refusing locally.
//
// This is intentionally an offline shortcut, so a cached name can be
// stale: after a rename elsewhere it may map to a sandbox that no longer
// has that name. Callers that already read the sandbox can use
// resolveLocalIDByName and checkCachedName instead. Run `sandbox list` to
// refresh.
func resolveLocalID(ctx context.Context, profile, arg string) (string, error) {
	id, _, err := resolveLocalIDByName(ctx, profile, arg)
	return id, err
}

// resolveLocalIDByName is resolveLocalID that also reports whether the ID
// came from a cached name match.
func resolveLocalIDByName(ctx context.Context, profile, arg string) (string, bool, error) {
	if id, ok := strings.CutPrefix(arg, "sandboxes/"); ok {
		arg = id
		if err := validateSandboxID(arg); err != nil {
			return "", false, err
		}
		return arg, false, nil
	}
	if arg == "" {
		return "", false, errors.New("empty sandbox identifier")
	}

	sbs := getSandboxes(ctx, profile)

	for _, s := range sbs {
		if s.ID == arg {
			return arg, false, nil
		}
	}

	var matches []cachedSandbox
	for _, s := range sbs {
		if s.Name != "" && s.Name == arg {
			matches = append(matches, s)
		}
	}

	switch len(matches) {
	case 0:
		return arg, false, nil
	case 1:
		return matches[0].ID, true, nil
	default:
		ids := make([]string, len(matches))
		for i, m := range matches {
			ids[i] = m.ID
		}
		return "", false, fmt.Errorf(
			"name %q is ambiguous in local cache; sandboxes with this name: %s — pass the ID directly",
			arg, strings.Join(ids, ", "),
		)
	}
}

// checkCachedName returns an error when sb, found through the cached name,
// no longer has that name on the server. The cache may hold the trimmed
// label (list) or the name as typed (create), so either form matches.
//
// On a mismatch it clears the cached name, so the stale name stops
// resolving to sb. It doesn't cache the server's name instead: that name
// can be another sandbox's ID the cache hasn't seen, and caching it would
// send commands by that ID to sb.
func checkCachedName(ctx context.Context, profile, name string, sb *sdk.Sandbox) error {
	if name == sandboxLabel(sb) || name == sb.DisplayName {
		return nil
	}
	_ = upsertSandbox(ctx, profile, sandboxResourceID(sb), "")
	now := fmt.Sprintf("is now named %q", sandboxLabel(sb))
	if strings.TrimSpace(sb.DisplayName) == "" {
		now = "no longer has a name"
	}
	return fmt.Errorf("the local cache maps %q to sandbox %s, which %s — run `databricks sandbox list` to refresh the cache, or pass sandboxes/<id>", name, sandboxResourceID(sb), now)
}

// sandboxIDFormat is the format the API requires of sandbox IDs (see
// CreateSandboxRequest.SandboxId in the SDK).
var sandboxIDFormat = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
})

// couldBeSandboxID reports whether the API would accept s as a sandbox ID:
// sandboxIDFormat, and not a hyphenated UUID. uuid.Parse also accepts 32 hex
// digits without hyphens, which the format allows, so the length check keeps
// it to the hyphenated form (libs/testserver checks the same).
func couldBeSandboxID(s string) bool {
	if !sandboxIDFormat().MatchString(s) {
		return false
	}
	_, err := uuid.Parse(s)
	return len(s) != 36 || err != nil
}

// checkNameIsNotID returns an error when name, which resolved through the
// cache to sb, is also the ID of another sandbox on the server. The cache
// resolves names before IDs it hasn't seen, so the user may have meant that
// other sandbox; delete can't guess which one.
func checkNameIsNotID(ctx context.Context, api *sandboxAPI, name string, sb *sdk.Sandbox) error {
	if !couldBeSandboxID(name) {
		// No sandbox can have this ID, so the name names only sb. Looking it
		// up could only fail, and would block deleting by such a name.
		return nil
	}
	_, err := api.get(ctx, name)
	switch {
	case err == nil:
		return fmt.Errorf("%q is both the name of sandbox %s and the ID of another sandbox — pass sandboxes/%s or sandboxes/%s to say which one to delete", name, sandboxResourceID(sb), sandboxResourceID(sb), name)
	case errors.Is(err, apierr.ErrNotFound):
		// No sandbox has this ID, so the name is the only match.
		return nil
	default:
		// Any other answer leaves open that the user meant a sandbox with
		// this ID, and deleting the name match instead is what this check
		// prevents.
		return fmt.Errorf("failed to check whether %q is also a sandbox ID: %w — pass sandboxes/%s to delete the sandbox named %q", name, err, sandboxResourceID(sb), name)
	}
}

// defaultSandboxHint ends the errors for a missing or stale default sandbox.
const defaultSandboxHint = "run `databricks sandbox create` to provision one, or `databricks sandbox default <id>` to set an existing sandbox as the default"

// resolveSandbox returns the ID of the sandbox named by arg, or of the
// profile's default sandbox when arg is empty, and the sandbox as the server
// reports it. The entry is nil when the lookup failed with an error other than
// not-found or a rejected request: those only warn, so a transient API hiccup
// doesn't block a connection the gateway can still route.
func resolveSandbox(ctx context.Context, api *sandboxAPI, profile, arg string) (string, *sdk.Sandbox, error) {
	var sandboxID string
	if arg == "" {
		if sandboxID = getDefault(ctx, profile); sandboxID == "" {
			return "", nil, errors.New("no default sandbox configured — " + defaultSandboxHint)
		}
	} else {
		resolved, err := resolveLocalID(ctx, profile, arg)
		if err != nil {
			return "", nil, err
		}
		sandboxID = resolved
	}
	if err := validateSandboxID(sandboxID); err != nil {
		return "", nil, err
	}

	sb, err := api.get(ctx, sandboxID)
	switch {
	case err == nil:
		return sandboxID, sb, nil
	case errors.Is(err, apierr.ErrNotFound) && arg == "":
		// A stale default is almost always user-correctable (deleted from
		// another machine, reaped by an admin); fail fast with an actionable
		// message.
		_ = clearDefault(ctx, profile)
		return "", nil, fmt.Errorf("saved default %q no longer exists (cleared) — %s", sandboxID, defaultSandboxHint)
	case errors.Is(err, apierr.ErrNotFound):
		return "", nil, fmt.Errorf("no sandbox named %q — `databricks sandbox list` shows available IDs", sandboxID)
	case errors.Is(err, apierr.ErrBadRequest):
		return "", nil, fmt.Errorf("failed to look up sandbox %s: %w", sandboxID, err)
	default:
		warn(ctx, fmt.Sprintf("Could not resolve sandbox %s: %v", sandboxID, err))
		return sandboxID, nil, nil
	}
}

// validateSandboxID rejects IDs that are not a single path segment. Commands
// put the ID in workspace URL paths, and the workspace decodes an escaped "/",
// so a separator or dot segment would move a request onto another API with the
// caller's credentials.
func validateSandboxID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\?#%`) || strings.ContainsFunc(id, unicode.IsSpace) {
		return fmt.Errorf("invalid sandbox ID %q", id)
	}
	return nil
}
