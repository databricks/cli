package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/spf13/cobra"
)

const (
	// orgIDQueryParam and workspaceIDQueryParam are the SPOG
	// (single-page-of-glass) URL convention used by the Databricks UI:
	// "?o=<workspace-id>" or "?w=<workspace-id>" identifies the workspace a
	// URL targets. When present on the path, we treat it as a per-call
	// override for the workspace routing identifier so that pasted SPOG URLs
	// route correctly without requiring --workspace-id. "w" is the new
	// spelling that matches the X-Databricks-Workspace-Id header; "o" stays
	// accepted for URLs already pasted from older UI builds, shell history,
	// or committed databricks.yml files. "o" takes precedence when both are
	// present to preserve the meaning of existing URLs.
	orgIDQueryParam       = "o"
	workspaceIDQueryParam = "w"
)

// accountSegmentRe matches a non-empty segment immediately after "accounts/",
// anchored at the start of the path or after a "/". Account-ID shape is
// deliberately opaque; the workspace-proxy list carves out SDK proxies that
// also live under /accounts/.
var accountSegmentRe = regexp.MustCompile(`(^|/)accounts/[^/]+`)

// Spec declares the api command.
var Spec = root.CommandSpec{
	Use:   "api",
	Short: "Perform Databricks API call",
	Build: buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.AddCommand(
		makeCommand(http.MethodGet),
		makeCommand(http.MethodHead),
		makeCommand(http.MethodPost),
		makeCommand(http.MethodPut),
		makeCommand(http.MethodPatch),
		makeCommand(http.MethodDelete),
	)
}

func makeCommand(method string) *cobra.Command {
	var (
		payload         flags.JsonFlag
		forceAccount    bool
		workspaceIDFlag string
	)

	command := &cobra.Command{
		Use:   strings.ToLower(method) + " PATH",
		Args:  root.ExactArgs(1),
		Short: fmt.Sprintf("Perform %s request", method),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := args[0]

			requestPath, request, err := buildRequest(method, path, &payload)
			if err != nil {
				return err
			}

			cfg := &config.Config{}

			// Profile precedence, mirroring MustWorkspaceClient: --profile flag,
			// then DATABRICKS_CONFIG_PROFILE (set here so our error messages name
			// the same profile the SDK loads), then the default profile below.
			profileFlag := cmd.Flag("profile")
			hasProfileFlag := profileFlag != nil && profileFlag.Value.String() != ""
			if hasProfileFlag {
				cfg.Profile = profileFlag.Value.String()
			}
			if cfg.Profile == "" {
				cfg.Profile = env.Get(cmd.Context(), "DATABRICKS_CONFIG_PROFILE")
			}

			if hasProfileFlag {
				// An explicit --profile wins over auth env vars; its host makes env
				// host normalization moot (#5096).
				cfg.Loaders = databrickscfg.ProfileAuthLoaders
			} else {
				auth.NormalizeDatabricksConfigFromEnv(cmd.Context(), cfg)
			}
			// Skips the default profile when DATABRICKS_HOST is set (#5616).
			root.ResolveDefaultProfile(cmd.Context(), cfg)

			if fakeworkspace.GetMode(cmd.Context()).Enabled {
				// The workspace is the one real mode would call, and the fake stands in for it.
				if err := refuseInFakeWorkspace(cmd, forceAccount, path); err != nil {
					return err
				}
				fakeCfg, err := root.FakeWorkspaceConfig(cmd.Context(), cfg)
				if root.TargetsAccount(err) {
					return root.RefuseInFakeWorkspace(cmd, accountCallsNotSupported)
				}
				if err != nil {
					return err
				}
				cfg = fakeCfg
			} else {
				httptransport.RetryReads(cfg)
			}

			api, err := client.New(cfg)
			if err != nil {
				return err
			}

			orgID, err := resolveOrgID(
				forceAccount,
				workspaceIDFlag,
				cmd.Flags().Changed("workspace-id"),
				normalizeWorkspaceID(cfg.WorkspaceID),
				path,
			)
			if err != nil {
				return err
			}

			headers := map[string]string{}
			if request != nil {
				headers["Content-Type"] = "application/json"
			}
			if orgID != "" {
				headers[auth.WorkspaceIDHeader] = orgID
			}

			// The SDK sends Accept: application/json for a struct target and,
			// with a Contents field, hands over the body (already buffered)
			// without decoding it, so renderResponse decides how to print a
			// text body instead of the SDK rejecting it as invalid JSON.
			var response rawResponse
			// A nil []byte must reach the SDK as a nil interface, or it would
			// be treated as an (empty) body.
			var requestData any
			if request != nil {
				requestData = request
			}
			err = api.Do(cmd.Context(), method, requestPath, headers, nil, requestData, &response)
			if err != nil {
				return err
			}
			defer response.Contents.Close()
			body, err := io.ReadAll(response.Contents)
			if err != nil {
				return fmt.Errorf("failed to read response body: %w", err)
			}
			return renderResponse(cmd.Context(), cmd.OutOrStdout(), root.OutputType(cmd), response.ContentType, body)
		},
	}

	command.Flags().Var(&payload, "json", `either inline JSON string, @path/to/file.json or @- (stdin) with the request; for GET, HEAD and DELETE its fields are sent as query parameters`)
	command.Flags().BoolVar(&forceAccount, "account", false,
		"Treat this call as account-scoped (skip the workspace routing identifier). Mutually exclusive with --workspace-id.")
	command.Flags().StringVar(&workspaceIDFlag, "workspace-id", "",
		"Override the workspace routing identifier on this call. Mutually exclusive with --account.")
	return command
}

const accountCallsNotSupported = "account-level calls are not supported"

// refuseInFakeWorkspace refuses, in fake workspace mode, the calls that the fake standing in
// for the workspace cannot answer: account-level calls and calls to a host of their own.
func refuseInFakeWorkspace(cmd *cobra.Command, forceAccount bool, path string) error {
	u, err := url.Parse(path)
	if err != nil {
		return fmt.Errorf("parse path: %w", err)
	}
	if u.Scheme != "" || u.Host != "" {
		return root.RefuseInFakeWorkspace(cmd, "a path that names a host is not supported")
	}
	isAccount, err := hasAccountSegment(path)
	if err != nil {
		return err
	}
	if forceAccount || isAccount {
		return root.RefuseInFakeWorkspace(cmd, accountCallsNotSupported)
	}
	return nil
}

// rawResponse is the response target for the SDK's Do: the body unread and
// the Content-Type that says how to render it.
type rawResponse struct {
	ContentType string        `json:"-" header:"Content-Type"`
	Contents    io.ReadCloser `json:"-"`
}

// buildRequest turns the path and the --json flag into the path and body
// passed to the SDK's Do. A nil body means no body and no Content-Type.
// Integers keep their exact value in both shapes: the body is the flag's bytes
// verbatim, and query parameters are formatted from json.Number.
//
// POST/PUT/PATCH send the --json bytes as the body. GET/DELETE/HEAD send the
// fields of a --json object as query parameters, appended to any query string
// the path already has.
func buildRequest(method, path string, payload *flags.JsonFlag) (string, []byte, error) {
	// Reject malformed input client-side with a positioned error (and the @file
	// source), matching the decoding path this replaced.
	if err := payload.Validate(); err != nil {
		return "", nil, err
	}
	raw, err := payload.Raw()
	if err != nil {
		return "", nil, err
	}
	if raw == nil {
		return path, nil, nil
	}
	switch method {
	case http.MethodGet, http.MethodDelete, http.MethodHead:
		query, err := encodeQuery(method, raw)
		if err != nil {
			return "", nil, err
		}
		return appendQuery(path, query), nil, nil
	default:
		// A literal `null` body decodes to no body on the SDK side; match that
		// rather than sending the four bytes "null".
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return path, nil, nil
		}
		return path, raw, nil
	}
}

// encodeQuery encodes the fields of a JSON object as a query string, the way
// the SDK encodes a map: keys sorted, values formatted with %v, spaces as %20,
// null fields dropped. A query parameter has no defined encoding for an array
// or an object here, so those are rejected instead of sent as Go's %v of them.
func encodeQuery(method string, raw []byte) (string, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return "", err
	}
	if value == nil {
		return "", nil
	}
	fields, ok := value.(map[string]any)
	if !ok {
		return "", fmt.Errorf("--json for a %s request must be a JSON object: its fields are sent as query parameters", method)
	}
	keys := slices.Sorted(maps.Keys(fields))
	var parts []string
	for _, key := range keys {
		switch v := fields[key].(type) {
		case nil:
			continue
		case string, bool, json.Number:
			parts = append(parts, queryEscape(key)+"="+queryEscape(fmt.Sprint(v)))
		case []any:
			return "", fmt.Errorf("--json field %q for a %s request is an array, but query parameters can only be strings, numbers or booleans; put it in the path's query string instead (for example ?%s=a&%s=b)", key, method, queryEscape(key), queryEscape(key))
		default:
			return "", fmt.Errorf("--json field %q for a %s request is an object, but query parameters can only be strings, numbers or booleans; put its fields in the path's query string instead", key, method)
		}
	}
	return strings.Join(parts, "&"), nil
}

func queryEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// appendQuery adds query to the query string path may already have, before
// a fragment if there is one.
func appendQuery(path, query string) string {
	if query == "" {
		return path
	}
	rest, fragment, hasFragment := strings.Cut(path, "#")
	base, existing, hasQuery := strings.Cut(rest, "?")
	switch {
	case !hasQuery:
		rest = base + "?" + query
	case existing == "" || strings.HasSuffix(existing, "&"):
		rest += query
	default:
		rest += "&" + query
	}
	if hasFragment {
		return rest + "#" + fragment
	}
	return rest
}

// renderResponse writes the API response. A JSON body is re-indented with its
// bytes otherwise preserved (integer literals beyond float64 precision and
// object key order included). A body that is not JSON is an error when the
// response says it is JSON (or says nothing) or HTML, and is written as is
// otherwise (CSV, XML, an event stream, plain text), except with --output json.
func renderResponse(ctx context.Context, w io.Writer, outputFormat flags.Output, contentType string, body []byte) error {
	if len(body) == 0 {
		if outputFormat != flags.OutputJSON && !isJSONContentType(contentType) && !isHTMLContentType(contentType) {
			// An empty text body (an empty CSV export) stays empty.
			return nil
		}
		// Empty body (204, HEAD, an empty 200, or any empty body with
		// --output json). Render `null`, as the decode-into-any path did.
		return cmdio.Render(ctx, nil)
	}
	// Unmarshaling into a json.RawMessage validates the body and keeps its
	// bytes minus the surrounding whitespace.
	var value json.RawMessage
	err := json.Unmarshal(body, &value)
	if err == nil {
		return cmdio.RenderJSONBytes(ctx, value)
	}
	// A sign-in page from a proxy or an expired session, detected as the SDK
	// does when the body was meant to be JSON.
	if isHTMLContentType(contentType) {
		return httpclient.ErrHTMLContent
	}
	if isJSONContentType(contentType) {
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")) {
			return httpclient.ErrHTMLContent
		}
		return fmt.Errorf("failed to unmarshal response body: %w", err)
	}
	if outputFormat == flags.OutputJSON {
		mediaType, _, _ := mime.ParseMediaType(contentType)
		return fmt.Errorf("the response is %s, not JSON; run without --output json to print it", mediaType)
	}
	_, err = w.Write(body)
	return err
}

// isJSONContentType reports whether a response with this Content-Type must
// have a JSON body. A missing Content-Type counts as JSON: the Databricks REST
// API is JSON unless it says otherwise.
func isJSONContentType(contentType string) bool {
	if contentType == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return true
	}
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

func isHTMLContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "text/html"
}

// normalizeWorkspaceID strips the CLI-only WorkspaceIDNone sentinel so the
// SDK's idiomatic "if cfg.WorkspaceID != \"\"" check produces the right call
// shape. The CLI persists "none" in .databrickscfg to mark profiles where the
// user explicitly skipped workspace selection; the SDK does not know about
// this sentinel and would otherwise send the literal "none" as a routing
// identifier.
func normalizeWorkspaceID(workspaceID string) string {
	if workspaceID == profile.WorkspaceIDNone {
		return ""
	}
	return workspaceID
}

// hasAccountSegment reports whether path is an account-scope API. The match
// runs on URL.Path, so query strings and fragments containing "/accounts/"
// can't trigger a false positive. Returns false for paths that match a known
// workspace-routed proxy from the proxy path tables.
func hasAccountSegment(rawPath string) (bool, error) {
	u, err := url.Parse(rawPath)
	if err != nil {
		return false, fmt.Errorf("parse path: %w", err)
	}
	p := u.Path
	if isWorkspaceProxyPath(p) {
		return false, nil
	}
	return accountSegmentRe.MatchString(p), nil
}

// extractWorkspaceIDFromQuery returns the workspace ID encoded in the path's
// query string (the SPOG URL convention). It checks "o" first, then "w";
// returns "" if neither is present or non-empty.
func extractWorkspaceIDFromQuery(rawPath string) (string, error) {
	u, err := url.Parse(rawPath)
	if err != nil {
		return "", fmt.Errorf("parse path: %w", err)
	}
	q := u.Query()
	if v := q.Get(orgIDQueryParam); v != "" {
		return v, nil
	}
	return q.Get(workspaceIDQueryParam), nil
}

// resolveOrgID picks the value (if any) for the workspace routing identifier
// based on flags, the resolved profile, and the path shape. Returns "" when
// no header should be sent.
func resolveOrgID(
	forceAccount bool,
	workspaceIDFlag string,
	workspaceIDFlagSet bool,
	cfgWorkspaceID string,
	path string,
) (string, error) {
	if forceAccount && workspaceIDFlagSet {
		return "", errors.New("--account and --workspace-id are mutually exclusive")
	}
	if forceAccount {
		return "", nil
	}
	if workspaceIDFlagSet {
		if workspaceIDFlag == "" {
			return "", errors.New("--workspace-id requires a value; use --account to scope this call to the account API")
		}
		return workspaceIDFlag, nil
	}
	workspaceIDFromQuery, err := extractWorkspaceIDFromQuery(path)
	if err != nil {
		return "", err
	}
	if workspaceIDFromQuery != "" {
		return workspaceIDFromQuery, nil
	}
	isAccount, err := hasAccountSegment(path)
	if err != nil {
		return "", err
	}
	if isAccount {
		return "", nil
	}
	return cfgWorkspaceID, nil
}
