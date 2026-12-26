package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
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
//spec:claims {volumes,secrets,registered_models}.*.catalog_name, pipelines.*.catalog, schemas.*.catalog_name#rewrite#1
//spec:claims {volumes,secrets,registered_models}.*.catalog_name, pipelines.*.catalog, schemas.*.catalog_name#check#1
//spec:claims {volumes,secrets,registered_models}.*.schema_name#rewrite#1
//spec:claims {volumes,secrets,registered_models}.*.schema_name#check#1
//spec:claims pipelines.*.{schema,target}#rewrite#1
//spec:claims pipelines.*.{schema,target}#check#1
//spec:claims quality_monitors.*.output_schema_name#rewrite#1
//spec:claims quality_monitors.*.output_schema_name#check#1
//spec:claims {vector_search_indexes.*.name, features.*.full_name, feature_specs.*.name, genie_agents.*.definition.resources.{tables,sql_functions}[*].identifier, genie_agents.*.definition.instructions.join_specs[*].{left,right}.identifier}#rewrite#1 @ resources.genie_agents.*.definition.resources.tables[*].identifier
//spec:claims {vector_search_indexes.*.name, features.*.full_name, feature_specs.*.name, genie_agents.*.definition.resources.{tables,sql_functions}[*].identifier, genie_agents.*.definition.instructions.join_specs[*].{left,right}.identifier}#rewrite#1 @ resources.genie_agents.*.definition.resources.sql_functions[*].identifier
//spec:claims {vector_search_indexes.*.name, features.*.full_name, feature_specs.*.name, genie_agents.*.definition.resources.{tables,sql_functions}[*].identifier, genie_agents.*.definition.instructions.join_specs[*].{left,right}.identifier}#rewrite#1 @ resources.genie_agents.*.definition.instructions.join_specs[*].left.identifier
//spec:claims {vector_search_indexes.*.name, features.*.full_name, feature_specs.*.name, genie_agents.*.definition.resources.{tables,sql_functions}[*].identifier, genie_agents.*.definition.instructions.join_specs[*].{left,right}.identifier}#rewrite#1 @ resources.genie_agents.*.definition.instructions.join_specs[*].right.identifier
//spec:claims genie_agents.*.definition.resources.volumes[*].path#rewrite#1
//spec:claims {materialization_sets.*.materialized_features[*].{offline_store_config,online_store_config}, model_serving_endpoints.*.ai_gateway.inference_table_config, model_serving_endpoints.*.config.auto_capture_config}.catalog_name#rewrite#1
//spec:claims {materialization_sets.*.materialized_features[*].{offline_store_config,online_store_config}, model_serving_endpoints.*.ai_gateway.inference_table_config, model_serving_endpoints.*.config.auto_capture_config}.catalog_name#check#1
//spec:claims {materialization_sets.*.materialized_features[*].{offline_store_config,online_store_config}, model_serving_endpoints.*.ai_gateway.inference_table_config, model_serving_endpoints.*.config.auto_capture_config}.schema_name#rewrite#1
//spec:claims {materialization_sets.*.materialized_features[*].{offline_store_config,online_store_config}, model_serving_endpoints.*.ai_gateway.inference_table_config, model_serving_endpoints.*.config.auto_capture_config}.schema_name#check#1
//spec:claims {model_services,mcp_services,model_provider_services}.*.parent#rewrite#1
//spec:claims {model_services,mcp_services,model_provider_services}.*.parent#check#1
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
	const storeCatalogRule = "{materialization_sets.*.materialized_features[*].{offline_store_config,online_store_config}, model_serving_endpoints.*.ai_gateway.inference_table_config, model_serving_endpoints.*.config.auto_capture_config}.catalog_name#check#1"
	const storeSchemaRule = "{materialization_sets.*.materialized_features[*].{offline_store_config,online_store_config}, model_serving_endpoints.*.ai_gateway.inference_table_config, model_serving_endpoints.*.config.auto_capture_config}.schema_name#check#1"
	const parentRule = "{model_services,mcp_services,model_provider_services}.*.parent#check#1"
	n := len(s.diags)
	// the paths of volumes are matched before the volumes and the schemas lose their names
	for _, a := range r.GenieAgents {
		if a == nil {
			continue
		}
		if res := a.Definition.Resources; res != nil {
			for i := range res.Tables {
				res.Tables[i].Identifier = uc.triple(res.Tables[i].Identifier)
			}
			for i := range res.SqlFunctions {
				res.SqlFunctions[i].Identifier = uc.triple(res.SqlFunctions[i].Identifier)
			}
			for i := range res.Volumes {
				res.Volumes[i].Path = uc.volumePath(r, res.Volumes[i].Path)
			}
		}
		if ins := a.Definition.Instructions; ins != nil {
			for i := range ins.JoinSpecs {
				join := &ins.JoinSpecs[i]
				join.Left.Identifier = uc.triple(join.Left.Identifier)
				join.Right.Identifier = uc.triple(join.Right.Identifier)
			}
		}
	}
	for k, set := range r.MaterializationSets {
		if set == nil {
			continue
		}
		for i := range set.MaterializedFeatures {
			f := &set.MaterializedFeatures[i]
			if c := f.OfflineStoreConfig; c != nil {
				c.SchemaName = s.ucSchema(uc, c.CatalogName, c.SchemaName, storeSchemaRule, "", "materialization_sets", k, "materialized_features", i, "offline_store_config", "schema_name")
				c.CatalogName = s.ucCatalog(uc, c.CatalogName, storeCatalogRule, "", "materialization_sets", k, "materialized_features", i, "offline_store_config", "catalog_name")
			}
			if c := f.OnlineStoreConfig; c != nil {
				c.SchemaName = s.ucSchema(uc, c.CatalogName, c.SchemaName, storeSchemaRule, "", "materialization_sets", k, "materialized_features", i, "online_store_config", "schema_name")
				c.CatalogName = s.ucCatalog(uc, c.CatalogName, storeCatalogRule, "", "materialization_sets", k, "materialized_features", i, "online_store_config", "catalog_name")
			}
		}
	}
	for k, e := range r.ModelServingEndpoints {
		if e == nil {
			continue
		}
		if e.AiGateway != nil && e.AiGateway.InferenceTableConfig != nil {
			c := e.AiGateway.InferenceTableConfig
			c.SchemaName = s.ucSchema(uc, c.CatalogName, c.SchemaName, storeSchemaRule, "", "model_serving_endpoints", k, "ai_gateway", "inference_table_config", "schema_name")
			c.CatalogName = s.ucCatalog(uc, c.CatalogName, storeCatalogRule, "", "model_serving_endpoints", k, "ai_gateway", "inference_table_config", "catalog_name")
		}
		if e.Config != nil && e.Config.AutoCaptureConfig != nil {
			c := e.Config.AutoCaptureConfig
			c.SchemaName = s.ucSchema(uc, c.CatalogName, c.SchemaName, storeSchemaRule, "", "model_serving_endpoints", k, "config", "auto_capture_config", "schema_name")
			c.CatalogName = s.ucCatalog(uc, c.CatalogName, storeCatalogRule, "", "model_serving_endpoints", k, "config", "auto_capture_config", "catalog_name")
		}
	}
	for k, x := range r.ModelServices {
		if x != nil {
			x.Parent = s.ucParent(uc, x.Parent, parentRule, "model_services", k, "parent")
		}
	}
	for k, x := range r.McpServices {
		if x != nil {
			x.Parent = s.ucParent(uc, x.Parent, parentRule, "mcp_services", k, "parent")
		}
	}
	for k, x := range r.ModelProviderServices {
		if x != nil {
			x.Parent = s.ucParent(uc, x.Parent, parentRule, "model_provider_services", k, "parent")
		}
	}
	for k, v := range r.Volumes {
		if v != nil {
			v.SchemaName = s.ucSchema(uc, v.CatalogName, v.SchemaName, schemaRule, "", "volumes", k, "schema_name")
			v.CatalogName = s.ucCatalog(uc, v.CatalogName, catalogRule, "", "volumes", k, "catalog_name")
		}
	}
	for k, v := range r.Secrets {
		if v != nil {
			v.SchemaName = s.ucSchema(uc, v.CatalogName, v.SchemaName, schemaRule, "", "secrets", k, "schema_name")
			v.CatalogName = s.ucCatalog(uc, v.CatalogName, catalogRule, "", "secrets", k, "catalog_name")
		}
	}
	for k, v := range r.RegisteredModels {
		if v != nil {
			v.SchemaName = s.ucSchema(uc, v.CatalogName, v.SchemaName, schemaRule, "", "registered_models", k, "schema_name")
			v.CatalogName = s.ucCatalog(uc, v.CatalogName, catalogRule, "", "registered_models", k, "catalog_name")
		}
	}
	for k, p := range r.Pipelines {
		if p != nil {
			p.Schema = s.ucSchema(uc, p.Catalog, p.Schema, "pipelines.*.{schema,target}#check#1", "", "pipelines", k, "schema")
			p.Target = s.ucSchema(uc, p.Catalog, p.Target, "pipelines.*.{schema,target}#check#1", "", "pipelines", k, "target")
			p.Catalog = s.ucCatalog(uc, p.Catalog, catalogRule, "", "pipelines", k, "catalog")
		}
	}
	for k, qm := range r.QualityMonitors {
		if qm == nil || strings.Contains(qm.OutputSchemaName, "${") {
			continue
		}
		if parts := strings.Split(qm.OutputSchemaName, "."); len(parts) == 2 {
			const rule = "quality_monitors.*.output_schema_name#check#1"
			whole := qm.OutputSchemaName
			schema := s.ucSchema(uc, parts[0], parts[1], rule, whole, "quality_monitors", k, "output_schema_name")
			qm.OutputSchemaName = s.ucCatalog(uc, parts[0], rule, whole, "quality_monitors", k, "output_schema_name") + "." + schema
		}
	}
	for k, sc := range r.Schemas {
		if sc != nil {
			sc.CatalogName = s.ucCatalog(uc, sc.CatalogName, catalogRule, "", "schemas", k, "catalog_name")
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

// triple is a name "catalog.schema.object" with its catalog and its schema as references. A name
// of another shape, or one that holds a reference, stays.
func (uc ucNames) triple(name string) string {
	parts := strings.Split(name, ".")
	if len(parts) != 3 || strings.Contains(name, "${") {
		return name
	}
	return uc.catalog(parts[0]) + "." + uc.schema(parts[0], parts[1]) + "." + parts[2]
}

// volumePath is a path "/Volumes/<catalog>/<schema>/<volume>[/...]" with the three names as
// references to the catalog, the schema and the volume of the bundle that have them. The volume is
// named by its name and not by its path, which is resolved before the deployment and would lose
// the dependency (Go capture_uc_dependencies.go resolveVolumePath).
func (uc ucNames) volumePath(r *config.Resources, path string) string {
	if !strings.HasPrefix(path, "/Volumes/") || strings.Contains(path, "${") {
		return path
	}
	parts := strings.SplitN(path, "/", 6)
	if len(parts) < 5 || parts[2] == "" || parts[3] == "" || parts[4] == "" {
		return path
	}
	catalog, schema := parts[2], parts[3]
	for _, k := range slices.Sorted(maps.Keys(r.Volumes)) {
		if v := r.Volumes[k]; v != nil && v.CatalogName == catalog && v.SchemaName == schema && v.Name == parts[4] {
			parts[4] = "${resources.volumes." + k + ".name}"
			break
		}
	}
	parts[2], parts[3] = uc.catalog(catalog), uc.schema(catalog, schema)
	return strings.Join(parts, "/")
}

// ucParent is the parent "schemas/<catalog>.<schema>" of an AI Gateway securable with its two names
// as references.
func (s *state) ucParent(uc ucNames, parent, rule string, path ...any) string {
	rest, ok := strings.CutPrefix(parent, "schemas/")
	if !ok || strings.Contains(parent, "${") {
		return parent
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 2 {
		return parent
	}
	schema := s.ucSchema(uc, parts[0], parts[1], rule, parent, path...)
	return "schemas/" + s.ucCatalog(uc, parts[0], rule, parent, path...) + "." + schema
}

// ucCatalog and ucSchema capture a catalog and a schema name. A name that more than one resource
// has is an error (Δ15): the rule's message names the resources, or, for a value made of several
// names (whole), the value.
func (s *state) ucCatalog(uc ucNames, name, rule, whole string, path ...any) string {
	if keys := uc.catalogs[name]; len(keys) > 1 {
		msg := fmt.Sprintf("%s is the name of more than one catalog of the bundle: %s", name, ucHits("catalogs.", keys))
		s.ucAmbiguous(rule, msg, whole, path)
	}
	return uc.catalog(name)
}

func (s *state) ucSchema(uc ucNames, catalog, name, rule, whole string, path ...any) string {
	if keys := uc.schemas[[2]string{catalog, name}]; len(keys) > 1 {
		msg := fmt.Sprintf("%s is the name of more than one schema of the bundle in catalog %s: %s", name, catalog, ucHits("schemas.", keys))
		s.ucAmbiguous(rule, msg, whole, path)
	}
	return uc.schema(catalog, name)
}

func (s *state) ucAmbiguous(rule, msg, whole string, path []any) {
	if whole != "" {
		msg = whole + " names a catalog or a schema that more than one resource of the bundle has"
	}
	s.report(stepRule(rule), diag.Error, msg, Pos{}, append([]any{"resources"}, path...)...)
}

// ucHits are the resources of the keys, as the spec's catalog_hits and schema_hits name them.
func ucHits(prefix string, keys []string) string {
	sorted := slices.Sorted(slices.Values(keys))
	for i, k := range sorted {
		sorted[i] = prefix + k
	}
	return strings.Join(sorted, ", ")
}
