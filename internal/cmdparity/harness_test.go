package cmdparity

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// harnessGroup is the group whose commands test the harness. It exists with the legacy SDK
// alone, so the harness is tested whether or not a command is modular.
const harnessGroup = "cluster-policies"

func harnessSuite(t *testing.T) (*suite, map[string]*command) {
	s := newSuite(t)
	commands := map[string]*command{}
	for _, sub := range s.tree.groups[harnessGroup].Commands() {
		path := harnessGroup + " " + sub.Name()
		c, err := s.resolve(path)
		require.NoError(t, err)
		commands[sub.Name()] = c
	}
	return s, commands
}

func findCase(t *testing.T, s *suite, c *command, name string) parityCase {
	cases, err := s.cases(t.Context(), c)
	require.NoError(t, err)
	i := slices.IndexFunc(cases, func(pc parityCase) bool { return pc.name == name })
	require.GreaterOrEqual(t, i, 0, "%s has no case %s", c.path, name)
	return cases[i]
}

// TestHarnessLegacyRunsAreEqual runs every case of every command of the group twice with the
// legacy SDK. The runs must be equal, so nothing in the suite's runs differs by chance, and
// each case must reach the server.
func TestHarnessLegacyRunsAreEqual(t *testing.T) {
	s, commands := harnessSuite(t)
	for name, c := range commands {
		cases, err := s.cases(t.Context(), c)
		require.NoError(t, err, name)
		for _, pc := range cases {
			t.Run(name+"/"+pc.name, func(t *testing.T) {
				first := s.run(t, pc, legacySDK)
				second := s.run(t, pc, legacySDK)
				assert.Empty(t, differences(first, second))
				assert.Empty(t, checkExercised(pc, legacySDK, first))
				assert.NotEmpty(t, checkExercised(pc, modularSDK, first), "a legacy run passes as a modular one")
			})
		}
	}
}

// TestHarnessInputs checks that the inputs set every flag, the positional arguments and every
// field of the --json body, with the values that a decoder through float64 would change.
func TestHarnessInputs(t *testing.T) {
	s, commands := harnessSuite(t)

	create := findCase(t, s, commands["create"], caseFlags)
	assert.Equal(t, []string{
		"cluster-policies", "create",
		"--definition=definition-value",
		"--description=description-value",
		"--max-clusters-per-user=9007199254740993",
		"--name=name-value",
		"--policy-family-definition-overrides=policy-family-definition-overrides-value",
		"--policy-family-id=policy-family-id-value",
		"--output", "json",
	}, create.args)

	list := findCase(t, s, commands["list"], caseFlags)
	assert.Equal(t, []string{
		"cluster-policies", "list",
		"--limit=42", "--sort-column=POLICY_CREATION_TIME", "--sort-order=ASC",
		"--output", "json",
	}, list.args)

	get := findCase(t, s, commands["get"], caseFlags)
	assert.Equal(t, []string{"cluster-policies", "get", "policy_id-value", "--output", "json"}, get.args)

	// The body sets nested messages, lists and enums. A Library sets only the first member of
	// its oneof, which climod's schema names. The edit command takes its required policy_id
	// from the body when --json is set, so it gets no positional argument.
	edit := findCase(t, s, commands["edit"], caseJSON)
	require.Equal(t, []string{"cluster-policies", "edit", "--json"}, edit.args[:3])
	body := edit.args[3]
	for _, want := range []string{
		`"max_clusters_per_user":9007199254740993`,
		`"policy_id":"\"policy_id-value\""`,
		`"libraries":[{"cran":{"package":"\"package-value\"","repo":"\"repo-value\""}}]`,
	} {
		assert.Contains(t, body, want)
	}

	set := findCase(t, s, commands["set-permissions"], caseJSON)
	assert.Equal(t, "cluster_policy_id-value", set.args[2])
	assert.Contains(t, set.args[4], `"permission_level":"CAN_USE"`)

	// The response sets every field of the response schema.
	resp := findCase(t, s, commands["get"], caseFlags).respond(0)
	assert.Contains(t, string(resp.body), `"created_at_timestamp":9007199254740993`)
	assert.Contains(t, string(resp.body), `"is_default":true`)
}

// TestHarnessDetectsDifferences changes one part of the second run of a case and checks that
// the suite reports it as an unlisted difference, and that a listed one passes.
func TestHarnessDetectsDifferences(t *testing.T) {
	s, commands := harnessSuite(t)

	tests := []struct {
		name    string
		command string
		caseOf  string
		part    string
		// change alters the second run's case before it runs, or its outcome after.
		changeCase    func(pc parityCase) parityCase
		changeOutcome func(o *outcome)
		want          string
	}{
		{
			name:    "changed query parameter",
			command: "get",
			caseOf:  caseFlags,
			part:    partRequest,
			changeOutcome: func(o *outcome) {
				r := &o.requests[len(o.requests)-1]
				r.target = strings.Replace(r.target, "policy_id=policy_id-value", "policy_id=policy_id-other", 1)
			},
			want: "policy_id=policy_id-other",
		},
		{
			name:    "extra body field",
			command: "create",
			caseOf:  caseJSON,
			part:    partRequest,
			changeOutcome: func(o *outcome) {
				r := &o.requests[len(o.requests)-1]
				r.body = bytes.Replace(r.body, []byte(`{`), []byte(`{"extra_field":"extra-value",`), 1)
			},
			want: `"extra_field":"extra-value"`,
		},
		{
			name:    "changed output byte",
			command: "get",
			caseOf:  caseFlags,
			part:    partStdout,
			changeCase: func(pc parityCase) parityCase {
				respond := pc.respond
				pc.respond = func(n int) reply {
					r := respond(n)
					r.body = bytes.Replace(r.body, []byte(`"name":"\"name-value\""`), []byte(`"name":"\"name-valuf\""`), 1)
					return r
				}
				return pc
			},
			want: "name-valuf",
		},
		{
			name:    "different error text",
			command: "get",
			caseOf:  caseError404,
			part:    partStderr,
			changeCase: func(pc parityCase) parityCase {
				pc.respond = func(int) reply {
					return reply{status: http.StatusNotFound, body: []byte(`{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"Policy does not exist."}`)}
				}
				return pc
			},
			want: "Policy does not exist.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := commands[tc.command]
			pc := findCase(t, s, c, tc.caseOf)
			legacy := s.run(t, pc, legacySDK)
			second := pc
			if tc.changeCase != nil {
				second = tc.changeCase(pc)
			}
			other := s.run(t, second, legacySDK)
			if tc.changeOutcome != nil {
				tc.changeOutcome(&other)
			}

			diffs := differences(legacy, other)
			assert.Equal(t, []string{tc.part}, slices.Sorted(func(yield func(string) bool) {
				for p := range diffs {
					if !yield(p) {
						return
					}
				}
			}))
			assert.Contains(t, diffs[tc.part], tc.want)

			problems := checkKnown(nil, c.path, tc.caseOf, diffs)
			require.Len(t, problems, 1)
			assert.Contains(t, problems[0], "unlisted difference in "+tc.part)

			listed := []knownDifference{{Command: c.path, Case: tc.caseOf, Part: []string{tc.part}}}
			assert.Empty(t, checkKnown(listed, c.path, tc.caseOf, diffs))

			// An entry that expects the exact diff passes it, and fails another one.
			listed[0].Expected = map[string]string{tc.part: diffs[tc.part]}
			assert.Empty(t, checkKnown(listed, c.path, tc.caseOf, diffs))
			listed[0].Expected[tc.part] = strings.Replace(diffs[tc.part], tc.want, "other", 1)
			problems = checkKnown(listed, c.path, tc.caseOf, diffs)
			require.Len(t, problems, 1)
			assert.Contains(t, problems[0], "changed difference in "+tc.part)
		})
	}
}

func TestHarnessReportsStaleEntries(t *testing.T) {
	entries := []knownDifference{{Command: "cluster-policies get", Case: caseFlags, Part: []string{partRequest, partStderr}}}
	problems := checkKnown(entries, "cluster-policies get", caseFlags, map[string]string{partRequest: "diff"})
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0], "stale known difference: cluster-policies get flags lists stderr")
}

func TestRenderRequestsComparesTheContract(t *testing.T) {
	base := recordedRequest{
		method: "GET",
		target: "/api/2.0/policies/clusters/get?policy_id=a",
		host:   "127.0.0.1",
		header: http.Header{
			"User-Agent":  {"cli/1.0.0 databricks-sdk-go/0.204.0 go/1.27 os/linux cmd/cluster-policies_get cmd-exec-id/6b4d0e9a-2c2f-4f39-9d53-0e3b9b8e2a11 auth/pat"},
			"Traceparent": {"00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"},
		},
	}
	with := func(change func(r *recordedRequest)) string {
		r := base
		r.header = base.header.Clone()
		change(&r)
		return renderRequests([]recordedRequest{r})
	}
	want := renderRequests([]recordedRequest{base})

	// The SDK segments, the order of the segments after the product, the execution ID and the
	// trace ID may differ.
	assert.Equal(t, want, with(func(r *recordedRequest) {
		r.header.Set("User-Agent", "cli/1.0.0 auth/pat sdk-go-core/0.1.0 sdk-go-clusterpolicies/0.1.0 cmd-exec-id/0b4d0e9a-2c2f-4f39-9d53-0e3b9b8e2a12 os/linux go/1.27 cmd/cluster-policies_get")
		r.header.Set("Traceparent", "00-fedcba9876543210fedcba9876543210-fedcba9876543210-01")
	}))

	// Anything else may not.
	for name, change := range map[string]func(r *recordedRequest){
		"segment value": func(r *recordedRequest) {
			r.header.Set("User-Agent", "cli/1.0.0 go/1.27 os/linux cmd/cluster-policies_list auth/pat")
		},
		"missing segment": func(r *recordedRequest) { r.header.Set("User-Agent", "cli/1.0.0 go/1.27 os/linux auth/pat") },
		"product not first": func(r *recordedRequest) {
			r.header.Set("User-Agent", "go/1.27 cli/1.0.0 os/linux cmd/cluster-policies_get auth/pat")
		},
		"missing traceparent": func(r *recordedRequest) { r.header.Del("Traceparent") },
		"invalid traceparent": func(r *recordedRequest) { r.header.Set("Traceparent", "00-xyz") },
		"zero trace ID": func(r *recordedRequest) {
			r.header.Set("Traceparent", "00-00000000000000000000000000000000-0123456789abcdef-01")
		},
		"trace flags": func(r *recordedRequest) {
			r.header.Set("Traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-00")
		},
		"SDK segment first": func(r *recordedRequest) {
			r.header.Set("User-Agent", "sdk-go-core/0.1.0 cli/1.0.0 go/1.27 os/linux cmd/cluster-policies_get cmd-exec-id/6b4d0e9a-2c2f-4f39-9d53-0e3b9b8e2a11 auth/pat")
		},
		"query encoding": func(r *recordedRequest) { r.target = "/api/2.0/policies/clusters/get?policy_id=%61" },
		"path escaping":  func(r *recordedRequest) { r.target = "/api/2.0/policies%2Fclusters/get?policy_id=a" },
		"extra header":   func(r *recordedRequest) { r.header.Set("X-Databricks-Workspace-Id", "1") },
		"chunked body":   func(r *recordedRequest) { r.transferEncoding = []string{"chunked"} },
		"body key order": func(r *recordedRequest) { r.body = []byte(`{"b":1,"a":2}`) },
		"method":         func(r *recordedRequest) { r.method = "POST" },
		"invalid execution ID": func(r *recordedRequest) {
			r.header.Set("User-Agent", "cli/1.0.0 go/1.27 os/linux cmd/cluster-policies_get cmd-exec-id/1 auth/pat")
		},
	} {
		assert.NotEqual(t, want, with(change), name)
	}
}

// TestHarnessPagination checks that the pagination case serves two pages, and that the
// command asks for the second one with the first page's token.
func TestHarnessPagination(t *testing.T) {
	s := newSuite(t)
	c, err := s.resolve("lakeview list")
	require.NoError(t, err)
	pc := findCase(t, s, c, casePagination)

	first := s.run(t, pc, legacySDK)
	second := s.run(t, pc, legacySDK)
	assert.Empty(t, differences(first, second))

	require.Len(t, first.requests, 3)
	assert.Equal(t, "/api/2.0/lakeview/dashboards?", first.requests[1].target)
	assert.Equal(t, "/api/2.0/lakeview/dashboards?page_token=%22next_page_token-value%22", first.requests[2].target)
	assert.Equal(t, 2, strings.Count(first.stdout, `"dashboard_id"`))
}

func TestModularBranchGroupsFindsThePilot(t *testing.T) {
	groups, err := modularBranchGroups(cmdRoot)
	require.NoError(t, err)
	assert.True(t, groups["cluster-policies"])
	assert.Equal(t, "account groups-v2", commandGroup("account groups-v2 list"))
}
