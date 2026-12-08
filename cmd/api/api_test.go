package api

import (
	"errors"
	"net/http"
	"testing"
	"testing/iotest"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasAccountSegment(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"account UUID", "/api/2.0/accounts/123e4567-e89b-12d3-a456-426614174000/ip-access-lists", true},
		{"AIP resource-name shape", "/api/networking/v1/accounts/123e4567-e89b-12d3-a456-426614174000/endpoints/abc", true},
		{"iamv2 account API", "/api/2.0/identity/accounts/123e4567-e89b-12d3-a456-426614174000/workspaces/123/workspaceAccessDetails/abc", true},
		{"non-UUID account ID", "/api/2.0/accounts/abc/foo", true},
		{"hyphenated short ID", "/api/2.0/accounts/abc-123/network-policies", true},
		{"substituted any-shape ID", "/api/2.0/accounts/some-account/oauth2/published-app-integrations", true},

		{"deny-listed exact rule-sets", "/api/2.0/preview/accounts/access-control/rule-sets", false},
		{"deny-listed exact assignable-roles", "/api/2.0/preview/accounts/access-control/assignable-roles", false},
		{"exact-list miss falls to regex (rule-sets/foo)", "/api/2.0/preview/accounts/access-control/rule-sets/foo", true},
		{"exact-list miss falls to regex (assignable-roles-extra)", "/api/2.0/preview/accounts/access-control/assignable-roles-extra", true},
		{"deny-listed prefix servicePrincipals", "/api/2.0/accounts/servicePrincipals/abc-123/credentials/secrets", false},

		{"no accounts segment", "/api/2.0/clusters/list", false},
		{"segment ends in accounts (boundary)", "/api/2.0/some-accounts/abc/foo", false},

		{"query string preserved on match", "/api/2.0/accounts/abc-123?include=foo", true},
		{"query string with /accounts/ does not match", "/api/2.0/clusters/list?next=/accounts/foo", false},
		{"fragment with accounts/ does not match", "/api/2.0/clusters/list#accounts/foo", false},

		{"absolute URL, account path", "https://ignored.example.com/api/2.0/accounts/abc/foo?include=x", true},
		{"absolute URL, query-string accounts/ does not match", "https://ignored.example.com/api/2.0/clusters/list?next=/accounts/foo", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := hasAccountSegment(c.path)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestExtractWorkspaceIDFromQuery(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"no query string", "/api/2.0/clusters/list", ""},
		{"o param present", "/api/2.2/jobs/list?o=7474644166319138", "7474644166319138"},
		{"o param empty", "/api/2.0/clusters/list?o=", ""},
		{"o among other params first", "/api/2.0/clusters/list?o=123&foo=bar", "123"},
		{"o among other params last", "/api/2.0/clusters/list?foo=bar&o=123", "123"},
		{"unrelated o-prefixed param ignored", "/api/2.0/clusters/list?other=1", ""},
		{"absolute URL", "https://example.com/api/2.0/clusters/list?o=42", "42"},
		{"first value wins on duplicate", "/api/2.0/clusters/list?o=1&o=2", "1"},
		{"w param present", "/api/2.2/jobs/list?w=7474644166319138", "7474644166319138"},
		{"w param empty", "/api/2.0/clusters/list?w=", ""},
		{"w among other params", "/api/2.0/clusters/list?foo=bar&w=123", "123"},
		{"o wins over w when both present", "/api/2.0/clusters/list?o=111&w=222", "111"},
		{"w used when o is empty", "/api/2.0/clusters/list?o=&w=222", "222"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := extractWorkspaceIDFromQuery(c.path)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestResolveOrgID(t *testing.T) {
	const (
		workspacePath   = "/api/2.0/clusters/list"
		accountPath     = "/api/2.0/accounts/abc-123/network-policies"
		proxyPath       = "/api/2.0/preview/accounts/access-control/rule-sets"
		spogPath        = "/api/2.2/jobs/list?o=7474644166319138"
		spogPathW       = "/api/2.2/jobs/list?w=7474644166319138"
		spogAccountPath = "/api/2.0/accounts/abc-123/network-policies?o=7474644166319138"
		spogWorkspaceID = "7474644166319138"
		resolvedWSID    = "900800700600"
		flagWSID        = "999"
	)

	cases := []struct {
		name             string
		forceAccount     bool
		workspaceIDFlag  string
		flagSet          bool
		cfgWorkspaceID   string
		path             string
		want             string
		wantErrSubstring string
	}{
		{
			name:           "empty WorkspaceID + workspace path -> no identifier",
			cfgWorkspaceID: "",
			path:           workspacePath,
			want:           "",
		},
		{
			name:           "WorkspaceID set + workspace path -> sends identifier",
			cfgWorkspaceID: resolvedWSID,
			path:           workspacePath,
			want:           resolvedWSID,
		},
		{
			name:           "WorkspaceID set + account path -> no identifier (auto-detect)",
			cfgWorkspaceID: resolvedWSID,
			path:           accountPath,
			want:           "",
		},
		{
			name:           "WorkspaceID set + workspace-routed proxy under accounts/",
			cfgWorkspaceID: resolvedWSID,
			path:           proxyPath,
			want:           resolvedWSID,
		},
		{
			name:           "--account on workspace path",
			forceAccount:   true,
			cfgWorkspaceID: resolvedWSID,
			path:           workspacePath,
			want:           "",
		},
		{
			name:            "--workspace-id overrides resolved value",
			workspaceIDFlag: flagWSID,
			flagSet:         true,
			cfgWorkspaceID:  resolvedWSID,
			path:            workspacePath,
			want:            flagWSID,
		},
		{
			name:            "--workspace-id on account path still overrides",
			workspaceIDFlag: flagWSID,
			flagSet:         true,
			cfgWorkspaceID:  resolvedWSID,
			path:            accountPath,
			want:            flagWSID,
		},
		{
			name:             "--workspace-id empty value -> error",
			workspaceIDFlag:  "",
			flagSet:          true,
			cfgWorkspaceID:   resolvedWSID,
			path:             workspacePath,
			wantErrSubstring: "--workspace-id requires a value",
		},
		{
			name:             "--account and --workspace-id both set -> error",
			forceAccount:     true,
			workspaceIDFlag:  flagWSID,
			flagSet:          true,
			cfgWorkspaceID:   resolvedWSID,
			path:             workspacePath,
			wantErrSubstring: "mutually exclusive",
		},
		{
			name:           "?o=<id> sets identifier when no flag and no profile WorkspaceID",
			cfgWorkspaceID: "",
			path:           spogPath,
			want:           spogWorkspaceID,
		},
		{
			name:           "?o=<id> overrides profile WorkspaceID",
			cfgWorkspaceID: resolvedWSID,
			path:           spogPath,
			want:           spogWorkspaceID,
		},
		{
			name:            "--workspace-id wins over ?o=",
			workspaceIDFlag: flagWSID,
			flagSet:         true,
			cfgWorkspaceID:  resolvedWSID,
			path:            spogPath,
			want:            flagWSID,
		},
		{
			name:           "--account wins over ?o=",
			forceAccount:   true,
			cfgWorkspaceID: resolvedWSID,
			path:           spogPath,
			want:           "",
		},
		{
			name:           "?o= on /accounts/ path still routes to that workspace",
			cfgWorkspaceID: "",
			path:           spogAccountPath,
			want:           spogWorkspaceID,
		},
		{
			name:           "?w=<id> sets identifier when no flag and no profile WorkspaceID",
			cfgWorkspaceID: "",
			path:           spogPathW,
			want:           spogWorkspaceID,
		},
		{
			name:           "?w=<id> overrides profile WorkspaceID",
			cfgWorkspaceID: resolvedWSID,
			path:           spogPathW,
			want:           spogWorkspaceID,
		},
		{
			name:            "--workspace-id wins over ?w=",
			workspaceIDFlag: flagWSID,
			flagSet:         true,
			cfgWorkspaceID:  resolvedWSID,
			path:            spogPathW,
			want:            flagWSID,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveOrgID(c.forceAccount, c.workspaceIDFlag, c.flagSet, c.cfgWorkspaceID, c.path)
			if c.wantErrSubstring != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.wantErrSubstring)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

// TestBuildRequest covers how --json is turned into the path and body passed
// to the SDK: verbatim bytes for body methods (so large integers survive),
// query parameters for query-string methods (exact integers too), and
// client-side rejection of malformed JSON with a positioned error.
func TestBuildRequest(t *testing.T) {
	// A >2^53 integer whose low digits a float64 round-trip would drop.
	const bigJSON = `{"job_id": 18000000000000000123}`

	t.Run("no --json -> nil body", func(t *testing.T) {
		var p flags.JsonFlag
		path, body, err := buildRequest(http.MethodPost, "/x", &p)
		require.NoError(t, err)
		assert.Equal(t, "/x", path)
		assert.Nil(t, body)
	})

	// Body methods send the bytes verbatim, unchanged from the flag.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
		t.Run(method+" sends verbatim bytes", func(t *testing.T) {
			var p flags.JsonFlag
			require.NoError(t, p.Set(bigJSON))
			path, body, err := buildRequest(method, "/x?a=1", &p)
			require.NoError(t, err)
			assert.Equal(t, "/x?a=1", path)
			assert.Equal(t, []byte(bigJSON), body)
		})
	}

	// A literal `null` maps to no body, not the four bytes "null".
	t.Run("body method maps null to no body", func(t *testing.T) {
		var p flags.JsonFlag
		require.NoError(t, p.Set(`null`))
		_, body, err := buildRequest(http.MethodPost, "/x", &p)
		require.NoError(t, err)
		assert.Nil(t, body)
	})

	// Query-string methods keep a large integer exact (not 1.8e+19) and send
	// no body.
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodHead} {
		t.Run(method+" sends exact integers as query parameters", func(t *testing.T) {
			var p flags.JsonFlag
			require.NoError(t, p.Set(bigJSON))
			path, body, err := buildRequest(method, "/x", &p)
			require.NoError(t, err)
			assert.Equal(t, "/x?job_id=18000000000000000123", path)
			assert.Nil(t, body)
		})
	}

	// A failed read of --json @- is an error, not a request without a body.
	t.Run("stdin read error is reported", func(t *testing.T) {
		var p flags.JsonFlag
		p.SetStdin(iotest.ErrReader(errors.New("boom")))
		require.NoError(t, p.Set("@-"))
		_, _, err := buildRequest(http.MethodPost, "/x", &p)
		assert.EqualError(t, err, "read stdin: boom")
	})

	// Malformed JSON is rejected client-side with the positioned error, on
	// both branches.
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		t.Run(method+" rejects malformed JSON with a positioned error", func(t *testing.T) {
			var p flags.JsonFlag
			require.NoError(t, p.Set(`{"a": 1,}`))
			_, _, err := buildRequest(method, "/x", &p)
			assert.ErrorContains(t, err, "error decoding JSON at (inline):1:8")
		})
	}
}

func TestEncodeQuery(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		want    string
		wantErr string
	}{
		{
			name: "null sends no parameters",
			json: `null`,
		},
		{
			name: "keys sorted, spaces as %20, null fields dropped, zero values kept",
			json: `{"z": "a b", "a": false, "n": 0, "e": "", "x": null}`,
			want: "a=false&e=&n=0&z=a%20b",
		},
		{
			name:    "array field",
			json:    `{"tags": ["x"]}`,
			wantErr: `--json field "tags" for a GET request is an array`,
		},
		{
			name:    "array field with a key that needs escaping",
			json:    `{"a b\n": ["x"]}`,
			wantErr: `(for example ?a%20b%0A=a&a%20b%0A=b)`,
		},
		{
			name:    "object field",
			json:    `{"nested": {"k": true}}`,
			wantErr: `--json field "nested" for a GET request is an object`,
		},
		{
			name:    "not an object",
			json:    `[1, 2]`,
			wantErr: "--json for a GET request must be a JSON object",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeQuery(http.MethodGet, []byte(tc.json))
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestAppendQuery(t *testing.T) {
	cases := []struct {
		path  string
		query string
		want  string
	}{
		{
			path: "/x",
			want: "/x",
		},
		{
			path:  "/x",
			query: "b=2",
			want:  "/x?b=2",
		},
		{
			path:  "/x?a=1",
			query: "b=2",
			want:  "/x?a=1&b=2",
		},
		{
			path:  "/x?",
			query: "b=2",
			want:  "/x?b=2",
		},
		{
			path:  "/x?a=1&",
			query: "b=2",
			want:  "/x?a=1&b=2",
		},
		{
			path:  "/x?a=why?",
			query: "b=2",
			want:  "/x?a=why?&b=2",
		},
		{
			path:  "/x?a=1#frag",
			query: "b=2",
			want:  "/x?a=1&b=2#frag",
		},
		{
			path:  "/x#frag?c",
			query: "b=2",
			want:  "/x?b=2#frag?c",
		},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			assert.Equal(t, tc.want, appendQuery(tc.path, tc.query))
		})
	}
}

// TestRenderResponse covers the paths of the response renderer: an empty
// body renders `null`, a JSON body is re-indented with its integer literals
// intact, and a non-JSON body is an error or printed as is depending on the
// Content-Type.
func TestRenderResponse(t *testing.T) {
	t.Run("empty body renders null", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputText, "application/json", nil))
		assert.Equal(t, "null\n", out.String())
	})

	t.Run("large integer preserved and indented", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputText, "application/json", []byte(`{"job_id":18000000000000000123}`+"\n")))
		assert.Equal(t, "{\n  \"job_id\": 18000000000000000123\n}\n", out.String())
	})

	t.Run("JSON body with a text Content-Type is still rendered as JSON", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputText, "text/plain; charset=utf-8", []byte(`{"a":1}`)))
		assert.Equal(t, "{\n  \"a\": 1\n}\n", out.String())
	})

	t.Run("text body with a text Content-Type is printed as is", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputText, "text/csv; charset=utf-8", []byte("a,b\n1,2\n")))
		assert.Equal(t, "a,b\n1,2\n", out.String())
	})

	for _, contentType := range []string{"", "application/json", "application/problem+json", "not a media type;;"} {
		t.Run("text body with Content-Type "+contentType+" is an error", func(t *testing.T) {
			ctx, out := cmdio.NewTestContextWithStdout(t.Context())
			err := renderResponse(ctx, out, flags.OutputText, contentType, []byte("a,b"))
			assert.ErrorContains(t, err, "failed to unmarshal response body")
			assert.Empty(t, out.String())
		})
	}

	for _, tc := range []struct {
		name        string
		contentType string
		body        string
	}{
		{
			name:        "HTML body with an HTML Content-Type",
			contentType: "text/html; charset=utf-8",
			body:        "\r\n<!DOCTYPE html><html></html>",
		},
		{
			name: "HTML-looking body with no Content-Type",
			body: "\n<html></html>",
		},
		{
			name:        "non-HTML body with an HTML Content-Type",
			contentType: "text/html",
			body:        "Sign in",
		},
	} {
		t.Run(tc.name+" is the SDK's HTML error", func(t *testing.T) {
			ctx, out := cmdio.NewTestContextWithStdout(t.Context())
			err := renderResponse(ctx, out, flags.OutputText, tc.contentType, []byte(tc.body))
			assert.ErrorIs(t, err, httpclient.ErrHTMLContent)
			assert.Empty(t, out.String())
		})
	}

	t.Run("XML body is printed as is", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputText, "application/xml", []byte("<project/>")))
		assert.Equal(t, "<project/>", out.String())
	})

	t.Run("empty text body prints nothing", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputText, "text/csv", nil))
		assert.Empty(t, out.String())
	})

	t.Run("text body with --output json names the media type", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		err := renderResponse(ctx, out, flags.OutputJSON, "text/csv; charset=utf-8", []byte("a,b"))
		assert.EqualError(t, err, "the response is text/csv, not JSON; run without --output json to print it")
		assert.Empty(t, out.String())
	})

	t.Run("empty text body with --output json renders null", func(t *testing.T) {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, renderResponse(ctx, out, flags.OutputJSON, "text/csv", nil))
		assert.Equal(t, "null\n", out.String())
	})
}

// TestNormalizeWorkspaceID covers the helper that strips the CLI-only
// WorkspaceIDNone sentinel. RunE calls this directly before resolveOrgID, so
// a regression here would surface as the literal "none" being sent on the
// wire.
func TestNormalizeWorkspaceID(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"sentinel stripped to empty", profile.WorkspaceIDNone, ""},
		{"empty passes through", "", ""},
		{"normal value passes through", "900800700600", "900800700600"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, normalizeWorkspaceID(c.in))
		})
	}
}
