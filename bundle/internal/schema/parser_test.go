package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/annotation"
	"github.com/databricks/cli/internal/clijson"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testProjectConfig and testProject mirror the shape of resources.PostgresProject:
// the SDK spec is embedded two levels down, behind an intermediate config struct.
type testProjectConfig struct {
	postgres.ProjectSpec

	ProjectId string `json:"project_id"`
}

type testProject struct {
	testProjectConfig
}

func TestFindRefNestedEmbeddedSDKType(t *testing.T) {
	spec := &clijson.SchemaJSON{Description: "A Lakebase project."}
	p := newParser(map[string]*clijson.SchemaJSON{"postgres.ProjectSpec": spec})

	t.Run("resolves a spec embedded below the first level", func(t *testing.T) {
		got, ok := p.findRef(reflect.TypeFor[testProject]())
		require.True(t, ok)
		assert.Same(t, spec, got)
	})

	t.Run("resolves the SDK type itself", func(t *testing.T) {
		got, ok := p.findRef(reflect.TypeFor[postgres.ProjectSpec]())
		require.True(t, ok)
		assert.Same(t, spec, got)
	})

	t.Run("reports no match when the spec omits the type", func(t *testing.T) {
		_, ok := newParser(nil).findRef(reflect.TypeFor[testProject]())
		assert.False(t, ok)
	})
}

// Descriptions and launch stages from a spec embedded below the first level must
// land on the wrapping resource type, since that is where the schema generator
// flattens the spec's fields to.
func TestExtractAnnotationsNestedEmbeddedSDKType(t *testing.T) {
	p := newParser(map[string]*clijson.SchemaJSON{
		"postgres.ProjectSpec": {
			Fields: map[string]*clijson.SchemaFieldJSON{
				"display_name": {
					Description: "Human-readable project name.",
					LaunchStage: "PUBLIC_BETA",
				},
			},
		},
	})

	annotations, err := p.extractAnnotations(reflect.TypeFor[testProject]())
	require.NoError(t, err)

	got := annotations[getPath(reflect.TypeFor[testProject]())].Fields["display_name"]
	assert.Equal(t, "Human-readable project name.", got.Description)
	assert.Equal(t, clijson.LaunchStagePublicBeta, got.LaunchStage)
}

// Postgres resources follow the API's launch stage, except for the Data API,
// which remains in Private Preview. Cover every Postgres resource so new ones
// require an explicit launch-stage decision.
func TestPostgresResourceLaunchStages(t *testing.T) {
	postgresResources := map[reflect.Type]clijson.LaunchStage{
		reflect.TypeFor[resources.PostgresBranch]():           clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresCatalog]():          clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresDataApi]():          clijson.LaunchStagePrivatePreview,
		reflect.TypeFor[resources.PostgresDatabase]():         clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresEndpoint]():         clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresProject]():          clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresRole]():             clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresSnapshotSchedule](): clijson.LaunchStageGA,
		reflect.TypeFor[resources.PostgresSyncedTable]():      clijson.LaunchStageGA,
	}

	// Cross-check against config.Resources so no Postgres resource is missed.
	listed := make(map[reflect.Type]bool, len(postgresResources))
	for typ := range postgresResources {
		listed[typ] = true
	}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[config.Resources]()) {
		if !strings.HasPrefix(f.Name, "Postgres") {
			continue
		}
		// Each resource is a map[string]*resources.PostgresX; unwrap to the
		// element struct the schema generator keys annotations by.
		elem := f.Type.Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		assert.Truef(t, listed[elem],
			"resource %s (%s) is not covered by this test; add it to postgresResources", f.Name, getPath(elem))
	}

	for typ, want := range postgresResources {
		typePath := getPath(typ)
		stage := annotation.OverrideLaunchStage(typePath, clijson.LaunchStageGA)
		assert.Equalf(t, want, stage, "unexpected launch stage for resource %s", typePath)

		annotations, err := newParser(nil).extractAnnotations(typ)
		require.NoError(t, err)
		if want == clijson.LaunchStageGA {
			assert.Empty(t, annotations[typePath].Self.LaunchStage, typePath)
		} else {
			assert.Equal(t, want, annotations[typePath].Self.LaunchStage, typePath)
		}
	}
}

func TestExtractAnnotationsPreservesPostgresLaunchStage(t *testing.T) {
	for _, stage := range append([]clijson.LaunchStage{""}, clijson.LaunchStages...) {
		t.Run(string(stage), func(t *testing.T) {
			p := newParser(map[string]*clijson.SchemaJSON{
				"postgres.RoleRoleSpec": {
					Fields: map[string]*clijson.SchemaFieldJSON{
						"auth_method": {
							Description: "How the role authenticates.",
							LaunchStage: string(stage),
						},
					},
				},
			})

			annotations, err := p.extractAnnotations(reflect.TypeFor[resources.PostgresRole]())
			require.NoError(t, err)

			got := annotations[getPath(reflect.TypeFor[resources.PostgresRole]())].Fields["auth_method"]
			assert.Equal(t, stage, got.LaunchStage)
		})
	}
}

// TestExtractAnnotationsStampsTypeLaunchStage asserts a resource type in the
// override map carries the override stage on its own (self) descriptor, so the
// type-level x-databricks-launch-stage is emitted, not just its fields'. The
// contract carries no type-level stage, so the override map is the only source.
func TestExtractAnnotationsStampsTypeLaunchStage(t *testing.T) {
	p := newParser(map[string]*clijson.SchemaJSON{
		"postgres.DataApiDataApiSpec": {Fields: map[string]*clijson.SchemaFieldJSON{}},
	})

	annotations, err := p.extractAnnotations(reflect.TypeFor[resources.PostgresDataApi]())
	require.NoError(t, err)

	self := annotations[getPath(reflect.TypeFor[resources.PostgresDataApi]())].Self
	assert.Equal(t, clijson.LaunchStagePrivatePreview, self.LaunchStage)
}

func TestNormalizeLaunchStage(t *testing.T) {
	tests := []struct {
		input string
		want  clijson.LaunchStage
	}{
		{"GA", ""},
		{"", ""},
		{"PUBLIC_PREVIEW", clijson.LaunchStagePublicPreview},
		{"PUBLIC_BETA", clijson.LaunchStagePublicBeta},
		{"PRIVATE_PREVIEW", clijson.LaunchStagePrivatePreview},
	}
	for _, tc := range tests {
		got, err := normalizeLaunchStage(tc.input)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
}

func TestNormalizeLaunchStageUnknown(t *testing.T) {
	_, err := normalizeLaunchStage("SOMETHING_ELSE")
	assert.Error(t, err)
}

func TestNotableEnumLaunchStages(t *testing.T) {
	t.Run("drops GA, keeps preview values", func(t *testing.T) {
		got, err := notableEnumLaunchStages(map[string]string{
			"STORAGE_OPTIMIZED": "PUBLIC_PREVIEW",
			"STANDARD":          "GA",
		})
		require.NoError(t, err)
		assert.Equal(t, map[string]clijson.LaunchStage{"STORAGE_OPTIMIZED": clijson.LaunchStagePublicPreview}, got)
	})

	t.Run("returns nil when every value is GA", func(t *testing.T) {
		got, err := notableEnumLaunchStages(map[string]string{"STANDARD": "GA"})
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("returns nil for empty input", func(t *testing.T) {
		got, err := notableEnumLaunchStages(nil)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("errors on unknown stage", func(t *testing.T) {
		_, err := notableEnumLaunchStages(map[string]string{"X": "SOMETHING_ELSE"})
		assert.Error(t, err)
	})
}

func TestNonEmptyEnumDescriptions(t *testing.T) {
	t.Run("keeps non-empty descriptions", func(t *testing.T) {
		got := nonEmptyEnumDescriptions(map[string]string{
			"STORAGE_OPTIMIZED": "Storage-optimized endpoint.",
			"STANDARD":          "Standard endpoint.",
		})
		assert.Equal(t, map[string]string{
			"STORAGE_OPTIMIZED": "Storage-optimized endpoint.",
			"STANDARD":          "Standard endpoint.",
		}, got)
	})

	t.Run("drops empty descriptions", func(t *testing.T) {
		got := nonEmptyEnumDescriptions(map[string]string{
			"STORAGE_OPTIMIZED": "Storage-optimized endpoint.",
			"STANDARD":          "",
		})
		assert.Equal(t, map[string]string{"STORAGE_OPTIMIZED": "Storage-optimized endpoint."}, got)
	})

	t.Run("returns nil for empty input", func(t *testing.T) {
		assert.Nil(t, nonEmptyEnumDescriptions(nil))
		assert.Nil(t, nonEmptyEnumDescriptions(map[string]string{"STANDARD": ""}))
	})
}
