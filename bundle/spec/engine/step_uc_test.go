package engine

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ucConfig is a config whose resources name the catalogs and schemas of the bundle in every way the
// capture looks at: found, found in another catalog, not found, empty, and already a reference.
func ucConfig(twice bool) *config.Root {
	cfg := &config.Root{}
	r := &cfg.Resources
	r.Catalogs = map[string]*resources.Catalog{"c1": {CreateCatalog: catalog.CreateCatalog{Name: "main"}}}
	r.Schemas = map[string]*resources.Schema{
		"s1": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "sch"}},
		"s2": {CreateSchema: catalog.CreateSchema{CatalogName: "other", Name: "sch"}},
		"s3": {CreateSchema: catalog.CreateSchema{CatalogName: "${var.c}", Name: "x"}},
	}
	if twice {
		r.Catalogs["c2"] = &resources.Catalog{Name: "main"}
		r.Schemas["s4"] = &resources.Schema{CatalogName: "main", Name: "sch"}
	}
	volume := func(c, s string) *resources.Volume {
		return &resources.Volume{CatalogName: c, SchemaName: s, Name: "v"}
	}
	r.Volumes = map[string]*resources.Volume{
		"found": volume("main", "sch"), "other": volume("other", "sch"), "none": volume("x", "y"),
		"empty": volume("", "sch"), "ref": volume("${resources.catalogs.c1.name}", "sch"),
	}
	r.RegisteredModels = map[string]*resources.RegisteredModel{"m": {CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{CatalogName: "main", SchemaName: "nope"}}}
	r.Pipelines = map[string]*resources.Pipeline{
		"schema": {CreatePipeline: pipelines.CreatePipeline{Catalog: "main", Schema: "sch"}},
		"target": {CreatePipeline: pipelines.CreatePipeline{Catalog: "other", Target: "sch"}},
	}
	r.QualityMonitors = map[string]*resources.QualityMonitor{
		"pair": {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: "main.sch"}},
		"ref":  {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: "${var.c}.sch"}},
		"long": {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: "main.sch.t"}},
	}
	return cfg
}

func TestCaptureUCMatchesGo(t *testing.T) {
	// the mutator writes the config of the bundle, which is a copy of the root given to it
	b := &bundle.Bundle{Config: *ucConfig(false)}
	require.Empty(t, bundle.Apply(t.Context(), b, resourcemutator.CaptureUCDependencies()))
	want := &b.Config
	got := ucConfig(false)
	s := &state{cfg: got, meta: &Meta{}, root: &RootMeta{}}
	s.stepCaptureUC()
	assert.Empty(t, s.diags)
	assert.Equal(t, want.Resources, got.Resources)
	// spot checks, so the comparison is not of two configs that both stayed as written
	assert.Equal(t, "${resources.schemas.s1.name}", got.Resources.Volumes["found"].SchemaName)
	assert.Equal(t, "${resources.schemas.s2.name}", got.Resources.Pipelines["target"].Target)
	assert.Equal(t, "${resources.catalogs.c1.name}", got.Resources.Schemas["s1"].CatalogName)
	assert.Equal(t, "${resources.catalogs.c1.name}.${resources.schemas.s1.name}", got.Resources.QualityMonitors["pair"].OutputSchemaName)
}

// Two catalogs or schemas with one name: the name stays and the field is an error (Δ15), where Go
// takes whichever its map gives first.
func TestCaptureUCAmbiguousNameIsAnError(t *testing.T) {
	cfg := ucConfig(true)
	s := &state{cfg: cfg, meta: &Meta{}, root: &RootMeta{}}
	s.stepCaptureUC()
	assert.Equal(t, "main", cfg.Resources.Volumes["found"].CatalogName)
	assert.Equal(t, "sch", cfg.Resources.Volumes["found"].SchemaName)
	assert.Equal(t, "${resources.schemas.s2.name}", cfg.Resources.Volumes["other"].SchemaName, "the schema of another catalog is not ambiguous")
	var paths []string
	messages := map[string]string{}
	for _, d := range s.diags {
		assert.Equal(t, diag.Error, d.Severity)
		assert.Equal(t, "Δ15", d.Rule.Marker)
		paths = append(paths, d.Paths[0].String())
		messages[d.Paths[0].String()] = d.Summary
	}
	assert.Equal(t, "main is the name of more than one catalog of the bundle: catalogs.c1, catalogs.c2", messages["resources.volumes.found.catalog_name"])
	assert.Equal(t, "sch is the name of more than one schema of the bundle in catalog main: schemas.s1, schemas.s4", messages["resources.volumes.found.schema_name"])
	assert.Equal(t, "main.sch names a catalog or a schema that more than one resource of the bundle has", messages["resources.quality_monitors.pair.output_schema_name"])
	assert.Contains(t, paths, "resources.volumes.found.catalog_name")
	assert.Contains(t, paths, "resources.volumes.found.schema_name")
	assert.Contains(t, paths, "resources.quality_monitors.pair.output_schema_name")
	assert.IsIncreasing(t, paths[:3])
}

// res_ref is one lookup of a string field of a catalog, a schema or a volume (Go
// initialize_volume_paths.go resolveResourceReference); everything else stays as it is.
func TestResRef(t *testing.T) {
	s := &state{cfg: ucConfig(false)}
	s.cfg.Resources.Volumes["found"].SchemaName = "${resources.schemas.s1.name}"
	for in, want := range map[string]string{
		"${resources.catalogs.c1.name}":           "main",
		"${resources.schemas.s2.catalog_name}":    "other",
		"${resources.volumes.none.schema_name}":   "y",
		"${resources.volumes.found.schema_name}":  "${resources.schemas.s1.name}",
		"${resources.volumes.empty.catalog_name}": "${resources.volumes.empty.catalog_name}",
		"${resources.volumes.none.comment}":       "${resources.volumes.none.comment}",
		"${resources.volumes.missing.name}":       "${resources.volumes.missing.name}",
		"${resources.catalogs.c1.schema_name}":    "${resources.catalogs.c1.schema_name}",
		"x ${resources.catalogs.c1.name}":         "x ${resources.catalogs.c1.name}",
		"${var.c}":                                "${var.c}",
		"plain":                                   "plain",
	} {
		assert.Equal(t, want, s.resRef(rt.Some(in)).V, in)
	}
	assert.False(t, s.resRef(rt.Opt[string]{}).Ok)
}
