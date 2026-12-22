package resourcemutator

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

type captureUCDependencies struct{}

// If a user defines a UC schema in the bundle, other resources can refer to it using the
// `${resources.schemas.<schema_key>.name}` syntax. Using this syntax allows
// TF to capture the deploy time dependency this resource has on the schema and deploy changes
// to the schema before deploying the dependent resource.
//
// Similarly, if a user defines a UC catalog in the bundle, other resources can refer to it using
// the `${resources.catalogs.<catalog_key>.name}` syntax. This captures the deploy time
// dependency the resource has on the catalog.
//
// This mutator translates implicit catalog or schema references to the explicit syntax.
// When several bundle resources define the name, the first key in sorted order is used.
func CaptureUCDependencies() bundle.Mutator {
	return &captureUCDependencies{}
}

func (m *captureUCDependencies) Name() string {
	return "CaptureUCDependencies"
}

func schemaNameRef(key string) string {
	return fmt.Sprintf("${resources.schemas.%s.name}", key)
}

func catalogNameRef(key string) string {
	return fmt.Sprintf("${resources.catalogs.%s.name}", key)
}

// matchedKey returns the key of the bundle resource that a UC name is captured as.
// When several resources match, it is the first key in sorted order, so the result
// does not depend on Go map order. Capturing one of them (rather than none) keeps the
// deploy-time dependency and, in development mode, the name prefix of the referenced
// resource. WarnDuplicateUCNames reports such names.
func matchedKey(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return slices.Min(keys)
}

func schemaKeys(b *bundle.Bundle, catalogName, schemaName string) []string {
	var keys []string
	for k, s := range b.Config.Resources.Schemas {
		if s != nil && s.CatalogName == catalogName && s.Name == schemaName {
			keys = append(keys, k)
		}
	}
	return keys
}

func catalogKeys(b *bundle.Bundle, catalogName string) []string {
	var keys []string
	for k, c := range b.Config.Resources.Catalogs {
		if c != nil && c.Name == catalogName {
			keys = append(keys, k)
		}
	}
	return keys
}

func volumeKeys(b *bundle.Bundle, catalogName, schemaName, volumeName string) []string {
	var keys []string
	for k, v := range b.Config.Resources.Volumes {
		if v != nil && v.CatalogName == catalogName && v.SchemaName == schemaName && v.Name == volumeName {
			keys = append(keys, k)
		}
	}
	return keys
}

func findSchema(b *bundle.Bundle, catalogName, schemaName string) string {
	if catalogName == "" || schemaName == "" {
		return ""
	}
	return matchedKey(schemaKeys(b, catalogName, schemaName))
}

func findCatalog(b *bundle.Bundle, catalogName string) string {
	if catalogName == "" {
		return ""
	}
	return matchedKey(catalogKeys(b, catalogName))
}

type warnDuplicateUCNames struct{}

// WarnDuplicateUCNames warns about every UC name that several bundle resources of one
// type define. It runs once on the final configuration, after Python code added its
// resources, because CaptureUCDependencies also runs on just the resources that
// Python added or changed.
func WarnDuplicateUCNames() bundle.Mutator {
	return &warnDuplicateUCNames{}
}

func (m *warnDuplicateUCNames) Name() string {
	return "WarnDuplicateUCNames"
}

func (m *warnDuplicateUCNames) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	return duplicateUCNames(b)
}

// ucNameOf returns the name that a ${resources.<kind>.<key>.name} reference written by
// CaptureUCDependencies stands for, and any other value unchanged.
func ucNameOf(b *bundle.Bundle, value string) string {
	rest, ok := strings.CutPrefix(value, "${resources.")
	if !ok {
		return value
	}
	rest, ok = strings.CutSuffix(rest, ".name}")
	if !ok {
		return value
	}
	kind, key, ok := strings.Cut(rest, ".")
	if !ok {
		return value
	}
	switch kind {
	case "catalogs":
		if c := b.Config.Resources.Catalogs[key]; c != nil {
			return c.Name
		}
	case "schemas":
		if s := b.Config.Resources.Schemas[key]; s != nil {
			return s.Name
		}
	}
	return value
}

func duplicateUCNames(b *bundle.Bundle) diag.Diagnostics {
	// ucName is a resource type and its UC name; unused parts stay empty.
	type ucName struct{ kind, catalog, schema, name string }
	groups := map[ucName][]string{}
	for k, c := range b.Config.Resources.Catalogs {
		if c != nil && c.Name != "" {
			n := ucName{kind: "catalogs", name: c.Name}
			groups[n] = append(groups[n], k)
		}
	}
	for k, s := range b.Config.Resources.Schemas {
		if s != nil && s.CatalogName != "" && s.Name != "" {
			n := ucName{kind: "schemas", catalog: ucNameOf(b, s.CatalogName), name: s.Name}
			groups[n] = append(groups[n], k)
		}
	}
	for k, v := range b.Config.Resources.Volumes {
		if v != nil && v.CatalogName != "" && v.SchemaName != "" && v.Name != "" {
			n := ucName{kind: "volumes", catalog: ucNameOf(b, v.CatalogName), schema: ucNameOf(b, v.SchemaName), name: v.Name}
			groups[n] = append(groups[n], k)
		}
	}

	var diags diag.Diagnostics
	for n, keys := range groups {
		if len(keys) < 2 {
			continue
		}
		slices.Sort(keys)
		var fullName string
		switch n.kind {
		case "catalogs":
			fullName = "catalog " + n.name
		case "schemas":
			fullName = "schema " + n.catalog + "." + n.name
		default:
			fullName = "volume " + n.catalog + "." + n.schema + "." + n.name
		}
		var paths []*structpath.PathNode
		var names []string
		for _, k := range keys {
			p := structpath.NewPath(nil, "resources", n.kind, k)
			paths = append(paths, p)
			names = append(names, p.String())
		}
		d := diag.Warningf("%s is defined by several resources: %s", fullName, strings.Join(names, ", "))[0]
		d.Detail = "Unity Catalog names are unique, so deploy fails when it creates the second one."
		d.Paths = paths
		for _, p := range paths {
			d.Locations = append(d.Locations, b.Config.GetLocationsOf(p)...)
		}
		diags = append(diags, d)
	}
	slices.SortFunc(diags, func(x, y diag.Diagnostic) int { return strings.Compare(x.Summary, y.Summary) })
	return diags
}

// resolveSchema returns the explicit schema reference if the given catalogName and
// schemaName match a schema defined in the bundle (see matchedKey). Otherwise returns schemaName
// unchanged. Must be called before resolveCatalog on the same resource since
// findSchema needs the original (unmutated) catalogName.
func resolveSchema(b *bundle.Bundle, catalogName, schemaName string) string {
	if k := findSchema(b, catalogName, schemaName); k != "" {
		return schemaNameRef(k)
	}
	return schemaName
}

// resolveCatalog returns the explicit catalog reference if catalogName matches
// a catalog defined in the bundle (see matchedKey). Otherwise returns catalogName unchanged.
func resolveCatalog(b *bundle.Bundle, catalogName string) string {
	if k := findCatalog(b, catalogName); k != "" {
		return catalogNameRef(k)
	}
	return catalogName
}

// splitUCName splits a compound UC identifier into exactly n dot-separated
// components, returning false if it has a different number of components. Callers
// skip names containing a ${...} reference beforehand, so this is a plain split:
// a reference would push the component count past n and be rejected here anyway.
func splitUCName(name string, n int) ([]string, bool) {
	parts := strings.Split(name, ".")
	if len(parts) != n {
		return nil, false
	}
	return parts, true
}

// resolveTwoPartName captures dependencies in a literal catalog.schema name.
func resolveTwoPartName(b *bundle.Bundle, name string) string {
	parts, ok := splitUCName(name, 2)
	if !ok {
		return name
	}
	catalogName, schemaName := parts[0], parts[1]
	return resolveCatalog(b, catalogName) + "." + resolveSchema(b, catalogName, schemaName)
}

// resolveAiGatewayParent rewrites a `schemas/{catalog}.{schema}` parent reference so that
// a catalog or schema defined in the same bundle becomes an explicit deploy-time
// dependency. AI Gateway securables address their parent schema with this
// compound field rather than separate catalog/schema fields.
func resolveAiGatewayParent(b *bundle.Bundle, parent string) string {
	rest, ok := strings.CutPrefix(parent, "schemas/")
	if !ok {
		return parent
	}
	return "schemas/" + resolveTwoPartName(b, rest)
}

// resolveThreePartName applies resolveCatalog and resolveSchema to the catalog and
// schema of a "catalog.schema.name" UC identifier. A name that is not three parts, or
// that already contains a reference, is returned unchanged; a mix of references and
// literals is not supported.
func resolveThreePartName(b *bundle.Bundle, name string) string {
	if structvar.ContainsVariableReference(name) {
		return name
	}
	parts, ok := splitUCName(name, 3)
	if !ok {
		return name
	}
	catalogName, schemaName := parts[0], parts[1]
	return resolveCatalog(b, catalogName) + "." + resolveSchema(b, catalogName, schemaName) + "." + parts[2]
}

// resolveVolumePath captures the volume name rather than volume_path, which is
// resolved before deployment and would lose the dependency on the volume.
func resolveVolumePath(b *bundle.Bundle, path string) string {
	if !strings.HasPrefix(path, "/Volumes/") || strings.Contains(path, "${") {
		return path
	}
	parts := strings.SplitN(path, "/", 6)
	if len(parts) < 5 || parts[2] == "" || parts[3] == "" || parts[4] == "" {
		return path
	}
	catalogName, schemaName, volumeName := parts[2], parts[3], parts[4]
	if key := matchedKey(volumeKeys(b, catalogName, schemaName, volumeName)); key != "" {
		parts[4] = fmt.Sprintf("${resources.volumes.%s.name}", key)
	}
	parts[2] = resolveCatalog(b, catalogName)
	parts[3] = resolveSchema(b, catalogName, schemaName)
	return strings.Join(parts, "/")
}

func (m *captureUCDependencies) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Match volume paths before volumes and schemas lose their original names.
	for _, agent := range b.Config.Resources.GenieAgents {
		if agent == nil {
			continue
		}
		if resources := agent.Definition.Resources; resources != nil {
			for i := range resources.Tables {
				resources.Tables[i].Identifier = resolveThreePartName(b, resources.Tables[i].Identifier)
			}
			for i := range resources.SqlFunctions {
				resources.SqlFunctions[i].Identifier = resolveThreePartName(b, resources.SqlFunctions[i].Identifier)
			}
			for i := range resources.Volumes {
				resources.Volumes[i].Path = resolveVolumePath(b, resources.Volumes[i].Path)
			}
		}
		if instructions := agent.Definition.Instructions; instructions != nil {
			for i := range instructions.JoinSpecs {
				join := &instructions.JoinSpecs[i]
				join.Left.Identifier = resolveThreePartName(b, join.Left.Identifier)
				join.Right.Identifier = resolveThreePartName(b, join.Right.Identifier)
			}
		}
	}

	// Resolve resources that depend on schemas before resolving schemas themselves.
	// The schema resolution below modifies schema.CatalogName, and findSchema
	// (used by resolveSchema) matches against the original schema.CatalogName value.
	for _, v := range b.Config.Resources.Volumes {
		if v == nil {
			continue
		}
		v.SchemaName = resolveSchema(b, v.CatalogName, v.SchemaName)
		v.CatalogName = resolveCatalog(b, v.CatalogName)
	}
	for _, s := range b.Config.Resources.Secrets {
		if s == nil {
			continue
		}
		s.SchemaName = resolveSchema(b, s.CatalogName, s.SchemaName)
		s.CatalogName = resolveCatalog(b, s.CatalogName)
	}
	for _, rm := range b.Config.Resources.RegisteredModels {
		if rm == nil {
			continue
		}
		rm.SchemaName = resolveSchema(b, rm.CatalogName, rm.SchemaName)
		rm.CatalogName = resolveCatalog(b, rm.CatalogName)
	}
	for _, p := range b.Config.Resources.Pipelines {
		if p == nil {
			continue
		}
		// "schema" and "target" have the same semantics in the SDP API but are mutually
		// exclusive i.e. only one can be set at a time.
		p.Schema = resolveSchema(b, p.Catalog, p.Schema)
		p.Target = resolveSchema(b, p.Catalog, p.Target)
		p.Catalog = resolveCatalog(b, p.Catalog)
	}
	for _, qm := range b.Config.Resources.QualityMonitors {
		if qm == nil || qm.OutputSchemaName == "" {
			continue
		}
		// A name that already contains a reference is left as is: we only rewrite a
		// fully literal name and do not support a mix of references and literals.
		if structvar.ContainsVariableReference(qm.OutputSchemaName) {
			continue
		}
		qm.OutputSchemaName = resolveTwoPartName(b, qm.OutputSchemaName)
	}
	for _, agent := range b.Config.Resources.ZeroOpsAgents {
		if agent == nil || agent.Scope == nil {
			continue
		}
		for i := range agent.Scope.Include {
			selector := &agent.Scope.Include[i]
			if selector.Schema == "" || structvar.ContainsVariableReference(selector.Schema) {
				continue
			}
			selector.Schema = resolveTwoPartName(b, selector.Schema)
		}
	}
	for _, idx := range b.Config.Resources.VectorSearchIndexes {
		if idx == nil {
			continue
		}
		idx.Name = resolveThreePartName(b, idx.Name)
	}
	for _, f := range b.Config.Resources.Features {
		if f == nil {
			continue
		}
		f.FullName = resolveThreePartName(b, f.FullName)
	}
	for _, set := range b.Config.Resources.MaterializationSets {
		if set == nil {
			continue
		}
		for i := range set.MaterializedFeatures {
			member := &set.MaterializedFeatures[i]
			if offline := member.OfflineStoreConfig; offline != nil {
				offline.SchemaName = resolveSchema(b, offline.CatalogName, offline.SchemaName)
				offline.CatalogName = resolveCatalog(b, offline.CatalogName)
			}
			if online := member.OnlineStoreConfig; online != nil {
				online.SchemaName = resolveSchema(b, online.CatalogName, online.SchemaName)
				online.CatalogName = resolveCatalog(b, online.CatalogName)
			}
		}
	}
	for _, fs := range b.Config.Resources.FeatureSpecs {
		if fs == nil {
			continue
		}
		fs.Name = resolveThreePartName(b, fs.Name)
	}
	for _, mse := range b.Config.Resources.ModelServingEndpoints {
		if mse == nil {
			continue
		}
		if mse.AiGateway != nil && mse.AiGateway.InferenceTableConfig != nil {
			itc := mse.AiGateway.InferenceTableConfig
			itc.SchemaName = resolveSchema(b, itc.CatalogName, itc.SchemaName)
			itc.CatalogName = resolveCatalog(b, itc.CatalogName)
		}
		// AutoCaptureConfig is deprecated but still in use.
		if mse.Config != nil && mse.Config.AutoCaptureConfig != nil {
			acc := mse.Config.AutoCaptureConfig
			acc.SchemaName = resolveSchema(b, acc.CatalogName, acc.SchemaName)
			acc.CatalogName = resolveCatalog(b, acc.CatalogName)
		}
	}
	for _, ms := range b.Config.Resources.ModelServices {
		if ms == nil {
			continue
		}
		// A parent that already contains a reference is left as is; a mix of
		// references and literals is not supported.
		if structvar.ContainsVariableReference(ms.Parent) {
			continue
		}
		ms.Parent = resolveAiGatewayParent(b, ms.Parent)
	}
	for _, ms := range b.Config.Resources.McpServices {
		if ms == nil {
			continue
		}
		ms.Parent = resolveAiGatewayParent(b, ms.Parent)
	}
	for _, mps := range b.Config.Resources.ModelProviderServices {
		if mps == nil {
			continue
		}
		mps.Parent = resolveAiGatewayParent(b, mps.Parent)
	}

	// Schemas are resolved last because the schema catalog resolution modifies
	// schema.CatalogName, and findSchema (used by resolveSchema above) matches
	// against the original schema.CatalogName value.
	for _, s := range b.Config.Resources.Schemas {
		if s == nil {
			continue
		}
		s.CatalogName = resolveCatalog(b, s.CatalogName)
	}
	return nil
}
