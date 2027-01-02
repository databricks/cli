package generate

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func testBundle(t *testing.T) (context.Context, *bundle.Bundle, *mocks.MockWorkspaceClient) {
	t.Helper()
	m := mocks.NewMockWorkspaceClient(t)
	b := &bundle.Bundle{BundleRootPath: t.TempDir()}
	b.SetWorkpaceClient(m.WorkspaceClient)
	ctx := logdiag.InitContext(cmdio.MockDiscard(t.Context()))
	logdiag.SetCollect(ctx, true)
	return ctx, b, m
}

func generateCatalog(t *testing.T, opts resourceOptions) (context.Context, *bundle.Bundle, string, error) {
	t.Helper()
	ctx, b, m := testBundle(t)
	m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, opts.id).Return(&catalog.CatalogInfo{
		Name:        opts.id,
		Comment:     "primary",
		Owner:       "someone@example.com",
		CatalogType: catalog.CatalogTypeManagedCatalog,
		StorageRoot: "s3://bucket",
	}, nil).Maybe()
	key, err := generateResource(ctx, b, "catalogs", config.SupportedResources()["catalogs"], opts)
	return ctx, b, key, err
}

func TestGenerateResourceWritesConfig(t *testing.T) {
	ctx, b, key, err := generateCatalog(t, resourceOptions{id: "My Catalog", configDir: "resources"})
	require.NoError(t, err)
	assert.Equal(t, "my_catalog", key)

	data, err := os.ReadFile(filepath.Join(b.BundleRootPath, "resources", "my_catalog.catalog.yml"))
	require.NoError(t, err)
	// Owner and catalog type are not part of the create request and are dropped.
	assert.Equal(t, `resources:
  catalogs:
    my_catalog:
      comment: primary
      name: My Catalog
      storage_root: s3://bucket
`, string(data))

	// The bundle has no include patterns, so the file is reported as not included.
	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 1)
	assert.Equal(t, "Generated configuration is not included in the bundle", diags[0].Summary)
}

func TestGenerateResourceHonorsKeyAndConfigDir(t *testing.T) {
	_, b, key, err := generateCatalog(t, resourceOptions{id: "main", key: "k", configDir: "conf"})
	require.NoError(t, err)
	assert.Equal(t, "k", key)
	assert.FileExists(t, filepath.Join(b.BundleRootPath, "conf", "k.catalog.yml"))
}

func TestGenerateResourceRefusesToOverwriteWithoutForce(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, "main").Return(&catalog.CatalogInfo{Name: "main"}, nil)
	existing := filepath.Join(b.BundleRootPath, "resources", "main.catalog.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(existing), 0o755))
	require.NoError(t, os.WriteFile(existing, []byte("keep"), 0o644))
	desc := config.SupportedResources()["catalogs"]

	opts := resourceOptions{id: "main", configDir: "resources"}
	_, err := generateResource(ctx, b, "catalogs", desc, opts)
	assert.ErrorContains(t, err, "already exists")

	opts.force = true
	_, err = generateResource(ctx, b, "catalogs", desc, opts)
	require.NoError(t, err)
	data, err := os.ReadFile(existing)
	require.NoError(t, err)
	assert.Contains(t, string(data), "name: main")
}

func TestGenerateResourceRejectsKeysThatAreNotPlainNames(t *testing.T) {
	// cat_, cat- and -cat cannot be named by a ${resources...} reference.
	for _, key := range []string{"my key/../x", `a\b`, "a.b", "a[0]", "a*", "${var.k}", "cat_", "cat-", "-cat", "_"} {
		t.Run(key, func(t *testing.T) {
			_, b, _, err := generateCatalog(t, resourceOptions{id: "main", key: key, configDir: "resources", force: true})
			assert.ErrorContains(t, err, "can only contain letters, digits")
			assert.NoDirExists(t, filepath.Join(b.BundleRootPath, "resources"))
		})
	}
}

func TestGenerateResourceAcceptsReferenceableKeys(t *testing.T) {
	for _, key := range []string{"_cat", "0cat", "123", "my-cat_1"} {
		t.Run(key, func(t *testing.T) {
			_, b, _, err := generateCatalog(t, resourceOptions{id: "main", key: key, configDir: "resources"})
			require.NoError(t, err)
			assert.FileExists(t, filepath.Join(b.BundleRootPath, "resources", key+".catalog.yml"))
		})
	}
}

func TestGenerateResourceRejectsKeysInUse(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, "main").Return(&catalog.CatalogInfo{Name: "main"}, nil)
	desc := config.SupportedResources()["catalogs"]
	generated := filepath.Join(b.BundleRootPath, "resources", "main.catalog.yml")
	root, diags := config.LoadFromBytes(filepath.Join(b.BundleRootPath, "databricks.yml"), []byte(`
resources:
  jobs:
    sales:
      name: sales
scripts:
  deploy:
    content: echo
`))
	require.Empty(t, diags)
	b.Config = *root

	for _, key := range []string{"sales", "deploy"} {
		_, err := generateResource(ctx, b, "catalogs", desc, resourceOptions{id: "main", key: key, configDir: "resources"})
		assert.ErrorContains(t, err, "is already used by")
	}
	assert.NoDirExists(t, filepath.Join(b.BundleRootPath, "resources"))

	// A catalog with the same key in another file of the bundle is another definition.
	root, diags = config.LoadFromBytes(filepath.Join(b.BundleRootPath, "resources", "other.yml"), []byte("resources:\n  catalogs:\n    main:\n      name: other\n"))
	require.Empty(t, diags)
	b.Config = *root
	_, err := generateResource(ctx, b, "catalogs", desc, resourceOptions{id: "main", configDir: "resources", force: true})
	assert.ErrorContains(t, err, `resource key "main" is already used by resources.catalogs.main at `+filepath.ToSlash(filepath.Join(b.BundleRootPath, "resources", "other.yml")))
	assert.NoFileExists(t, generated)

	// Generating a catalog into the file that already defines it replaces it.
	root, diags = config.LoadFromBytes(generated, []byte("resources:\n  catalogs:\n    main:\n      name: main\n"))
	require.Empty(t, diags)
	b.Config = *root
	_, err = generateResource(ctx, b, "catalogs", desc, resourceOptions{id: "main", configDir: "resources", force: true})
	require.NoError(t, err)
	assert.FileExists(t, generated)
}

func TestGenerateResourceWarnsThatPythonKeysAreNotChecked(t *testing.T) {
	for name, yml := range map[string]string{
		"python":       "python:\n  resources:\n  - resources:load_resources\n",
		"experimental": "experimental:\n  python:\n    resources:\n    - resources:load_resources\n",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, b, m := testBundle(t)
			m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, "main").Return(&catalog.CatalogInfo{Name: "main"}, nil)
			root, diags := config.LoadFromBytes(filepath.Join(b.BundleRootPath, "databricks.yml"), []byte(yml))
			require.Empty(t, diags)
			b.Config = *root

			_, err := generateResource(ctx, b, "catalogs", config.SupportedResources()["catalogs"], resourceOptions{id: "main", configDir: "resources"})
			require.NoError(t, err)
			diags = logdiag.FlushCollected(ctx)
			require.Len(t, diags, 2)
			assert.Equal(t, "Resource keys defined in Python code are not checked", diags[0].Summary)
			assert.Contains(t, diags[0].Detail, `also uses the key "main"`)
		})
	}
}

func TestGenerateResourceReplacesItsOwnDefinitionUnderRelativeBundleRoot(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, "main").Return(&catalog.CatalogInfo{Name: "main"}, nil)
	t.Chdir(filepath.Dir(b.BundleRootPath))
	b.BundleRootPath = filepath.Base(b.BundleRootPath)
	generated := filepath.Join(b.BundleRootPath, "resources", "main.catalog.yml")
	root, diags := config.LoadFromBytes(generated, []byte("resources:\n  catalogs:\n    main:\n      name: main\n"))
	require.Empty(t, diags)
	b.Config = *root

	_, err := generateResource(ctx, b, "catalogs", config.SupportedResources()["catalogs"], resourceOptions{id: "main", configDir: "resources", force: true})
	require.NoError(t, err)
	assert.FileExists(t, generated)
}

func TestGenerateResourceReturnsReadError(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockCatalogsAPI().EXPECT().GetByName(mock.Anything, "missing").Return(nil, errors.New("catalog not found"))

	_, err := generateResource(ctx, b, "catalogs", config.SupportedResources()["catalogs"], resourceOptions{id: "missing", configDir: "resources"})
	assert.EqualError(t, err, "catalog not found")
}

func TestGenerateResourceUnwrapsExperimentResponse(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockExperimentsAPI().EXPECT().GetExperiment(mock.Anything, ml.GetExperimentRequest{ExperimentId: "123"}).Return(&ml.GetExperimentResponse{
		Experiment: &ml.Experiment{
			ExperimentId:     "123",
			Name:             "/Users/someone/My Experiment",
			ArtifactLocation: "dbfs:/artifacts",
			LifecycleStage:   "active",
		},
	}, nil)

	key, err := generateResource(ctx, b, "experiments", config.SupportedResources()["experiments"], resourceOptions{id: "123", configDir: "resources"})
	require.NoError(t, err)
	assert.Equal(t, "users_someone_my_experiment", key)

	data, err := os.ReadFile(filepath.Join(b.BundleRootPath, "resources", "users_someone_my_experiment.experiment.yml"))
	require.NoError(t, err)
	assert.Equal(t, `resources:
  experiments:
    users_someone_my_experiment:
      artifact_location: dbfs:/artifacts
      name: /Users/someone/My Experiment
`, string(data))
}

func TestGenerateResourceKeepsChosenSingleUser(t *testing.T) {
	for _, tc := range []struct {
		name       string
		singleUser string
		want       string
	}{
		{
			name:       "creator",
			singleUser: "creator@example.com",
		},
		{
			name:       "service principal",
			singleUser: "6b7a5f1e-0000-0000-0000-000000000000",
			want:       "      single_user_name: 6b7a5f1e-0000-0000-0000-000000000000\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, b, m := testBundle(t)
			m.GetMockClustersAPI().EXPECT().GetByClusterId(mock.Anything, "0101").Return(&compute.ClusterDetails{
				ClusterId:        "0101",
				ClusterName:      "c",
				CreatorUserName:  "creator@example.com",
				DataSecurityMode: compute.DataSecurityModeSingleUser,
				SingleUserName:   tc.singleUser,
				SparkVersion:     "15.4.x-scala2.12",
			}, nil)
			m.GetMockLibrariesAPI().EXPECT().ClusterStatusByClusterId(mock.Anything, "0101").Return(&compute.ClusterLibraryStatuses{}, nil)

			_, err := generateResource(ctx, b, "clusters", config.SupportedResources()["clusters"], resourceOptions{id: "0101", configDir: "resources"})
			require.NoError(t, err)

			data, err := os.ReadFile(filepath.Join(b.BundleRootPath, "resources", "c.cluster.yml"))
			require.NoError(t, err)
			assert.Equal(t, `resources:
  clusters:
    c:
      cluster_name: c
      data_security_mode: SINGLE_USER
`+tc.want+`      spark_version: 15.4.x-scala2.12
`, string(data))
		})
	}
}

func TestGenerateResourceQuotesStringMapValues(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockClustersAPI().EXPECT().GetByClusterId(mock.Anything, "0101").Return(&compute.ClusterDetails{
		ClusterId:    "0101",
		ClusterName:  "c",
		CustomTags:   map[string]string{"team": "NULL"},
		SparkConf:    map[string]string{"spark.speculation": "True"},
		SparkVersion: "15.4.x-scala2.12",
	}, nil)
	m.GetMockLibrariesAPI().EXPECT().ClusterStatusByClusterId(mock.Anything, "0101").Return(&compute.ClusterLibraryStatuses{}, nil)

	_, err := generateResource(ctx, b, "clusters", config.SupportedResources()["clusters"], resourceOptions{id: "0101", configDir: "resources"})
	require.NoError(t, err)

	// Unquoted, True would load as a bool and NULL as null.
	data, err := os.ReadFile(filepath.Join(b.BundleRootPath, "resources", "c.cluster.yml"))
	require.NoError(t, err)
	assert.Equal(t, `resources:
  clusters:
    c:
      cluster_name: c
      custom_tags:
        "team": "NULL"
      spark_conf:
        "spark.speculation": "True"
      spark_version: 15.4.x-scala2.12
`, string(data))
}

func TestGenerateResourceWarnsAboutClusterLibraries(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockClustersAPI().EXPECT().GetByClusterId(mock.Anything, "0101").Return(&compute.ClusterDetails{
		ClusterId:    "0101",
		ClusterName:  "c",
		SparkVersion: "15.4.x-scala2.12",
	}, nil)
	m.GetMockLibrariesAPI().EXPECT().ClusterStatusByClusterId(mock.Anything, "0101").Return(&compute.ClusterLibraryStatuses{
		LibraryStatuses: []compute.LibraryFullStatus{
			{Library: &compute.Library{Pypi: &compute.PythonPyPiLibrary{Package: "requests"}}, Status: compute.LibraryInstallStatusInstalled},
		},
	}, nil)

	_, err := generateResource(ctx, b, "clusters", config.SupportedResources()["clusters"], resourceOptions{id: "0101", configDir: "resources"})
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(b.BundleRootPath, "resources", "c.cluster.yml"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "libraries")

	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 2)
	assert.Equal(t, "Generated configuration leaves out the cluster's libraries", diags[0].Summary)
	assert.Contains(t, diags[0].Detail, `{"pypi":{"package":"requests"}}`)
}

func TestGenerateResourceWarnsAboutInputOnlyFields(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockDatabaseAPI().EXPECT().GetDatabaseCatalogByName(mock.Anything, "cat").Return(&database.DatabaseCatalog{
		Name:                 "cat",
		DatabaseInstanceName: "instance",
		DatabaseName:         "db",
	}, nil)

	_, err := generateResource(ctx, b, "database_catalogs", config.SupportedResources()["database_catalogs"], resourceOptions{id: "cat", configDir: "resources"})
	require.NoError(t, err)

	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 2)
	assert.Equal(t, "Generated configuration leaves out fields the workspace does not return", diags[0].Summary)
	assert.Contains(t, diags[0].Detail, "resources/cat.database_catalog.yml does not set them:\n  create_database_if_not_exists\n")
}

func TestGenerateResourceDerivesKeyFromIDWithoutName(t *testing.T) {
	ctx, b, m := testBundle(t)
	m.GetMockPostgresAPI().EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/p/branches/dev"}).Return(&postgres.Branch{
		Name:     "projects/p/branches/dev",
		BranchId: "dev",
		Parent:   "projects/p",
	}, nil)

	key, err := generateResource(ctx, b, "postgres_branches", config.SupportedResources()["postgres_branches"], resourceOptions{id: "projects/p/branches/dev", configDir: "resources"})
	require.NoError(t, err)
	assert.Equal(t, "projects_p_branches_dev", key)
	assert.FileExists(t, filepath.Join(b.BundleRootPath, "resources", "projects_p_branches_dev.postgres_branch.yml"))
}

func TestGenerateResourceRejectsStateThatDoesNotMapOntoConfig(t *testing.T) {
	ctx, b, m := testBundle(t)
	// Secret scope state uses "scope" where the bundle resource uses "name".
	m.GetMockSecretsAPI().EXPECT().ListScopesAll(mock.Anything).Return([]workspace.SecretScope{
		{Name: "my_scope", BackendType: workspace.ScopeBackendTypeDatabricks},
	}, nil)

	_, err := generateResource(ctx, b, "secret_scopes", config.SupportedResources()["secret_scopes"], resourceOptions{id: "my_scope", configDir: "resources"})
	assert.ErrorContains(t, err, "generating secret_scopes is not supported yet")
	assert.NoFileExists(t, filepath.Join(b.BundleRootPath, "resources", "my_scope.secret_scope.yml"))
}

func TestNewGenerateCommandsCoversEveryResourceType(t *testing.T) {
	names := make(map[string]*cobra.Command)
	for _, cmd := range NewGenerateCommands() {
		names[cmd.Name()] = cmd
	}

	// Registered generators keep their own flag and accept --existing-id as an alias.
	assert.Contains(t, names["job"].Flags().FlagUsages(), "existing-job-id")
	assert.NotContains(t, names["job"].Flags().FlagUsages(), "--existing-id")
	assert.Equal(t, "existing-job-id", names["job"].Flags().Lookup("existing-id").Name)
	assert.Equal(t, "existing-app-name", names["app"].Flags().Lookup("existing-id").Name)
	// Generic ones take --existing-id.
	assert.Contains(t, names["catalog"].Flags().FlagUsages(), "existing-id")
	assert.Contains(t, names, "external-location")

	// Every command answers to its resource group as well.
	assert.Equal(t, []string{"catalogs"}, names["catalog"].Aliases)
	assert.Equal(t, []string{"jobs"}, names["job"].Aliases)
	assert.True(t, names["external-location"].HasAlias("external_locations"))

	assert.NotContains(t, names, "job-run")
	for _, name := range []string{"genie-agent", "secret", "secret-scope", "vector-search-index"} {
		assert.NotContains(t, names, name)
	}
	for name := range names {
		assert.NotContains(t, name, ".")
	}
}

func TestAliasFlagParsesAliasAsTarget(t *testing.T) {
	cmd := NewGenerateJobCommand()
	aliasFlag(cmd, "existing-id", "existing-job-id")
	require.NoError(t, cmd.Flags().Parse([]string{"--existing-id", "123"}))

	id, err := cmd.Flags().GetInt64("existing-job-id")
	require.NoError(t, err)
	assert.Equal(t, int64(123), id)
}

func TestResourceCommandFlagsAndHelp(t *testing.T) {
	cmd := newResourceCommand("external_locations", config.SupportedResources()["external_locations"])
	assert.Equal(t, "external-location", cmd.Use)
	assert.Equal(t, "Generate bundle configuration for an external location", cmd.Short)
	assert.Contains(t, cmd.Long, "generate external-location --existing-id ID --key my_external_location")
	assert.True(t, cmd.Flags().Lookup("bind").Hidden)

	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(nil)
	err := cmd.Execute()
	assert.ErrorContains(t, err, `required flag(s) "existing-id" not set`)
}

func TestArticle(t *testing.T) {
	assert.Equal(t, "an", article("experiment"))
	assert.Equal(t, "a", article("catalog"))
}
