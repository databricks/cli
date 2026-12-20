package engine

import (
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/diag"
)

// ucNames finds the catalogs and the schemas of the bundle by name, for stepCaptureUC. A schema is
// found by its name and the name of its catalog as they are before the step rewrites them.
type ucNames struct {
	catalogs map[string][]string
	schemas  map[[2]string][]string
}

// stepCaptureUC makes a literal Unity Catalog name that is the name of a catalog or a schema of the
// bundle a reference to it, so the resource is deployed after it (Go CaptureUCDependencies). It runs
// on resolved names and before the name prefix of the presets, so a schema is found by the name a
// file wrote (Go resource_mutator.go: applyNormalizeMutators, which has the capture, runs before
// applyInitializeMutators, which has ApplyPresets):
//
//   - a catalog is found by its name;
//   - a schema is found by its name and by the catalog name that the same resource writes, read
//     before that catalog name is itself rewritten. The catalog names of the schemas are rewritten
//     last, so every other resource finds a schema by the catalog name it had;
//   - an empty name finds nothing, and a name that finds nothing stays;
//   - the output schema of a quality monitor is "catalog.schema": both parts are rewritten, unless
//     the name holds a reference or has another number of parts.
//
// When two catalogs or two schemas have the name, Go takes the one its map iteration gives first.
// The step follows the spec instead (Δ15): the name stays and the ambiguity is an error.
//
//spec:claims {volumes,secrets,registered_models}.*.catalog_name, pipelines.*.catalog, schemas.*.catalog_name#xform#1
//spec:claims {volumes,secrets,registered_models}.*.catalog_name, pipelines.*.catalog, schemas.*.catalog_name#check#1
//spec:claims {volumes,secrets,registered_models}.*.schema_name#xform#1
//spec:claims {volumes,secrets,registered_models}.*.schema_name#check#1
//spec:claims pipelines.*.{schema,target}#xform#1
//spec:claims pipelines.*.{schema,target}#check#1
//spec:claims quality_monitors.*.output_schema_name#xform#1
//spec:claims quality_monitors.*.output_schema_name#check#1
//spec:reads resources.catalogs.*.name
//spec:before resources.schemas.*.name
//spec:writes resources.volumes.*.catalog_name resources.volumes.*.schema_name resources.secrets.*.catalog_name resources.secrets.*.schema_name resources.registered_models.*.catalog_name resources.registered_models.*.schema_name resources.pipelines.*.catalog resources.pipelines.*.schema resources.pipelines.*.target resources.schemas.*.catalog_name resources.quality_monitors.*.output_schema_name
func (s *state) stepCaptureUC() {
	r := &s.cfg.Resources
	if len(r.Catalogs) == 0 && len(r.Schemas) == 0 {
		return
	}
	uc := ucNames{catalogs: map[string][]string{}, schemas: map[[2]string][]string{}}
	for _, k := range slices.Sorted(maps.Keys(r.Catalogs)) {
		if c := r.Catalogs[k]; c != nil && c.Name != "" {
			uc.catalogs[c.Name] = append(uc.catalogs[c.Name], k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(r.Schemas)) {
		if sc := r.Schemas[k]; sc != nil && sc.CatalogName != "" && sc.Name != "" {
			at := [2]string{sc.CatalogName, sc.Name}
			uc.schemas[at] = append(uc.schemas[at], k)
		}
	}
	const catalogRule = "{volumes,secrets,registered_models}.*.catalog_name, pipelines.*.catalog, schemas.*.catalog_name#check#1"
	const schemaRule = "{volumes,secrets,registered_models}.*.schema_name#check#1"
	n := len(s.diags)
	for k, v := range r.Volumes {
		if v != nil {
			v.SchemaName = s.ucSchema(uc, v.CatalogName, v.SchemaName, schemaRule, "volumes", k, "schema_name")
			v.CatalogName = s.ucCatalog(uc, v.CatalogName, catalogRule, "volumes", k, "catalog_name")
		}
	}
	for k, v := range r.Secrets {
		if v != nil {
			v.SchemaName = s.ucSchema(uc, v.CatalogName, v.SchemaName, schemaRule, "secrets", k, "schema_name")
			v.CatalogName = s.ucCatalog(uc, v.CatalogName, catalogRule, "secrets", k, "catalog_name")
		}
	}
	for k, v := range r.RegisteredModels {
		if v != nil {
			v.SchemaName = s.ucSchema(uc, v.CatalogName, v.SchemaName, schemaRule, "registered_models", k, "schema_name")
			v.CatalogName = s.ucCatalog(uc, v.CatalogName, catalogRule, "registered_models", k, "catalog_name")
		}
	}
	for k, p := range r.Pipelines {
		if p != nil {
			p.Schema = s.ucSchema(uc, p.Catalog, p.Schema, "pipelines.*.{schema,target}#check#1", "pipelines", k, "schema")
			p.Target = s.ucSchema(uc, p.Catalog, p.Target, "pipelines.*.{schema,target}#check#1", "pipelines", k, "target")
			p.Catalog = s.ucCatalog(uc, p.Catalog, catalogRule, "pipelines", k, "catalog")
		}
	}
	for k, qm := range r.QualityMonitors {
		if qm == nil || strings.Contains(qm.OutputSchemaName, "${") {
			continue
		}
		if parts := strings.Split(qm.OutputSchemaName, "."); len(parts) == 2 {
			const rule = "quality_monitors.*.output_schema_name#check#1"
			schema := s.ucSchema(uc, parts[0], parts[1], rule, "quality_monitors", k, "output_schema_name")
			qm.OutputSchemaName = s.ucCatalog(uc, parts[0], rule, "quality_monitors", k, "output_schema_name") + "." + schema
		}
	}
	for k, sc := range r.Schemas {
		if sc != nil {
			sc.CatalogName = s.ucCatalog(uc, sc.CatalogName, catalogRule, "schemas", k, "catalog_name")
		}
	}
	s.sortDiagsFrom(n)
}

// catalog is the reference to the one catalog named name, or name.
func (uc ucNames) catalog(name string) string {
	if hits := uc.catalogs[name]; len(hits) == 1 {
		return "${resources.catalogs." + hits[0] + ".name}"
	}
	return name
}

// schema is the reference to the one schema named name in catalog, or name.
func (uc ucNames) schema(catalog, name string) string {
	if hits := uc.schemas[[2]string{catalog, name}]; len(hits) == 1 {
		return "${resources.schemas." + hits[0] + ".name}"
	}
	return name
}

func (s *state) ucCatalog(uc ucNames, name, rule string, path ...any) string {
	if len(uc.catalogs[name]) > 1 {
		s.report(stepRule(rule), diag.Error, "two K match", Pos{}, append([]any{"resources"}, path...)...)
	}
	return uc.catalog(name)
}

func (s *state) ucSchema(uc ucNames, catalog, name, rule string, path ...any) string {
	if len(uc.schemas[[2]string{catalog, name}]) > 1 {
		s.report(stepRule(rule), diag.Error, "two K match", Pos{}, append([]any{"resources"}, path...)...)
	}
	return uc.schema(catalog, name)
}
