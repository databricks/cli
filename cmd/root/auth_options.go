package root

import (
	"context"
	"net/http"

	"github.com/databricks/databricks-sdk-go/config"
)

type skipPrompt int

var skipPromptKey skipPrompt

// SkipPrompt allows to skip prompt for profile configuration in MustWorkspaceClient.
//
// When calling MustWorkspaceClient we want to be able to customize if to show prompt or not.
// Since we can't change function interface, in the code we only have an access to `cmd` object.
// Command struct does not have any state flag which indicates that it's being called in completion mode and
// thus the Context object seems to be the only viable option for us to configure prompt behavior based on
// the context it's executed from.
func SkipPrompt(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipPromptKey, true)
}

// shouldSkipPrompt returns whether or not [SkipPrompt] has been set on the specified context.
func shouldSkipPrompt(ctx context.Context) bool {
	skipPrompt, ok := ctx.Value(skipPromptKey).(bool)
	return ok && skipPrompt
}

type skipLoadBundle int

var skipLoadBundleKey skipLoadBundle

// SkipLoadBundle instructs [MustWorkspaceClient] to never try and load a bundle for configuration options.
//
// This is used for the sync command, where we need to ensure that a bundle configuration never taints
// the authentication setup as prepared in the environment (by our VS Code extension).
// Once the VS Code extension fully builds on bundles, we can remove this check again.
func SkipLoadBundle(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipLoadBundleKey, true)
}

// shouldSkipLoadBundle returns whether or not [SkipLoadBundle] has been set on the specified context.
func shouldSkipLoadBundle(ctx context.Context) bool {
	skipLoadBundle, ok := ctx.Value(skipLoadBundleKey).(bool)
	return ok && skipLoadBundle
}

type skipTokenRefreshKey struct{}

// SkipTokenRefresh makes the config that [MustWorkspaceClient] and
// [MustAccountClient] build use auth.CredentialsWithoutRefresh: a cached
// OAuth token is used only while it is valid, never refreshed. It is for
// best-effort auth that the command may abandon at exit, where an unfinished
// refresh could lose the server's rotated single-use refresh token.
//
// It applies to that config only. A bundle's workspace client and the config
// of a profile picked interactively still refresh, so combine it with
// [SkipLoadBundle] and [SkipPrompt].
func SkipTokenRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipTokenRefreshKey{}, true)
}

// shouldSkipTokenRefresh returns whether or not [SkipTokenRefresh] has been set on the specified context.
func shouldSkipTokenRefresh(ctx context.Context) bool {
	skip, ok := ctx.Value(skipTokenRefreshKey{}).(bool)
	return ok && skip
}

type httpTransportKey struct{}

// WithHTTPTransport makes the config that [MustWorkspaceClient] builds use the HTTP transport
// that newTransport returns for it. newTransport gets the config before it is resolved, so a
// transport that depends on the config's attributes must read them when it is used.
//
// It applies to that config only. A bundle's workspace client and the config of a profile
// picked interactively use their default transport, so combine it with [SkipLoadBundle] and
// [SkipPrompt].
func WithHTTPTransport(ctx context.Context, newTransport func(*config.Config) http.RoundTripper) context.Context {
	return context.WithValue(ctx, httpTransportKey{}, newTransport)
}

// httpTransport returns the function set by [WithHTTPTransport], or nil.
func httpTransport(ctx context.Context) func(*config.Config) http.RoundTripper {
	newTransport, _ := ctx.Value(httpTransportKey{}).(func(*config.Config) http.RoundTripper)
	return newTransport
}

type withoutGlobalLoggerKey struct{}

// WithoutGlobalLogger keeps [Tree.Execute] from mutating process-global loggers
// (slog.SetDefault and the standard log package) so parallel in-process CLI runs
// do not race.
func WithoutGlobalLogger(ctx context.Context) context.Context {
	return context.WithValue(ctx, withoutGlobalLoggerKey{}, true)
}

func withoutGlobalLogger(ctx context.Context) bool {
	v, _ := ctx.Value(withoutGlobalLoggerKey{}).(bool)
	return v
}
