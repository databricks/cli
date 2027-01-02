package dresources

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestMustLoadConfig(t *testing.T) {
	cfg := MustLoadConfig()
	assert.NotEmpty(t, cfg.Resources)
}

// TestConfigFiles guards the file naming the loader derives resource types from: a
// misspelled name would silently drop every rule in the file. A file holding no rules
// is a mistake too — an empty resource has no file at all.
func TestConfigFiles(t *testing.T) {
	names, err := fs.Glob(configFS, configDir+"/*"+ymlSuffix)
	require.NoError(t, err)
	require.NotEmpty(t, names)

	for _, name := range names {
		resourceType := strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ymlSuffix), generatedSuffix)
		assert.NotEmptyf(t, configResourceTypes(resourceType), "%s: %q is not a supported resource type or sub-resource", name, resourceType)
	}

	for _, cfg := range []*Config{MustLoadConfig(), MustLoadGeneratedConfig()} {
		for resourceType, rc := range cfg.Resources {
			assert.NotEqualf(t, empty, rc, "%s: declares no rules; delete the file", resourceType)
		}
	}
}

func TestGetResourceConfig(t *testing.T) {
	assert.NotEmpty(t, GetResourceConfig("volumes").RecreateOnChanges)
	assert.Empty(t, GetResourceConfig("nonexistent").RecreateOnChanges)
	assert.True(t, GetResourceConfig("dashboards").RequireEtag)
	assert.True(t, GetResourceConfig("genie_agents").RequireEtag)
	assert.False(t, GetResourceConfig("genie_spaces").RequireEtag)
	assert.False(t, GetResourceConfig("dashboards.permissions").RequireEtag)
}

func TestSecretReadPopulatesValueAndOwner(t *testing.T) {
	const payload = `{"effective_value":"secret","effective_owner":"owner"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/2.1/unity-catalog/secrets/") {
			assert.Equal(t, "true", r.URL.Query().Get("include_value"))
		}
		_, err := w.Write([]byte(payload))
		assert.NoError(t, err)
	}))
	defer server.Close()
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	resource := (&ResourceSecret{}).New(client)
	remote, err := resource.DoRead(t.Context(), "main.default.secret")
	require.NoError(t, err)
	assert.Equal(t, "secret", remote.Value)
	assert.Equal(t, "owner", remote.Owner)
}

func TestImportOnPlanOptIn(t *testing.T) {
	for resourceType := range SupportedResources {
		assert.Equal(t, strings.HasSuffix(resourceType, ".grants"), GetResourceConfig(resourceType).ImportOnPlan, resourceType)
	}
}

// TestSubResourceConfig checks that grants.yml and permissions.yml apply to the grants and
// permissions of every parent, except where a parent has its own file.
func TestSubResourceConfig(t *testing.T) {
	for resourceType := range SupportedResources {
		var field string
		switch {
		case resourceType == "secret_scopes.permissions":
			field = "scope_name" // secret_scopes.permissions.yml
		case strings.HasSuffix(resourceType, ".grants"):
			field = "full_name" // grants.yml
		case strings.HasSuffix(resourceType, ".permissions"):
			field = "object_id" // permissions.yml
		default:
			continue
		}
		rules := GetResourceConfig(resourceType).UpdatableIDFields
		require.Lenf(t, rules, 1, "%s", resourceType)
		assert.Equalf(t, field, rules[0].Field.String(), "%s", resourceType)
	}
}

// TestFieldRuleOmittedIsRoot verifies that a FieldRule with no field is a root
// rule matching every field, which the job_runs root rules rely on.
func TestFieldRuleOmittedIsRoot(t *testing.T) {
	someField := structpath.MustParsePath("dbt_commands")

	var omitted FieldRule
	require.NoError(t, yaml.Unmarshal([]byte("reason: input_only\n"), &omitted))
	assert.True(t, omitted.Field.IsRoot(), "omitting field should be root")
	assert.True(t, someField.HasPatternPrefix(omitted.Field), "omitting field should match every field")
}

// categoryRules projects ResourceLifecycleConfig's categories onto a
// uniform [name, []FieldRule] shape so the redundancy check can iterate them.
func categoryRules(c ResourceLifecycleConfig) []struct {
	name  string
	rules []FieldRule
} {
	backendAsFieldRules := make([]FieldRule, len(c.BackendDefaults))
	for i, r := range c.BackendDefaults {
		backendAsFieldRules[i] = FieldRule{Field: r.Field}
	}
	return []struct {
		name  string
		rules []FieldRule
	}{
		{"ignore_remote_changes", c.IgnoreRemoteChanges},
		{"ignore_local_changes", c.IgnoreLocalChanges},
		{"recreate_on_changes", c.RecreateOnChanges},
		{"provided_id_fields", c.ProvidedIDFields},
		{"updatable_id_fields", c.UpdatableIDFields},
		{"backend_defaults", backendAsFieldRules},
	}
}

// TestResourcesYMLNoRedundantRules guards against two redundancy classes in the
// hand-written configs/<resource_type>.yml files: duplicate field entries within the
// same category of a resource, and entries that the autogenerated
// configs/<resource_type>.generated.yml already produces from the OpenAPI schema.
func TestResourcesYMLNoRedundantRules(t *testing.T) {
	handWritten := MustLoadConfig()
	generated := MustLoadGeneratedConfig()

	for resourceType, rc := range handWritten.Resources {
		genCats := categoryRules(generated.Resources[resourceType])
		genFields := make(map[string]map[string]bool, len(genCats))
		for _, c := range genCats {
			fields := make(map[string]bool, len(c.rules))
			for _, r := range c.rules {
				fields[r.Field.String()] = true
			}
			genFields[c.name] = fields
		}

		for _, c := range categoryRules(rc) {
			seen := make(map[string]bool, len(c.rules))
			for _, r := range c.rules {
				field := r.Field.String()
				if seen[field] {
					t.Errorf("bundle/direct/dresources/configs/%s.yml: %s lists %q twice; remove the duplicate entry", resourceType, c.name, field)
				}
				seen[field] = true
				if genFields[c.name][field] {
					t.Errorf("bundle/direct/dresources/configs/%[1]s.yml: %[2]s entry %[3]q is already produced by %[1]s.generated.yml; remove it", resourceType, c.name, field)
				}
			}
		}
	}
}

// TestResourcesYMLNoRedundantMissingInRemote guards that ignore_remote_changes entries
// in configs/<resource_type>.yml do not duplicate the automatic missing-in-remote suppression. A field
// absent from RemoteType is already skipped automatically (reason: missing_in_remote) when
// there is no local change, so a manual ignore_remote_changes entry for it is dead weight.
//
// This rests on RemapState being a dumb subset copy: absence from RemoteType reliably means
// the field is input-only (accepted on write, never echoed on read). See the "RemapState is
// a dumb copy" section in README.md. Note the redundancy claim only holds for the no-local-change
// case — missing_in_remote carries an old==new guard, so a write-only field that legitimately
// transitions old!=new->nil is NOT auto-handled and a declared entry there is load-bearing.
func TestResourcesYMLNoRedundantMissingInRemote(t *testing.T) {
	cfg := MustLoadConfig()
	for resourceType, rc := range cfg.Resources {
		adapter, err := NewAdapter(SupportedResources[resourceType], resourceType, nil)
		if err != nil {
			t.Errorf("%s.yml: failed to create adapter: %v", resourceType, err)
			continue
		}
		for _, r := range rc.IgnoreRemoteChanges {
			inState := structaccess.ValidatePattern(adapter.StateType(), r.Field) == nil
			inRemote := structaccess.ValidatePattern(adapter.RemoteType(), r.Field) == nil
			if inState && !inRemote {
				t.Errorf("%s.yml: ignore_remote_changes entry %q is automatically handled (field absent from RemoteType); remove it", resourceType, r.Field)
			}
		}
	}
}

// TestResourcesYMLActionCategoriesExclusive guards that a field is in at most one
// of the action categories that decide a change's action. They are not
// independent: classifyIDField (provided_id_fields, updatable_id_fields) runs
// before recreate_on_changes in the ladder and short-circuits, so a field listed
// in more than one would have all but the first entry silently dead — and the
// categories disagree (e.g. provided_id_fields skips a remote-only diff that
// recreate_on_changes would recreate). parent_id_fields counts as one: a parent ID
// field is a provided ID field too, so listing it under provided_id_fields as well
// only repeats it.
func TestResourcesYMLActionCategoriesExclusive(t *testing.T) {
	cfg := MustLoadConfig()
	for resourceType, rc := range cfg.Resources {
		actionCats := []struct {
			name  string
			rules []FieldRule
		}{
			{"recreate_on_changes", rc.RecreateOnChanges},
			{"provided_id_fields", rc.ProvidedIDFields},
			{"updatable_id_fields", rc.UpdatableIDFields},
			{"parent_id_fields", rc.ParentIDFields},
		}
		firstCat := map[string]string{}
		for _, c := range actionCats {
			for _, r := range c.rules {
				field := r.Field.String()
				if prev, ok := firstCat[field]; ok {
					t.Errorf("bundle/direct/dresources/configs/%s.yml: %q is listed in both %s and %s; a field's action belongs to exactly one category", resourceType, field, prev, c.name)
				} else {
					firstCat[field] = c.name
				}
			}
		}
	}
}

// TestResourcesYMLRemoteAdditionGates validates every ignore_remote_additions rule against
// the resource's state type: the field pattern must resolve, and so must the when_set gate and
// backend_defaults, each relative to the field, and a backend default's when_set in the remote
// type. Without this a typo produces a rule that silently never matches.
func TestResourcesYMLRemoteAdditionGates(t *testing.T) {
	for resourceType, rc := range MustLoadConfig().Resources {
		adapter, err := NewAdapter(SupportedResources[resourceType], resourceType, nil)
		require.NoError(t, err)

		for _, rule := range rc.IgnoreRemoteAdditions {
			field := rule.Field
			require.False(t, rule.WhenSet.IsRoot(),
				"%s: ignore_remote_additions entry %q needs a when_set", resourceType, field.String())

			if !field.IsRoot() {
				assert.NoError(t, structaccess.ValidatePattern(adapter.StateType(), field),
					"%s: ignore_remote_additions field %q does not resolve in the state type", resourceType, field.String())
			}
			gate, err := structpath.ParsePattern(joinPattern(field, rule.WhenSet.String()))
			require.NoError(t, err)
			assert.NoError(t, structaccess.ValidatePattern(adapter.StateType(), gate),
				"%s: ignore_remote_additions when_set %q does not resolve under %q", resourceType, rule.WhenSet, field.String())

			if len(rule.BackendDefaults) > 0 {
				assert.Equal(t, "policy_id", rule.WhenSet.String(),
					"%s: ignore_remote_additions %q: only a policy_id gate reads backend_defaults", resourceType, field.String())
			}
			for _, nested := range rule.BackendDefaults {
				pattern, err := structpath.ParsePattern(joinPattern(field, nested.Field.String()))
				require.NoError(t, err)
				assert.NoError(t, structaccess.ValidatePattern(adapter.StateType(), pattern),
					"%s: ignore_remote_additions backend_defaults %q does not resolve under %q", resourceType, nested.Field.String(), field.String())
				if nested.WhenSet != nil {
					gate, err := structpath.ParsePattern(joinPattern(field, nested.WhenSet.String()))
					require.NoError(t, err)
					assert.NoError(t, structaccess.ValidatePattern(adapter.RemoteType(), gate),
						"%s: ignore_remote_additions backend_defaults when_set %q does not resolve under %q", resourceType, nested.WhenSet, field.String())
				}
			}
		}
	}
}

func joinPattern(prefix *structpath.PatternNode, field string) string {
	if prefix.IsRoot() {
		return field
	}
	return prefix.String() + "." + field
}

func TestProvidedIDRulesIncludeParentIDFields(t *testing.T) {
	var fields []string
	for _, rule := range GetResourceConfig("volumes").ProvidedIDRules() {
		fields = append(fields, rule.Field.String())
	}
	assert.ElementsMatch(t, []string{"catalog_name", "schema_name"}, fields)
}

// The single-node settings are backend defaults only while the remote spec reads back with
// is_single_node: an unset flag, an explicit false (as the backend returns it) and an unknown
// remote spec all leave them the user's.
func TestRemoteAdditionRuleSingleNodeGate(t *testing.T) {
	var rule RemoteAdditionRule
	for _, r := range GetResourceConfig("jobs").IgnoreRemoteAdditions {
		if r.Field.String() == "job_clusters[*].new_cluster" {
			rule = r
		}
	}
	require.NotEmpty(t, rule.BackendDefaults)
	require.NotNil(t, rule.BackendDefaults[0].WhenSet)
	path := structpath.MustParsePath("spark_conf['spark.databricks.cluster.profile']")

	for _, tt := range []struct {
		name       string
		remoteSpec any
		want       bool
	}{
		{
			name:       "single node",
			remoteSpec: &compute.ClusterSpec{IsSingleNode: true},
			want:       true,
		},
		{
			name:       "is_single_node explicitly false",
			remoteSpec: &compute.ClusterSpec{IsSingleNode: false, ForceSendFields: []string{"IsSingleNode"}},
		},
		{
			name:       "is_single_node unset",
			remoteSpec: &compute.ClusterSpec{},
		},
		{
			name: "remote spec unknown",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, rule.IsBackendDefault(path, "singleNode", tt.remoteSpec))
		})
	}
}

// The single-node keys are a standalone cluster's backend defaults only while it reads back
// with is_single_node: on any other cluster they are the user's, such as a switch to legacy
// single node outside the bundle.
func TestClusterSingleNodeBackendDefaultsWhenSet(t *testing.T) {
	cfg := GetResourceConfig("clusters")
	path := structpath.MustParsePath("spark_conf['spark.databricks.cluster.profile']")

	for _, tt := range []struct {
		name   string
		remote any
		want   bool
	}{
		{
			name:   "single node",
			remote: &ClusterRemote{IsSingleNode: true},
			want:   true,
		},
		{
			name:   "is_single_node explicitly false",
			remote: &ClusterRemote{IsSingleNode: false, ForceSendFields: []string{"IsSingleNode"}},
		},
		{
			name:   "is_single_node unset",
			remote: &ClusterRemote{},
		},
		{
			name: "remote unknown",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, cfg.IsBackendDefault(path, "singleNode", tt.remote))
		})
	}
	// An ungated rule does not need the remote.
	assert.True(t, cfg.IsBackendDefault(structpath.MustParsePath("node_type_id"), "i3.xlarge", nil))
}
