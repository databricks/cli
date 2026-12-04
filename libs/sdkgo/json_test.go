package sdkgo

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	clusterpoliciesv2 "github.com/databricks/sdk-go/clusterpolicies/v2"
	postgresv1 "github.com/databricks/sdk-go/postgres/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const climodPath = "../../.codegen/climod/.codegen/cli.json"

// requestPair is the same message in the classic SDK and in sdk-go.
type requestPair struct {
	schema  string
	classic func() any
	sdkGo   func() Message
}

var (
	createPolicy = requestPair{
		schema:  "clusterpolicies/v2.CreatePolicyRequest",
		classic: func() any { return &compute.CreatePolicy{} },
		sdkGo:   func() Message { return &clusterpoliciesv2.CreatePolicyRequest{} },
	}
	endpoint = requestPair{
		schema:  "postgres/v1.Endpoint",
		classic: func() any { return &postgres.Endpoint{} },
		sdkGo:   func() Message { return &postgresv1.Endpoint{} },
	}
	branch = requestPair{
		schema:  "postgres/v1.Branch",
		classic: func() any { return &postgres.Branch{} },
		sdkGo:   func() Message { return &postgresv1.Branch{} },
	}
	project = requestPair{
		schema:  "postgres/v1.Project",
		classic: func() any { return &postgres.Project{} },
		sdkGo:   func() Message { return &postgresv1.Project{} },
	}
)

func loadClimod(t *testing.T) *Mapping {
	data, err := os.ReadFile(climodPath)
	require.NoError(t, err)
	var m Mapping
	require.NoError(t, json.Unmarshal(data, &m))
	return &m
}

func TestUnmarshalJSONFlagMatchesClassic(t *testing.T) {
	m := loadClimod(t)

	cases := []struct {
		name    string
		request requestPair
		input   string
		// file passes the input as @file instead of inline.
		file bool
		// want is the request's JSON after decoding.
		want string
		// diags are the summaries of the diagnostics, in order.
		diags []string
	}{
		{
			name:    "quoted integers and booleans",
			request: endpoint,
			input:   `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_WRITE", "disabled": "true", "group": {"min": "1", "max": "2", "enable_readable_secondaries": "false"}}}`,
			want:    `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_WRITE", "disabled": true, "group": {"min": 1, "max": 2, "enable_readable_secondaries": false}}}`,
		},
		{
			name:    "unknown field",
			request: createPolicy,
			input:   `{"name": "p", "display_name": "q"}`,
			want:    `{"name": "p"}`,
			diags:   []string{"unknown field: display_name"},
		},
		{
			name:    "nested unknown fields",
			request: createPolicy,
			input:   `{"libraries": [{"whl": "a.whl", "wheel": "b.whl"}, {"pypi": {"package": "x", "version": "1"}}]}`,
			want:    `{"libraries": [{"whl": "a.whl"}, {"pypi": {"package": "x"}}]}`,
			diags:   []string{"unknown field: wheel", "unknown field: version"},
		},
		{
			name:    "oneof members",
			request: createPolicy,
			input:   `{"libraries": [{"jar": "a.jar"}, {"pypi": {"package": "x", "repo": "r"}}, {"maven": {"coordinates": "g:a:1"}}]}`,
			want:    `{"libraries": [{"jar": "a.jar"}, {"pypi": {"package": "x", "repo": "r"}}, {"maven": {"coordinates": "g:a:1"}}]}`,
		},
		{
			name:    "enum",
			request: endpoint,
			input:   `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_ONLY"}}`,
			want:    `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_ONLY"}}`,
		},
		{
			name:    "enum value missing from the mapping",
			request: endpoint,
			input:   `{"spec": {"endpoint_type": "ENDPOINT_TYPE_NEW"}}`,
			want:    `{"spec": {"endpoint_type": "ENDPOINT_TYPE_NEW"}}`,
		},
		{
			name:    "int64 above 2^53",
			request: createPolicy,
			input:   `{"max_clusters_per_user": 9007199254740993}`,
			want:    `{"max_clusters_per_user": 9007199254740993}`,
		},
		{
			name:    "quoted int64 above 2^53",
			request: createPolicy,
			input:   `{"max_clusters_per_user": "9007199254740993"}`,
			want:    `{"max_clusters_per_user": 9007199254740993}`,
		},
		{
			name:    "timestamps",
			request: branch,
			input:   `{"spec": {"expire_time": "2027-01-02T03:04:05Z", "source_branch_time": "2026-12-01T00:00:00Z"}}`,
			want:    `{"spec": {"expire_time": "2027-01-02T03:04:05Z", "source_branch_time": "2026-12-01T00:00:00Z"}}`,
		},
		{
			name:    "durations",
			request: branch,
			input:   `{"spec": {"ttl": "86400s"}}`,
			want:    `{"spec": {"ttl": "86400s"}}`,
		},
		{
			name:    "maps",
			request: endpoint,
			input:   `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_WRITE", "settings": {"pg_settings": {"max_connections": 100, "work_mem": "4MB"}}}}`,
			want:    `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_WRITE", "settings": {"pg_settings": {"max_connections": "100", "work_mem": "4MB"}}}}`,
		},
		{
			name:    "arrays",
			request: project,
			input:   `{"spec": {"custom_tags": [{"key": "team", "value": "a"}, {"key": "cost", "value": 7}]}}`,
			want:    `{"spec": {"custom_tags": [{"key": "team", "value": "a"}, {"key": "cost", "value": "7"}]}}`,
		},
		{
			name:    "file",
			request: createPolicy,
			input:   "{\n  \"name\": \"p\",\n  \"display_name\": \"q\"\n}\n",
			file:    true,
			want:    `{"name": "p"}`,
			diags:   []string{"unknown field: display_name"},
		},
		{
			name:    "invalid shape",
			request: createPolicy,
			input:   `[{"name": "p"}]`,
			want:    `{}`,
			diags:   []string{"expected map, found sequence", "Invalid command input"},
		},
		{
			name:    "invalid nested shape",
			request: createPolicy,
			input:   `{"name": "p", "libraries": {"jar": "a.jar"}}`,
			want:    `{"name": "p"}`,
			diags:   []string{"expected sequence, found map"},
		},
		{
			name:    "invalid nested scalars",
			request: endpoint,
			input:   `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_WRITE", "disabled": "maybe", "autoscaling_limit_min_cu": null, "autoscaling_limit_max_cu": "fast"}}`,
			want:    `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_WRITE"}}`,
			diags:   []string{"expected bool, found string", "expected a float value, found null", `cannot parse "fast" as a floating point number`},
		},
		{
			name:    "invalid and converted top-level scalars",
			request: createPolicy,
			input:   `{"max_clusters_per_user": "many", "name": 7}`,
			want:    `{"name": "7"}`,
			diags:   []string{`cannot parse "many" as an integer`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := tc.input
			if tc.file {
				path := filepath.Join(t.TempDir(), "request.json")
				require.NoError(t, os.WriteFile(path, []byte(tc.input), 0o644))
				value = "@" + path
			}
			assertSameDecoding(t, m, tc.request.schema, value, tc.request.classic(), tc.request.sdkGo(), tc.want, tc.diags)
		})
	}
}

// TestUnmarshalJSONFlagKeepsFields checks that, as with Unmarshal, the
// fields set before the --json input are kept unless the input sets them.
func TestUnmarshalJSONFlagKeepsFields(t *testing.T) {
	m := loadClimod(t)

	cases := []struct {
		name    string
		schema  string
		input   string
		classic any
		sdkGo   Message
		want    string
	}{
		{
			name:    "top-level fields",
			schema:  endpoint.schema,
			input:   `{"name": "from-json"}`,
			classic: &postgres.Endpoint{Name: "from-flag", Parent: "from-flag"},
			sdkGo:   &postgresv1.Endpoint{Name: new("from-flag"), Parent: new("from-flag")},
			want:    `{"name": "from-json", "parent": "from-flag"}`,
		},
		{
			name:    "nested objects merge",
			schema:  endpoint.schema,
			input:   `{"spec": {"disabled": true, "settings": {"pg_settings": {"b": "2"}}}}`,
			classic: &postgres.Endpoint{Spec: &postgres.EndpointSpec{EndpointType: postgres.EndpointTypeEndpointTypeReadOnly, Settings: &postgres.EndpointSettings{PgSettings: map[string]string{"a": "1"}}}},
			sdkGo:   &postgresv1.Endpoint{Spec: &postgresv1.EndpointSpec{EndpointType: postgresv1.EndpointType_EndpointTypeReadOnly, Settings: &postgresv1.EndpointSettings{PgSettings: map[string]string{"a": "1"}}}},
			want:    `{"spec": {"endpoint_type": "ENDPOINT_TYPE_READ_ONLY", "disabled": true, "settings": {"pg_settings": {"a": "1", "b": "2"}}}}`,
		},
		{
			name:    "list elements merge by index",
			schema:  createPolicy.schema,
			input:   `{"libraries": [{"pypi": {"package": "new"}}, {"jar": "a.jar"}]}`,
			classic: &compute.CreatePolicy{Libraries: []compute.Library{{Pypi: &compute.PythonPyPiLibrary{Package: "old", Repo: "private"}}}},
			sdkGo:   &clusterpoliciesv2.CreatePolicyRequest{Libraries: []clusterpoliciesv2.Library{{Lib: &clusterpoliciesv2.Library_Lib_Pypi{Pypi: clusterpoliciesv2.PythonPyPiLibrary{Package: new("old"), Repo: new("private")}}}}},
			want:    `{"libraries": [{"pypi": {"package": "new", "repo": "private"}}, {"jar": "a.jar"}]}`,
		},
		{
			name:    "null list element keeps the element",
			schema:  createPolicy.schema,
			input:   `{"libraries": [null, {"jar": "b.jar"}]}`,
			classic: &compute.CreatePolicy{Libraries: []compute.Library{{Jar: "a.jar"}}},
			sdkGo:   &clusterpoliciesv2.CreatePolicyRequest{Libraries: []clusterpoliciesv2.Library{{Lib: &clusterpoliciesv2.Library_Lib_Jar{Jar: "a.jar"}}}},
			want:    `{"libraries": [{"jar": "a.jar"}, {"jar": "b.jar"}]}`,
		},
		{
			name:    "null input",
			schema:  endpoint.schema,
			input:   `null`,
			classic: &postgres.Endpoint{Name: "from-flag"},
			sdkGo:   &postgresv1.Endpoint{Name: new("from-flag")},
			want:    `{"name": "from-flag"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertSameDecoding(t, m, tc.schema, tc.input, tc.classic, tc.sdkGo, tc.want, nil)
		})
	}
}

// TestMergeMessage covers the merge of the types that the classic and sdk-go
// requests above don't have.
func TestMergeMessage(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"value":    {Go: "Value", Type: JSONTypeAny},
			"struct":   {Go: "Struct", Type: JSONTypeObject},
			"messages": {Go: "Messages", Type: JSONTypeMap, Items: JSONTypeObject, Ref: "test/v1.Inner"},
			"structs":  {Go: "Structs", Type: JSONTypeArray, Items: JSONTypeObject},
		}},
		"test/v1.Inner": {Fields: map[string]*Field{
			"a": {Go: "A", Type: JSONTypeString},
			"b": {Go: "B", Type: JSONTypeString},
		}},
	}}

	cases := []struct {
		name string
		dst  string
		src  string
		want string
	}{
		{
			name: "any replaces",
			dst:  `{"value": {"old": 1}}`,
			src:  `{"value": {"new": 2}}`,
			want: `{"value": {"new": 2}}`,
		},
		{
			name: "struct merges keys",
			dst:  `{"struct": {"old": {"x": 1}}}`,
			src:  `{"struct": {"new": 2}}`,
			want: `{"struct": {"old": {"x": 1}, "new": 2}}`,
		},
		{
			name: "map values replace",
			dst:  `{"messages": {"k": {"a": "old", "b": "old"}, "other": {"a": "kept"}}}`,
			src:  `{"messages": {"k": {"a": "new"}}}`,
			want: `{"messages": {"k": {"a": "new"}, "other": {"a": "kept"}}}`,
		},
		{
			name: "null Struct list element replaces",
			dst:  `{"structs": [{"a": 1}]}`,
			src:  `{"structs": [null]}`,
			want: `{"structs": [null]}`,
		},
		{
			name: "null clears",
			dst:  `{"struct": {"old": 1}}`,
			src:  `{"struct": null}`,
			want: `{"struct": null}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var dst, src any
			require.NoError(t, json.Unmarshal([]byte(tc.dst), &dst))
			require.NoError(t, json.Unmarshal([]byte(tc.src), &src))
			got, err := json.Marshal(mergeMessage(m, "test/v1.Message", dst, src))
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

// assertSameDecoding decodes the flag value into classicReq with Unmarshal and
// into sdkGoReq with UnmarshalJSONFlag, and checks that both give the same
// diagnostics, with the summaries in diags, and the same JSON, equal to want.
func assertSameDecoding(t *testing.T, m *Mapping, schema, value string, classicReq any, sdkGoReq Message, want string, diags []string) {
	var classicFlag, sdkGoFlag flags.JsonFlag
	require.NoError(t, classicFlag.Set(value))
	require.NoError(t, sdkGoFlag.Set(value))

	classicDiags := classicFlag.Unmarshal(classicReq)
	sdkGoDiags := UnmarshalJSONFlag(&sdkGoFlag, sdkGoReq, m, schema)

	assert.Equal(t, classicDiags, sdkGoDiags)
	var summaries []string
	for _, d := range sdkGoDiags {
		summaries = append(summaries, d.Summary)
	}
	assert.Equal(t, diags, summaries)

	classicJSON, err := json.Marshal(classicReq)
	require.NoError(t, err)
	sdkGoJSON, err := sdkGoReq.MarshalJSON()
	require.NoError(t, err)
	assert.JSONEq(t, string(classicJSON), string(sdkGoJSON))
	assert.JSONEq(t, want, string(sdkGoJSON))
}

func TestUnmarshalJSONFlagUnset(t *testing.T) {
	var flag flags.JsonFlag
	req := &clusterpoliciesv2.CreatePolicyRequest{}
	diags := UnmarshalJSONFlag(&flag, req, loadClimod(t), createPolicy.schema)
	assert.Empty(t, diags)
	assert.Equal(t, &clusterpoliciesv2.CreatePolicyRequest{}, req)
}

func TestUnmarshalJSONFlagUnknownSchema(t *testing.T) {
	var flag flags.JsonFlag
	require.NoError(t, flag.Set(`{}`))
	diags := UnmarshalJSONFlag(&flag, &clusterpoliciesv2.CreatePolicyRequest{}, loadClimod(t), "clusterpolicies/v2.Missing")
	assert.EqualError(t, diags.Error(), `climod mapping has no schema "clusterpolicies/v2.Missing"`)
}

func TestUnmarshalJSONFlagStdinReadError(t *testing.T) {
	var flag flags.JsonFlag
	flag.SetStdin(iotest.ErrReader(errors.New("boom")))
	require.NoError(t, flag.Set("@-"))
	diags := UnmarshalJSONFlag(&flag, &clusterpoliciesv2.CreatePolicyRequest{}, loadClimod(t), createPolicy.schema)
	assert.EqualError(t, diags.Error(), "read stdin: boom")
}

// Malformed input fails with the same positioned error as JsonFlag.Validate.
func TestUnmarshalJSONFlagMalformed(t *testing.T) {
	var flag flags.JsonFlag
	require.NoError(t, flag.Set(`{"name": `))
	want := flag.Validate()
	require.Error(t, want)
	diags := UnmarshalJSONFlag(&flag, &clusterpoliciesv2.CreatePolicyRequest{}, loadClimod(t), createPolicy.schema)
	assert.EqualError(t, diags.Error(), want.Error())
}
