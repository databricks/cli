package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/genieagents"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Shared bundle with schemas for resolveSchema tests.
func bundleWithSchemas() *bundle.Bundle {
	return &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Schemas: map[string]*resources.Schema{
					"schema1": {CreateSchema: catalog.CreateSchema{CatalogName: "catalog1", Name: "foobar"}},
					"schema2": {CreateSchema: catalog.CreateSchema{CatalogName: "catalog2", Name: "foobar"}},
					"schema3": {CreateSchema: catalog.CreateSchema{CatalogName: "catalog1", Name: "barfoo"}},
				},
			},
		},
	}
}

// Shared bundle with catalogs for resolveCatalog tests.
func bundleWithCatalogs() *bundle.Bundle {
	return &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"dev_catalog":  {CreateCatalog: catalog.CreateCatalog{Name: "catalog1"}},
					"prod_catalog": {CreateCatalog: catalog.CreateCatalog{Name: "catalog2"}},
				},
			},
		},
	}
}

func TestResolveSchema(t *testing.T) {
	b := bundleWithSchemas()

	tests := []struct {
		name        string
		catalogName string
		schemaName  string
		expected    string
	}{
		{"match_catalog1_foobar", "catalog1", "foobar", "${resources.schemas.schema1.name}"},
		{"match_catalog2_foobar", "catalog2", "foobar", "${resources.schemas.schema2.name}"},
		{"match_catalog1_barfoo", "catalog1", "barfoo", "${resources.schemas.schema3.name}"},
		{"no_match_wrong_catalog", "catalogX", "foobar", "foobar"},
		{"no_match_wrong_schema", "catalog1", "schemaX", "schemaX"},
		{"empty_catalog", "", "foobar", "foobar"},
		{"empty_schema", "catalog1", "", ""},
		{"both_empty", "", "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, resolveSchema(b, tc.catalogName, tc.schemaName))
		})
	}
}

func TestResolveCatalog(t *testing.T) {
	b := bundleWithCatalogs()

	tests := []struct {
		name        string
		catalogName string
		expected    string
	}{
		{"match_catalog1", "catalog1", "${resources.catalogs.dev_catalog.name}"},
		{"match_catalog2", "catalog2", "${resources.catalogs.prod_catalog.name}"},
		{"no_match", "catalogX", "catalogX"},
		{"empty", "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, resolveCatalog(b, tc.catalogName))
		})
	}
}

// Test that all resource types are wired correctly by defining a catalog, schema,
// and one of each resource type in a single bundle. Also verifies the ordering fix:
// schemas must be resolved last since their CatalogName gets mutated.
func TestCaptureUCDependencies(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"my_catalog": {CreateCatalog: catalog.CreateCatalog{Name: "mycatalog"}},
				},
				Schemas: map[string]*resources.Schema{
					"my_schema": {CreateSchema: catalog.CreateSchema{CatalogName: "mycatalog", Name: "myschema"}},
				},
				Volumes: map[string]*resources.Volume{
					"my_volume": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{
						CatalogName: "mycatalog", SchemaName: "myschema",
					}},
				},
				RegisteredModels: map[string]*resources.RegisteredModel{
					"my_model": {CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{
						CatalogName: "mycatalog", SchemaName: "myschema",
					}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"my_pipeline": {CreatePipeline: pipelines.CreatePipeline{
						Catalog: "mycatalog", Schema: "myschema",
					}},
				},
				QualityMonitors: map[string]*resources.QualityMonitor{
					"my_monitor": {CreateMonitor: catalog.CreateMonitor{
						OutputSchemaName: "mycatalog.myschema",
					}},
				},
				ZeroOpsAgents: map[string]*resources.ZeroOpsAgent{
					"monitor": {Scope: &zeroops.ZeroOpsAgentScope{
						Include: []zeroops.IncludeAssetSelector{
							{Schema: "mycatalog.myschema"},
							{Schema: "${resources.catalogs.my_catalog.name}.myschema"},
							{Tag: &zeroops.TagSelector{Key: "team", Value: "mycatalog.myschema"}},
						},
					}},
					"no_scope":  {},
					"nil_agent": nil,
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"my_endpoint": {CreateServingEndpoint: serving.CreateServingEndpoint{
						AiGateway: &serving.AiGatewayConfig{
							InferenceTableConfig: &serving.AiGatewayInferenceTableConfig{
								CatalogName: "mycatalog", SchemaName: "myschema",
							},
						},
					}},
				},
				ModelServices: map[string]*resources.ModelService{
					"my_model_service": {ModelServiceConfig: resources.ModelServiceConfig{
						Parent: "schemas/mycatalog.myschema", ModelServiceId: "myservice",
					}},
				},
				VectorSearchIndexes: map[string]*resources.VectorSearchIndex{
					"my_index": {CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{
						Name: "mycatalog.myschema.myindex",
					}},
				},
				Features: map[string]*resources.Feature{
					"my_feature": {Feature: ml.Feature{
						FullName: "mycatalog.myschema.myfeature",
					}},
				},
				McpServices: map[string]*resources.McpService{
					"my_mcp_service": {McpServiceConfig: resources.McpServiceConfig{
						Parent: "schemas/mycatalog.myschema", McpServiceId: "mymcp",
					}},
				},
				ModelProviderServices: map[string]*resources.ModelProviderService{
					"my_mps": {ModelProviderServiceConfig: resources.ModelProviderServiceConfig{
						Parent: "schemas/mycatalog.myschema", ModelProviderServiceId: "mymps",
					}},
				},
			},
		},
	}

	d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
	require.Nil(t, d)

	schemaRef := "${resources.schemas.my_schema.name}"
	catalogRef := "${resources.catalogs.my_catalog.name}"

	// Schema catalog dependency.
	assert.Equal(t, catalogRef, b.Config.Resources.Schemas["my_schema"].CatalogName)

	// Volume.
	assert.Equal(t, schemaRef, b.Config.Resources.Volumes["my_volume"].SchemaName)
	assert.Equal(t, catalogRef, b.Config.Resources.Volumes["my_volume"].CatalogName)

	// Registered model.
	assert.Equal(t, schemaRef, b.Config.Resources.RegisteredModels["my_model"].SchemaName)
	assert.Equal(t, catalogRef, b.Config.Resources.RegisteredModels["my_model"].CatalogName)

	// Pipeline.
	assert.Equal(t, schemaRef, b.Config.Resources.Pipelines["my_pipeline"].Schema)
	assert.Equal(t, catalogRef, b.Config.Resources.Pipelines["my_pipeline"].Catalog)

	// Quality monitor (compound "catalog.schema" field).
	assert.Equal(t, catalogRef+"."+schemaRef, b.Config.Resources.QualityMonitors["my_monitor"].OutputSchemaName)

	assert.Equal(t, []zeroops.IncludeAssetSelector{
		{Schema: catalogRef + "." + schemaRef},
		{Schema: catalogRef + ".myschema"},
		{Tag: &zeroops.TagSelector{Key: "team", Value: "mycatalog.myschema"}},
	}, b.Config.Resources.ZeroOpsAgents["monitor"].Scope.Include)

	// Model serving endpoint.
	itc := b.Config.Resources.ModelServingEndpoints["my_endpoint"].AiGateway.InferenceTableConfig
	assert.Equal(t, schemaRef, itc.SchemaName)
	assert.Equal(t, catalogRef, itc.CatalogName)

	// Model service (compound "schemas/{catalog}.{schema}" parent field).
	assert.Equal(t, "schemas/"+catalogRef+"."+schemaRef, b.Config.Resources.ModelServices["my_model_service"].Parent)

	// Vector search index (three-part "catalog.schema.index" name).
	assert.Equal(t, catalogRef+"."+schemaRef+".myindex", b.Config.Resources.VectorSearchIndexes["my_index"].Name)

	// Feature (three-part "catalog.schema.feature" full name).
	assert.Equal(t, catalogRef+"."+schemaRef+".myfeature", b.Config.Resources.Features["my_feature"].FullName)

	// MCP service (same compound parent field).
	assert.Equal(t, "schemas/"+catalogRef+"."+schemaRef, b.Config.Resources.McpServices["my_mcp_service"].Parent)

	// Model provider service (same compound parent field).
	assert.Equal(t, "schemas/"+catalogRef+"."+schemaRef, b.Config.Resources.ModelProviderServices["my_mps"].Parent)
}

// Pipeline schema and target are mutually exclusive; only the populated field
// should be resolved.
func TestCaptureUCDependenciesPipelineSchemaTarget(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Schemas: map[string]*resources.Schema{
					"s": {CreateSchema: catalog.CreateSchema{CatalogName: "c", Name: "n"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"with_schema": {CreatePipeline: pipelines.CreatePipeline{Catalog: "c", Schema: "n"}},
					"with_target": {CreatePipeline: pipelines.CreatePipeline{Catalog: "c", Target: "n"}},
				},
			},
		},
	}

	d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
	require.Nil(t, d)

	ref := "${resources.schemas.s.name}"

	assert.Equal(t, ref, b.Config.Resources.Pipelines["with_schema"].Schema)
	assert.Empty(t, b.Config.Resources.Pipelines["with_schema"].Target)

	assert.Equal(t, ref, b.Config.Resources.Pipelines["with_target"].Target)
	assert.Empty(t, b.Config.Resources.Pipelines["with_target"].Schema)
}

func TestCaptureUCDependenciesQualityMonitorEdgeCases(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"my_catalog": {CreateCatalog: catalog.CreateCatalog{Name: "mycatalog"}},
				},
				Schemas: map[string]*resources.Schema{
					"my_schema": {CreateSchema: catalog.CreateSchema{CatalogName: "mycatalog", Name: "myschema"}},
				},
				QualityMonitors: map[string]*resources.QualityMonitor{
					"catalog_only": {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: "mycatalog.other"}},
					"no_match":     {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: "other.other"}},
					"empty":        {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: ""}},
					"no_dot":       {CreateMonitor: catalog.CreateMonitor{OutputSchemaName: "nodot"}},
					"nil_monitor":  nil,
				},
			},
		},
	}

	d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
	require.Nil(t, d)

	assert.Equal(t, "${resources.catalogs.my_catalog.name}.other", b.Config.Resources.QualityMonitors["catalog_only"].OutputSchemaName)
	assert.Equal(t, "other.other", b.Config.Resources.QualityMonitors["no_match"].OutputSchemaName)
	assert.Empty(t, b.Config.Resources.QualityMonitors["empty"].OutputSchemaName)
	assert.Equal(t, "nodot", b.Config.Resources.QualityMonitors["no_dot"].OutputSchemaName)
	assert.Nil(t, b.Config.Resources.QualityMonitors["nil_monitor"])
}

func TestCaptureUCDependenciesModelServingEndpointEdgeCases(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"my_catalog": {CreateCatalog: catalog.CreateCatalog{Name: "mycatalog"}},
				},
				Schemas: map[string]*resources.Schema{
					"my_schema": {CreateSchema: catalog.CreateSchema{CatalogName: "mycatalog", Name: "myschema"}},
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					// AutoCaptureConfig path.
					"auto_capture": {CreateServingEndpoint: serving.CreateServingEndpoint{
						Config: &serving.EndpointCoreConfigInput{
							//nolint:staticcheck // SA1019: deprecated AutoCaptureConfigInput kept for bundle config compatibility
							AutoCaptureConfig: &serving.AutoCaptureConfigInput{
								CatalogName: "mycatalog", SchemaName: "myschema",
							},
						},
					}},
					// No match.
					"no_match": {CreateServingEndpoint: serving.CreateServingEndpoint{
						AiGateway: &serving.AiGatewayConfig{
							InferenceTableConfig: &serving.AiGatewayInferenceTableConfig{
								CatalogName: "other", SchemaName: "other",
							},
						},
					}},
					// Various nil nesting levels.
					"nil_gateway":         {CreateServingEndpoint: serving.CreateServingEndpoint{}},
					"nil_inference_table": {CreateServingEndpoint: serving.CreateServingEndpoint{AiGateway: &serving.AiGatewayConfig{}}},
					"nil_endpoint":        nil,
				},
			},
		},
	}

	d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
	require.Nil(t, d)

	schemaRef := "${resources.schemas.my_schema.name}"
	catalogRef := "${resources.catalogs.my_catalog.name}"

	acc := b.Config.Resources.ModelServingEndpoints["auto_capture"].Config.AutoCaptureConfig
	assert.Equal(t, schemaRef, acc.SchemaName)
	assert.Equal(t, catalogRef, acc.CatalogName)

	itc := b.Config.Resources.ModelServingEndpoints["no_match"].AiGateway.InferenceTableConfig
	assert.Equal(t, "other", itc.CatalogName)
	assert.Equal(t, "other", itc.SchemaName)

	assert.Nil(t, b.Config.Resources.ModelServingEndpoints["nil_endpoint"])
}

func TestCaptureUCDependenciesVectorSearchIndexEdgeCases(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"my_catalog": {CreateCatalog: catalog.CreateCatalog{Name: "mycatalog"}},
				},
				Schemas: map[string]*resources.Schema{
					"my_schema": {CreateSchema: catalog.CreateSchema{CatalogName: "mycatalog", Name: "myschema"}},
				},
				VectorSearchIndexes: map[string]*resources.VectorSearchIndex{
					"catalog_only": {CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{Name: "mycatalog.other.myindex"}},
					"no_match":     {CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{Name: "other.other.myindex"}},
					"empty":        {CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{Name: ""}},
					"two_part":     {CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{Name: "mycatalog.myschema"}},
					"nil_index":    nil,
				},
			},
		},
	}

	d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
	require.Nil(t, d)

	assert.Equal(t, "${resources.catalogs.my_catalog.name}.other.myindex", b.Config.Resources.VectorSearchIndexes["catalog_only"].Name)
	assert.Equal(t, "other.other.myindex", b.Config.Resources.VectorSearchIndexes["no_match"].Name)
	assert.Empty(t, b.Config.Resources.VectorSearchIndexes["empty"].Name)
	assert.Equal(t, "mycatalog.myschema", b.Config.Resources.VectorSearchIndexes["two_part"].Name)
	assert.Nil(t, b.Config.Resources.VectorSearchIndexes["nil_index"])
}

// Nil and empty resources should not panic.
func TestCaptureUCDependenciesNilResources(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				GenieAgents:           map[string]*resources.GenieAgent{"nil": nil, "empty": {}},
				Schemas:               map[string]*resources.Schema{"nil": nil, "empty": {}},
				Catalogs:              map[string]*resources.Catalog{"nil": nil, "empty": {}},
				Volumes:               map[string]*resources.Volume{"nil": nil, "empty": {}},
				RegisteredModels:      map[string]*resources.RegisteredModel{"nil": nil, "empty": {}},
				Pipelines:             map[string]*resources.Pipeline{"nil": nil, "empty": {}},
				QualityMonitors:       map[string]*resources.QualityMonitor{"nil": nil, "empty": {}},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{"nil": nil, "empty": {}},
				VectorSearchIndexes:   map[string]*resources.VectorSearchIndex{"nil": nil, "empty": {}},
				MaterializationSets:   map[string]*resources.MaterializationSet{"nil": nil, "empty": {}},
			},
		},
	}

	d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
	require.Nil(t, d)
}

func TestSplitUCName(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		n        int
		expected []string
		ok       bool
	}{
		{"three_part", "catalog.schema.index", 3, []string{"catalog", "schema", "index"}, true},
		{"two_part", "catalog.schema", 2, []string{"catalog", "schema"}, true},
		{"too_many_components", "a.b.c.d", 3, nil, false},
		{"too_few_components", "a.b", 3, nil, false},
		{"single_component", "a", 3, nil, false},
		{"empty", "", 3, nil, false},
		{"reference_over_counts", "${resources.catalogs.c.name}.schema.index", 3, nil, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parts, ok := splitUCName(tc.input, tc.n)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.expected, parts)
		})
	}
}

// A vector search index name that already contains a ${resources...} reference is left
// untouched: a mix of references and literals is not supported. Only a fully literal name
// with exactly three components has its catalog and schema captured.
func TestCaptureUCDependenciesVectorSearchIndexReferences(t *testing.T) {
	newBundle := func(indexName string) *bundle.Bundle {
		return &bundle.Bundle{
			Config: config.Root{
				Resources: config.Resources{
					Catalogs: map[string]*resources.Catalog{
						"dev_catalog": {CreateCatalog: catalog.CreateCatalog{Name: "catalog1"}},
					},
					Schemas: map[string]*resources.Schema{
						"my_schema": {CreateSchema: catalog.CreateSchema{CatalogName: "catalog1", Name: "myschema"}},
					},
					VectorSearchIndexes: map[string]*resources.VectorSearchIndex{
						"idx": {CreateVectorIndexRequest: vectorsearch.CreateVectorIndexRequest{Name: indexName}},
					},
				},
			},
		}
	}

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			"all_literal_captured",
			"catalog1.myschema.myindex",
			"${resources.catalogs.dev_catalog.name}.${resources.schemas.my_schema.name}.myindex",
		},
		{
			"catalog_reference_with_literal_schema_unsupported",
			"${resources.catalogs.dev_catalog.name}.myschema.myindex",
			"${resources.catalogs.dev_catalog.name}.myschema.myindex",
		},
		{
			"fully_referenced_unchanged",
			"${resources.catalogs.dev_catalog.name}.${resources.schemas.my_schema.name}.myindex",
			"${resources.catalogs.dev_catalog.name}.${resources.schemas.my_schema.name}.myindex",
		},
		{
			"more_than_three_components_skipped",
			"catalog1.myschema.my.index",
			"catalog1.myschema.my.index",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := newBundle(tc.input)
			d := bundle.Apply(t.Context(), b, CaptureUCDependencies())
			require.Nil(t, d)
			assert.Equal(t, tc.expected, b.Config.Resources.VectorSearchIndexes["idx"].Name)
		})
	}
}

func TestCaptureUCDependenciesGenieAgents(t *testing.T) {
	b := bundleWithSchemas()
	b.Config.Resources.Catalogs = bundleWithCatalogs().Config.Resources.Catalogs
	b.Config.Resources.Volumes = map[string]*resources.Volume{
		"my_volume": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{
			CatalogName: "catalog1", SchemaName: "foobar", Name: "myvolume",
		}},
	}
	cases := []struct{ input, want string }{
		{"catalog1.foobar.table1", "${resources.catalogs.dev_catalog.name}.${resources.schemas.schema1.name}.table1"},
		{"catalog1.barfoo.table2", "${resources.catalogs.dev_catalog.name}.${resources.schemas.schema3.name}.table2"},
		{"catalog1.other.table3", "${resources.catalogs.dev_catalog.name}.other.table3"},
		{"other.foobar.table4", "other.foobar.table4"},
		{"catalog1.foobar", "catalog1.foobar"},
		{"catalog1.foobar.table.extra", "catalog1.foobar.table.extra"},
		{"${resources.catalogs.dev_catalog.name}.foobar.table5", "${resources.catalogs.dev_catalog.name}.foobar.table5"},
		{"", ""},
	}
	agent := &resources.GenieAgent{Definition: genieagents.GenieAgentDefinition{
		Resources: &genieagents.GenieAgentResources{
			Volumes: []genieagents.GenieAgentVolume{
				{Path: "/Volumes/catalog1/foobar/myvolume/subdir//file/"},
				{Path: "/Volumes/catalog1/barfoo/unbundled"},
			},
			McpConnections: []genieagents.GenieAgentMcpConnection{{McpConnection: "catalog1.foobar.connection"}},
		},
		Instructions: &genieagents.GenieAgentInstructions{},
	}}
	for _, tc := range cases {
		agent.Definition.Resources.Tables = append(agent.Definition.Resources.Tables, genieagents.GenieAgentTable{Identifier: tc.input})
		agent.Definition.Resources.SqlFunctions = append(agent.Definition.Resources.SqlFunctions, genieagents.GenieAgentSqlFunction{Identifier: tc.input})
		agent.Definition.Instructions.JoinSpecs = append(agent.Definition.Instructions.JoinSpecs, genieagents.GenieAgentJoinSpec{
			Left:  genieagents.GenieAgentJoinSource{Identifier: tc.input},
			Right: genieagents.GenieAgentJoinSource{Identifier: tc.input},
			Sql:   "catalog1.foobar.table1.id = catalog1.foobar.table2.id",
		})
	}
	b.Config.Resources.GenieAgents = map[string]*resources.GenieAgent{
		"agent":             agent,
		"resources_only":    {Definition: genieagents.GenieAgentDefinition{Resources: &genieagents.GenieAgentResources{}}},
		"instructions_only": {Definition: genieagents.GenieAgentDefinition{Instructions: &genieagents.GenieAgentInstructions{}}},
	}
	require.Empty(t, bundle.Apply(t.Context(), b, CaptureUCDependencies()))
	agent = b.Config.Resources.GenieAgents["agent"]
	for i, tc := range cases {
		assert.Equal(t, tc.want, agent.Definition.Resources.Tables[i].Identifier)
		assert.Equal(t, tc.want, agent.Definition.Resources.SqlFunctions[i].Identifier)
		assert.Equal(t, tc.want, agent.Definition.Instructions.JoinSpecs[i].Left.Identifier)
		assert.Equal(t, tc.want, agent.Definition.Instructions.JoinSpecs[i].Right.Identifier)
		assert.Equal(t, "catalog1.foobar.table1.id = catalog1.foobar.table2.id", agent.Definition.Instructions.JoinSpecs[i].Sql)
	}
	assert.Equal(t, "catalog1.foobar.connection", agent.Definition.Resources.McpConnections[0].McpConnection)
	assert.Equal(t, "/Volumes/${resources.catalogs.dev_catalog.name}/${resources.schemas.schema1.name}/${resources.volumes.my_volume.name}/subdir//file/", agent.Definition.Resources.Volumes[0].Path)
	assert.Equal(t, "/Volumes/${resources.catalogs.dev_catalog.name}/${resources.schemas.schema3.name}/unbundled", agent.Definition.Resources.Volumes[1].Path)
	assert.Equal(t, "${resources.schemas.schema1.name}", b.Config.Resources.Volumes["my_volume"].SchemaName)
}

func TestResolveVolumePath(t *testing.T) {
	b := bundleWithSchemas()
	b.Config.Resources.Catalogs = bundleWithCatalogs().Config.Resources.Catalogs
	b.Config.Resources.Volumes = map[string]*resources.Volume{
		"volume":        {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "catalog1", SchemaName: "foobar", Name: "vol"}},
		"other_schema":  {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "catalog1", SchemaName: "other", Name: "vol"}},
		"other_catalog": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "other", SchemaName: "foobar", Name: "vol"}},
		"nil":           nil,
	}
	for _, tc := range []struct{ input, want string }{
		{"/Volumes/catalog1/foobar/vol", "/Volumes/${resources.catalogs.dev_catalog.name}/${resources.schemas.schema1.name}/${resources.volumes.volume.name}"},
		{"/Volumes/catalog1/foobar/vol/", "/Volumes/${resources.catalogs.dev_catalog.name}/${resources.schemas.schema1.name}/${resources.volumes.volume.name}/"},
		{"/Volumes/catalog1/foobar/vol/a//b/", "/Volumes/${resources.catalogs.dev_catalog.name}/${resources.schemas.schema1.name}/${resources.volumes.volume.name}/a//b/"},
		{"/Volumes/catalog1/other/vol", "/Volumes/${resources.catalogs.dev_catalog.name}/other/${resources.volumes.other_schema.name}"},
		{"/Volumes/other/foobar/vol", "/Volumes/other/foobar/${resources.volumes.other_catalog.name}"},
		{"/Volumes/catalog1/foobar/unbundled", "/Volumes/${resources.catalogs.dev_catalog.name}/${resources.schemas.schema1.name}/unbundled"},
		{"/Volumes/missing/foobar/vol", "/Volumes/missing/foobar/vol"},
		{"/Volumes/catalog1/missing/unbundled", "/Volumes/${resources.catalogs.dev_catalog.name}/missing/unbundled"},
		{"/Volumes/${resources.catalogs.dev_catalog.name}/foobar/vol", "/Volumes/${resources.catalogs.dev_catalog.name}/foobar/vol"},
		{"/Volumes/catalog1/${resources.schemas.schema1.name}/vol", "/Volumes/catalog1/${resources.schemas.schema1.name}/vol"},
		{"/Volumes/catalog1/foobar/vol/${var.subpath}", "/Volumes/catalog1/foobar/vol/${var.subpath}"},
		{"/Volumes/catalog1/foobar/vol/${unfinished", "/Volumes/catalog1/foobar/vol/${unfinished"},
		{"/volumes/catalog1/foobar/vol", "/volumes/catalog1/foobar/vol"},
		{"Volumes/catalog1/foobar/vol", "Volumes/catalog1/foobar/vol"},
		{"/Volumes/catalog1/foobar", "/Volumes/catalog1/foobar"},
		{"/Volumes//foobar/vol", "/Volumes//foobar/vol"},
		{"/Volumes/catalog1//vol", "/Volumes/catalog1//vol"},
		{"/Volumes/catalog1/foobar/", "/Volumes/catalog1/foobar/"},
		{"/Volumes/", "/Volumes/"},
		{"", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveVolumePath(b, tc.input))
		})
	}
}

func bundleWithDuplicateUCNames() *bundle.Bundle {
	return &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"cat_b": {CreateCatalog: catalog.CreateCatalog{Name: "cat"}},
					"cat_a": {CreateCatalog: catalog.CreateCatalog{Name: "cat"}},
				},
				Schemas: map[string]*resources.Schema{
					"schema_b": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "s"}},
					"schema_a": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "s"}},
				},
				Volumes: map[string]*resources.Volume{
					"vol_b": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "x", Name: "v"}},
					"vol_a": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "x", Name: "v"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"p": {CreatePipeline: pipelines.CreatePipeline{Catalog: "main", Schema: "s"}},
					"q": {CreatePipeline: pipelines.CreatePipeline{Catalog: "cat", Schema: "other"}},
				},
				GenieAgents: map[string]*resources.GenieAgent{
					"agent": {Definition: genieagents.GenieAgentDefinition{
						Resources: &genieagents.GenieAgentResources{
							Volumes: []genieagents.GenieAgentVolume{{Path: "/Volumes/main/x/v/f"}},
						},
					}},
				},
			},
		},
	}
}

// A name that several bundle resources define is captured as the first key in sorted
// order. Map iteration order is random, so the capture runs several times.
func TestCaptureUCDependenciesDuplicateNamesUseFirstKey(t *testing.T) {
	for range 20 {
		b := bundleWithDuplicateUCNames()
		diags := bundle.Apply(t.Context(), b, CaptureUCDependencies())
		require.Empty(t, diags)
		assert.Equal(t, "${resources.schemas.schema_a.name}", b.Config.Resources.Pipelines["p"].Schema)
		assert.Equal(t, "${resources.catalogs.cat_a.name}", b.Config.Resources.Pipelines["q"].Catalog)
		assert.Equal(t, "/Volumes/main/x/${resources.volumes.vol_a.name}/f", b.Config.Resources.GenieAgents["agent"].Definition.Resources.Volumes[0].Path)
	}

	diags := bundle.Apply(t.Context(), bundleWithDuplicateUCNames(), WarnDuplicateUCNames())
	require.Len(t, diags, 3)
	assert.Equal(t, "catalog cat is defined by several resources: resources.catalogs.cat_a, resources.catalogs.cat_b", diags[0].Summary)
	assert.Equal(t, "schema main.s is defined by several resources: resources.schemas.schema_a, resources.schemas.schema_b", diags[1].Summary)
	assert.Equal(t, "volume main.x.v is defined by several resources: resources.volumes.vol_a, resources.volumes.vol_b", diags[2].Summary)
}

// A schema from YAML has its catalog captured as a reference before Python adds a
// second schema with the same names; the warning still sees both.
func TestWarnDuplicateUCNamesComparesCapturedNames(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Catalogs: map[string]*resources.Catalog{
					"c": {CreateCatalog: catalog.CreateCatalog{Name: "main"}},
				},
				Schemas: map[string]*resources.Schema{
					"schema_a": {CreateSchema: catalog.CreateSchema{CatalogName: "${resources.catalogs.c.name}", Name: "s"}},
					"schema_b": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "s"}},
				},
				Volumes: map[string]*resources.Volume{
					"vol_a": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "${resources.catalogs.c.name}", SchemaName: "${resources.schemas.schema_a.name}", Name: "v"}},
					"vol_b": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "s", Name: "v"}},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, WarnDuplicateUCNames())
	require.Len(t, diags, 2)
	assert.Equal(t, "schema main.s is defined by several resources: resources.schemas.schema_a, resources.schemas.schema_b", diags[0].Summary)
	assert.Equal(t, "volume main.s.v is defined by several resources: resources.volumes.vol_a, resources.volumes.vol_b", diags[1].Summary)
}
