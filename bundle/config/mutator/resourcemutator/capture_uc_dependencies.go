package resourcemutator

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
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
// This mutator translates any implicit catalog or schema references to the explicit syntax.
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

func findSchema(b *bundle.Bundle, catalogName, schemaName string) (string, *resources.Schema) {
	if catalogName == "" || schemaName == "" {
		return "", nil
	}

	for k, s := range b.Config.Resources.Schemas {
		if s != nil && s.CatalogName == catalogName && s.Name == schemaName {
			return k, s
		}
	}
	return "", nil
}

func findCatalog(b *bundle.Bundle, catalogName string) (string, *resources.Catalog) {
	if catalogName == "" {
		return "", nil
	}

	for k, c := range b.Config.Resources.Catalogs {
		if c != nil && c.Name == catalogName {
			return k, c
		}
	}
	return "", nil
}

// resolveSchema returns the explicit schema reference if the given catalogName
// and schemaName match a schema defined in the bundle. Otherwise returns schemaName
// unchanged. Must be called before resolveCatalog on the same resource since
// findSchema needs the original (unmutated) catalogName.
func resolveSchema(b *bundle.Bundle, catalogName, schemaName string) string {
	k, s := findSchema(b, catalogName, schemaName)
	if s != nil {
		return schemaNameRef(k)
	}
	return schemaName
}

// resolveCatalog returns the explicit catalog reference if catalogName matches
// a catalog defined in the bundle. Otherwise returns catalogName unchanged.
func resolveCatalog(b *bundle.Bundle, catalogName string) string {
	k, c := findCatalog(b, catalogName)
	if c != nil {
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

// resolveAiGatewayParent rewrites a `schemas/{catalog}.{schema}` parent reference so that
// a catalog or schema defined in the same bundle becomes an explicit deploy-time
// dependency. AI Gateway securables address their parent schema with this
// compound field rather than separate catalog/schema fields.
func resolveAiGatewayParent(b *bundle.Bundle, parent string) string {
	rest, ok := strings.CutPrefix(parent, "schemas/")
	if !ok {
		return parent
	}
	parts, ok := splitUCName(rest, 2)
	if !ok {
		return parent
	}
	catalogName, schemaName := parts[0], parts[1]
	return "schemas/" + resolveCatalog(b, catalogName) + "." + resolveSchema(b, catalogName, schemaName)
}

// resolveThreePartName applies resolveCatalog and resolveSchema to the catalog and
// schema of a "catalog.schema.name" UC identifier. A name that is not three parts, or
// that already contains a reference, is returned unchanged; a mix of references and
// literals is not supported.
func resolveThreePartName(b *bundle.Bundle, name string) string {
	if dynvar.ContainsVariableReference(name) {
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
	for key, volume := range b.Config.Resources.Volumes {
		if volume != nil && volume.CatalogName == catalogName && volume.SchemaName == schemaName && volume.Name == volumeName {
			parts[4] = fmt.Sprintf("${resources.volumes.%s.name}", key)
			break
		}
	}
	parts[2] = resolveCatalog(b, catalogName)
	parts[3] = resolveSchema(b, catalogName, schemaName)
	return strings.Join(parts, "/")
}

// aiGatewayServiceRef returns a reference to the id of the AI Gateway service with the given
// "catalog.schema.service" full name, or "" if the bundle does not define it. The id of these
// resources is that full name.
func aiGatewayServiceRef(b *bundle.Bundle, securableType catalog.SecurableType, fullName string) string {
	matches := func(parent, serviceID string) bool {
		return parent+"."+serviceID == "schemas/"+fullName
	}
	switch securableType {
	case catalog.SecurableTypeModelService:
		for k, s := range b.Config.Resources.ModelServices {
			if s != nil && matches(s.Parent, s.ModelServiceId) {
				return fmt.Sprintf("${resources.model_services.%s.id}", k)
			}
		}
	case catalog.SecurableTypeMcpService:
		for k, s := range b.Config.Resources.McpServices {
			if s != nil && matches(s.Parent, s.McpServiceId) {
				return fmt.Sprintf("${resources.mcp_services.%s.id}", k)
			}
		}
	case catalog.SecurableTypeModelProviderService:
		for k, s := range b.Config.Resources.ModelProviderServices {
			if s != nil && matches(s.Parent, s.ModelProviderServiceId) {
				return fmt.Sprintf("${resources.model_provider_services.%s.id}", k)
			}
		}
	default:
	}
	return ""
}

// resolvePolicySecurable rewrites the full name of the securable a policy is defined on so that
// a catalog, schema or AI Gateway service defined in the same bundle becomes an explicit
// deploy-time dependency. A metastore is never defined in a bundle.
func resolvePolicySecurable(b *bundle.Bundle, securableType catalog.SecurableType, fullName string) string {
	if dynvar.ContainsVariableReference(fullName) {
		return fullName
	}
	switch securableType {
	case catalog.SecurableTypeCatalog:
		return resolveCatalog(b, fullName)
	case catalog.SecurableTypeSchema:
		parts, ok := splitUCName(fullName, 2)
		if !ok {
			return fullName
		}
		return resolveCatalog(b, parts[0]) + "." + resolveSchema(b, parts[0], parts[1])
	case catalog.SecurableTypeModelService, catalog.SecurableTypeMcpService, catalog.SecurableTypeModelProviderService:
		if ref := aiGatewayServiceRef(b, securableType, fullName); ref != "" {
			return ref
		}
		return resolveThreePartName(b, fullName)
	default:
		return fullName
	}
}

func (m *captureUCDependencies) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Match policy securables before the services, schemas and catalogs they name are rewritten.
	for _, p := range b.Config.Resources.Policies {
		if p == nil {
			continue
		}
		p.OnSecurableFullname = resolvePolicySecurable(b, p.OnSecurableType, p.OnSecurableFullname)
	}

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
		if dynvar.ContainsVariableReference(qm.OutputSchemaName) {
			continue
		}
		// OutputSchemaName is a compound "catalog.schema" string.
		parts, ok := splitUCName(qm.OutputSchemaName, 2)
		if !ok {
			continue
		}
		catalogName, schemaName := parts[0], parts[1]
		resolved := resolveCatalog(b, catalogName) + "." + resolveSchema(b, catalogName, schemaName)
		if resolved != qm.OutputSchemaName {
			qm.OutputSchemaName = resolved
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
		if dynvar.ContainsVariableReference(ms.Parent) {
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
