package rules

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Without an instance pool, the driver pool is cleared: the driver uses a pool only with the workers.
func TestInstancePoolFixupsWithoutPoolClearsDriverPool(t *testing.T) {
	c := &compute.ClusterSpec{DriverInstancePoolId: "driver-pool", NodeTypeId: "i3.xlarge"}
	rewriteInstancePool(c)
	assert.Empty(t, c.DriverInstancePoolId)
	assert.Equal(t, "i3.xlarge", c.NodeTypeId)
}

// With a pool, the Azure and GCP attributes are reset to what the pool allows. Acceptance tests
// cover the AWS attributes and the node types only.
func TestInstancePoolFixupsResetsAzureAndGcpAttributes(t *testing.T) {
	c := &compute.ClusterSpec{
		InstancePoolId:    "pool",
		EnableElasticDisk: true,
		AzureAttributes:   &compute.AzureAttributes{Availability: compute.AzureAvailabilityOnDemandAzure},
		GcpAttributes:     &compute.GcpAttributes{GoogleServiceAccount: "sa", ZoneId: "us-central1-a"},
	}
	rewriteInstancePool(c)
	assert.Equal(t, &compute.AzureAttributes{}, c.AzureAttributes)
	assert.Equal(t, &compute.GcpAttributes{GoogleServiceAccount: "sa"}, c.GcpAttributes)
	assert.False(t, c.EnableElasticDisk)
}

// A job cluster without autoscale sets num_workers, also to 0; with autoscale, an unwritten 0 stays
// unset.
func TestJobClusterNumWorkers(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		numWorkers                    int
		hasAutoscale, written, expect bool
	}{
		{name: "unset", expect: true},
		{name: "autoscale", hasAutoscale: true, expect: false},
		{name: "autoscale and written 0", hasAutoscale: true, written: true, expect: true},
		{name: "explicit workers", numWorkers: 2, hasAutoscale: true, expect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, present := setJobClusterNumWorkers(tc.numWorkers, tc.hasAutoscale, tc.written)
			assert.Equal(t, tc.numWorkers, n)
			assert.Equal(t, tc.expect, present)
		})
	}
}

// A task block of a git_source job gets source GIT unless its source is set, or the user wrote one:
// an empty one too. A job without git_source leaves it as it is.
func TestGitTaskSource(t *testing.T) {
	for _, tc := range []struct {
		name         string
		source       jobs.Source
		written      bool
		hasGitSource bool
		expect       jobs.Source
	}{
		{name: "unset", hasGitSource: true, expect: jobs.SourceGit},
		{name: "written empty", written: true, hasGitSource: true, expect: ""},
		{name: "set", source: jobs.SourceWorkspace, hasGitSource: true, expect: jobs.SourceWorkspace},
		{name: "no git_source", expect: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expect, gitTaskSource(tc.source, tc.written, tc.hasGitSource))
		})
	}
}

// The field flags a served model sets are kept for the entity, so that a false value is still sent.
func TestServedModelToServedEntityKeepsForceSendFields(t *testing.T) {
	entity := servedModelToServedEntity(serving.ServedModelInput{
		ModelName:       "m",
		ModelVersion:    "1",
		ForceSendFields: []string{"ScaleToZeroEnabled"},
	})
	assert.Equal(t, []string{"ScaleToZeroEnabled"}, entity.ForceSendFields)
}

// An endpoint that sets both served_models and served_entities is left as written: the check
// reports the error.
func TestServedModelsToEntitiesLeavesBothSetUnchanged(t *testing.T) {
	value := &serving.EndpointCoreConfigInput{
		ServedModels:   []serving.ServedModelInput{{ModelName: "m"}},
		ServedEntities: []serving.ServedEntityInput{{EntityName: "e"}},
	}
	rewriteServedModelsToEntities(value)
	assert.Len(t, value.ServedModels, 1)
	assert.Len(t, value.ServedEntities, 1)
}

// A cluster override replaces the compute of the tasks that have some, the inner task of a
// for-each task, and leaves a pipeline task (it has no compute) as it is. DATABRICKS_CLUSTER_ID
// outside development turns the override off; in development it wins over --cluster-id.
func TestOverrideTaskCompute(t *testing.T) {
	tasks := []jobs.Task{
		{NewCluster: &compute.ClusterSpec{}},
		{ExistingClusterId: "cluster2"},
		{EnvironmentKey: "env"},
		{JobClusterKey: "key"},
		{PipelineTask: &jobs.PipelineTask{}},
		{ForEachTask: &jobs.ForEachTask{Task: jobs.Task{JobClusterKey: "key"}}},
	}
	for i := range tasks {
		rewriteTaskCompute(&tasks[i], "new")
	}
	for i := range 4 {
		assert.Equal(t, jobs.Task{ExistingClusterId: "new"}, tasks[i])
	}
	assert.Equal(t, jobs.Task{PipelineTask: &jobs.PipelineTask{}}, tasks[4])
	assert.Equal(t, jobs.Task{ExistingClusterId: "new"}, tasks[5].ForEachTask.Task)

	assert.Empty(t, clusterOverride(t.Context(), "new", "from-env", config.Production))
	assert.Equal(t, "from-env", clusterOverride(cmdio.MockDiscard(t.Context()), "new", "from-env", config.Development))
}

// A policy document written as inline YAML becomes JSON; a string stays as it is, and another kind
// of value is an error.
func TestRewritePolicyDocument(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   any
		want    any
		wantErr string
	}{
		{name: "inline map", value: map[string]any{"spark_version": map[string]any{"type": "fixed", "value": "13.3.x"}}, want: `{"spark_version":{"type":"fixed","value":"13.3.x"}}`},
		// A number stays a JSON number (30, not "30").
		{name: "inline map with a number", value: map[string]any{"autotermination_minutes": map[string]any{"type": "fixed", "value": 30}}, want: `{"autotermination_minutes":{"type":"fixed","value":30}}`},
		{name: "string", value: `{"spark_version":{"type":"fixed"}}`, want: `{"spark_version":{"type":"fixed"}}`},
		{name: "sequence", value: []any{"a", "b"}, wantErr: "definition must be a string or map, got sequence"},
		{name: "bool", value: true, wantErr: "definition must be a string or map, got bool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, diags := rewritePolicyDocument(tc.value, "definition", structpath.MustParsePath("resources.cluster_policies.pol.definition"))
			if tc.wantErr != "" {
				require.Len(t, diags, 1)
				assert.Equal(t, tc.wantErr, diags[0].Summary)
				return
			}
			require.Empty(t, diags)
			assert.Equal(t, tc.want, got)
		})
	}
}

// A glob library is one library per match, in the order of the libraries, with the source of each.
// A path with no match, a remote path and an empty library are kept as they are.
func TestPipelineLibraryGlobs(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"src/a.py", "src/b.py"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, f), nil, 0o644))
	}
	libs := []pipelines.PipelineLibrary{
		{File: &pipelines.FileLibrary{Path: "src/*.py"}},
		{Notebook: &pipelines.NotebookLibrary{Path: "src/none/*.py"}},
		{File: &pipelines.FileLibrary{Path: "/Workspace/x/*.py"}},
		{},
	}
	expanded, sources, diags := rewritePipelineLibraryGlobs(t.Context(), root, nil, libs)
	require.Empty(t, diags)
	assert.Equal(t, [][]int{{0}, {0}, {1}, {2}, {3}}, sources)
	var paths []string
	for _, l := range expanded {
		switch {
		case l.File != nil:
			paths = append(paths, l.File.Path)
		case l.Notebook != nil:
			paths = append(paths, l.Notebook.Path)
		default:
			paths = append(paths, "")
		}
	}
	assert.Equal(t, []string{"src/a.py", "src/b.py", "src/none/*.py", "/Workspace/x/*.py", ""}, paths)
}

// A "**" in a local path warns, whether or not it matches anything.
func TestPipelineLibraryDoubleStarWarns(t *testing.T) {
	libs := []pipelines.PipelineLibrary{{File: &pipelines.FileLibrary{Path: "src/**/*.py"}}}
	_, sources, diags := rewritePipelineLibraryGlobs(t.Context(), t.TempDir(), structpath.NewPath(nil, "resources", "pipelines", "p", "libraries"), libs)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Equal(t, "resources.pipelines.p.libraries[0].file.path", diags[0].Paths[0].String())
	assert.Equal(t, [][]int{{0}}, sources)
}

func materializedFeature(featureName, store string) ml.MaterializedFeature {
	member := ml.MaterializedFeature{
		FeatureName:         featureName,
		CronScheduleTrigger: &ml.CronSchedule{Mode: ml.CronScheduleModeDerived},
	}
	if store == "" {
		member.OfflineStoreConfig = &ml.OfflineStoreConfig{CatalogName: "main", SchemaName: "myschema", TableNamePrefix: "feat_off"}
	} else {
		member.OnlineStoreConfig = &ml.OnlineStoreConfig{OnlineStoreName: store, CatalogName: "main", SchemaName: "myschema", TableNamePrefix: "feat"}
	}
	return member
}

// Members that differ only in their case are the same member, and the error names the features in
// the order of their names.
func TestMaterializedFeatureMembersNamesFeaturesOnceAndSorted(t *testing.T) {
	diags := checkMaterializedFeatureMembers([]ml.MaterializedFeature{
		materializedFeature("main.myschema.other", "store"),
		materializedFeature("main.myschema.other", "store"),
		materializedFeature("main.MySchema.Feat", ""),
		materializedFeature("main.myschema.feat", ""),
		materializedFeature("main.myschema.feat", ""),
	}, "set1")

	require.Len(t, diags, 1)
	assert.Equal(t, "Features 'main.MySchema.Feat', 'main.myschema.feat', 'main.myschema.other' in materialization set 'set1' each declares more than one materialized feature with the following same fields: feature name, online store name, trigger is streaming mode, which is not allowed.", diags[0].Summary)
	var paths []string
	for _, p := range diags[0].Paths {
		paths = append(paths, p.String())
	}
	assert.Equal(t, []string{
		"resources.materialization_sets.set1.materialized_features[0]",
		"resources.materialization_sets.set1.materialized_features[1]",
		"resources.materialization_sets.set1.materialized_features[2]",
		"resources.materialization_sets.set1.materialized_features[3]",
		"resources.materialization_sets.set1.materialized_features[4]",
	}, paths)
}

func TestMaterializedFeatureMembersAcceptsDistinctMembers(t *testing.T) {
	assert.Empty(t, checkMaterializedFeatureMembers([]ml.MaterializedFeature{
		materializedFeature("main.myschema.feat", ""),
		materializedFeature("main.myschema.feat", "store"),
		materializedFeature("main.myschema.feat", "other-store"),
	}, "set1"))
}

// A Python wheel task with local libraries on a job cluster older than DBR 13.1 is an error, and the
// error for the job says which cluster it is. A serverless job cluster has no Spark version to check.
func TestPythonWheelDBRJobClusters(t *testing.T) {
	wheel := []compute.Library{{Whl: "./dist/test.whl"}}
	jobsByKey := map[string]*resources.Job{
		"old": {JobSettings: jobs.JobSettings{
			JobClusters: []jobs.JobCluster{{JobClusterKey: "cluster1", NewCluster: &compute.ClusterSpec{SparkVersion: "12.2.x-scala2.12"}}},
			Tasks:       []jobs.Task{{TaskKey: "key1", PythonWheelTask: &jobs.PythonWheelTask{}, JobClusterKey: "cluster1", Libraries: wheel}},
		}},
		"serverless": {JobSettings: jobs.JobSettings{
			JobClusters: []jobs.JobCluster{{JobClusterKey: "shared", ServerlessCompute: &jobs.JobClusterServerlessCompute{}}},
			Tasks:       []jobs.Task{{TaskKey: "wheel", PythonWheelTask: &jobs.PythonWheelTask{}, JobClusterKey: "shared", EnvironmentKey: "env", Libraries: nil}},
			Environments: []jobs.JobEnvironment{{EnvironmentKey: "env", Spec: &compute.Environment{
				EnvironmentVersion: "4",
				Dependencies:       []string{"./dist/test.whl"},
			}}},
		}},
	}
	diags := checkPythonWheelDBR(t.Context(), jobsByKey, nil, false, noSparkVersions(t))
	require.Len(t, diags, 2)
	assert.Equal(t, "job cluster cluster1 uses incompatible DBR version 12.2.x-scala2.12", diags[0].Summary)
	assert.Equal(t, "Python wheel tasks require compute with DBR 13.3+ to include local libraries. Please change your cluster configuration or use the experimental 'python_wheel_wrapper' setting. See https://docs.databricks.com/dev-tools/bundles/python-wheel.html for more information.", diags[1].Summary)
}

// An existing cluster is read through the getter; a reference to a cluster of the bundle is read from
// its definition, and the getter is not called for it.
func TestPythonWheelDBRExistingClusters(t *testing.T) {
	wheel := []compute.Library{{Whl: "./dist/test.whl"}}
	jobsByKey := map[string]*resources.Job{
		"job": {JobSettings: jobs.JobSettings{Tasks: []jobs.Task{
			{TaskKey: "by_id", PythonWheelTask: &jobs.PythonWheelTask{}, ExistingClusterId: "test-key-1", Libraries: wheel},
			{TaskKey: "by_ref", PythonWheelTask: &jobs.PythonWheelTask{}, ExistingClusterId: "${resources.clusters.bundle_cluster.id}", Libraries: wheel},
		}}},
	}
	clusters := map[string]*resources.Cluster{
		"bundle_cluster": {ClusterSpec: compute.ClusterSpec{SparkVersion: "12.2.x-scala2.12"}},
	}
	getter := func() (map[string]string, error) {
		return map[string]string{"test-key-1": "13.2.x-scala2.12"}, nil
	}
	diags := checkPythonWheelDBR(t.Context(), jobsByKey, clusters, false, getter)
	require.Len(t, diags, 2)
	assert.Equal(t, "task by_ref uses cluster with incompatible DBR version 12.2.x-scala2.12", diags[0].Summary)
}

// The wrapper installs local libraries on any compute: no cluster is read.
func TestPythonWheelDBRWithWrapperReadsNoCluster(t *testing.T) {
	jobsByKey := map[string]*resources.Job{
		"job": {JobSettings: jobs.JobSettings{Tasks: []jobs.Task{{
			TaskKey: "key1", PythonWheelTask: &jobs.PythonWheelTask{}, ExistingClusterId: "test-key-1",
			Libraries: []compute.Library{{Whl: "./dist/test.whl"}},
		}}}},
	}
	assert.Empty(t, checkPythonWheelDBR(t.Context(), jobsByKey, nil, true, noSparkVersions(t)))
}

// A task that needs no existing cluster does not read one: the getter is only called when it is.
func TestPythonWheelDBRReadsNoClusterForNewCluster(t *testing.T) {
	jobsByKey := map[string]*resources.Job{
		"job": {JobSettings: jobs.JobSettings{Tasks: []jobs.Task{{
			TaskKey: "key1", PythonWheelTask: &jobs.PythonWheelTask{},
			NewCluster: &compute.ClusterSpec{SparkVersion: "13.3.x-scala2.12"},
			Libraries:  []compute.Library{{Whl: "./dist/test.whl"}},
		}}}},
	}
	assert.Empty(t, checkPythonWheelDBR(t.Context(), jobsByKey, nil, false, noSparkVersions(t)))
}

// noSparkVersions is the getter of a rule that must not read a cluster.
func noSparkVersions(t *testing.T) func() (map[string]string, error) {
	return func() (map[string]string, error) {
		t.Error("a cluster was read")
		return nil, nil
	}
}

func TestWheelWrapperSourceLinked(t *testing.T) {
	assert.Len(t, checkWheelWrapperSourceLinked(true, true), 1)
	assert.Empty(t, checkWheelWrapperSourceLinked(true, false))
	assert.Empty(t, checkWheelWrapperSourceLinked(false, true))
}

func TestLowerThanExpectedVersion(t *testing.T) {
	testCases := map[string]bool{
		"13.1.x-scala2.12":                false,
		"13.2.x-scala2.12":                false,
		"13.3.x-scala2.12":                false,
		"14.0.x-scala2.12":                false,
		"14.1.x-scala2.12":                false,
		"13.x-snapshot-scala-2.12":        false,
		"13.x-rc-scala-2.12":              false,
		"client.1.10-scala2.12":           false,
		"latest-stable-gpu-scala2.11":     false,
		"1.":                              false,
		"10.4.x-aarch64-photon-scala2.12": true,
		"10.4.x-scala2.12":                true,
		"13.0.x-scala2.12":                true,
		"5.0.x-rc-gpu-ml-scala2.11":       true,
	}
	for k, v := range testCases {
		assert.Equal(t, v, lowerThanExpectedVersion(k), k)
	}
}

// Several resources that define one UC name are warned about, once per name, in the order of the names.
func TestDuplicateUCNames(t *testing.T) {
	diags := checkDuplicateUCNames(
		map[string]*resources.Catalog{
			"cat_b": {CreateCatalog: catalog.CreateCatalog{Name: "cat"}},
			"cat_a": {CreateCatalog: catalog.CreateCatalog{Name: "cat"}},
		},
		map[string]*resources.Schema{
			"schema_b": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "s"}},
			"schema_a": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "s"}},
		},
		map[string]*resources.Volume{
			"vol_b": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "x", Name: "v"}},
			"vol_a": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "x", Name: "v"}},
		},
	)
	require.Len(t, diags, 3)
	assert.Equal(t, "catalog cat is defined by several resources: resources.catalogs.cat_a, resources.catalogs.cat_b", diags[0].Summary)
	assert.Equal(t, "schema main.s is defined by several resources: resources.schemas.schema_a, resources.schemas.schema_b", diags[1].Summary)
	assert.Equal(t, "volume main.x.v is defined by several resources: resources.volumes.vol_a, resources.volumes.vol_b", diags[2].Summary)
}

// A schema whose catalog is a captured reference is compared by the name the reference stands for: a
// schema from YAML and one from Python with the same names are the same schema.
func TestDuplicateUCNamesComparesCapturedNames(t *testing.T) {
	diags := checkDuplicateUCNames(
		map[string]*resources.Catalog{
			"c": {CreateCatalog: catalog.CreateCatalog{Name: "main"}},
		},
		map[string]*resources.Schema{
			"schema_a": {CreateSchema: catalog.CreateSchema{CatalogName: "${resources.catalogs.c.name}", Name: "s"}},
			"schema_b": {CreateSchema: catalog.CreateSchema{CatalogName: "main", Name: "s"}},
		},
		map[string]*resources.Volume{
			"vol_a": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "${resources.catalogs.c.name}", SchemaName: "${resources.schemas.schema_a.name}", Name: "v"}},
			"vol_b": {CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "s", Name: "v"}},
		},
	)
	require.Len(t, diags, 2)
	assert.Equal(t, "schema main.s is defined by several resources: resources.schemas.schema_a, resources.schemas.schema_b", diags[0].Summary)
	assert.Equal(t, "volume main.s.v is defined by several resources: resources.volumes.vol_a, resources.volumes.vol_b", diags[1].Summary)
}

// The content of file_path is the serialized dashboard unless the bundle sets it. A later pass, after
// Python, keeps the content an earlier pass loaded, and an edit of it; a set field or a changed
// file_path is an error.
func TestSetSerializedDashboard(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.lvdash.json"), []byte(`{"pages": 1}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.lvdash.json"), []byte(`{"pages": 2}`), 0o600))
	path := structpath.NewPath(nil, "resources", "dashboards", "my_dashboard", "serialized_dashboard")
	const resource = "resources.dashboards.my_dashboard"

	tests := []struct {
		name     string
		value    any
		filePath string
		loaded   map[string]string
		want     any
		// wantLoaded is the record after the rule; nil when it is not changed.
		wantLoaded map[string]string
		wantErr    string
	}{
		{
			name:       "file_path reads the file and is recorded",
			filePath:   "a.lvdash.json",
			want:       `{"pages": 1}`,
			wantLoaded: map[string]string{resource: "a.lvdash.json"},
		},
		{
			name:       "cleared content is loaded again",
			filePath:   "a.lvdash.json",
			loaded:     map[string]string{resource: "a.lvdash.json"},
			want:       `{"pages": 1}`,
			wantLoaded: map[string]string{resource: "a.lvdash.json"},
		},
		{
			name:       "another file is loaded when the content is cleared",
			filePath:   "b.lvdash.json",
			loaded:     map[string]string{resource: "a.lvdash.json"},
			want:       `{"pages": 2}`,
			wantLoaded: map[string]string{resource: "b.lvdash.json"},
		},
		{
			name:     "neither file_path nor the field passes through",
			want:     nil,
			wantErr:  "",
			value:    nil,
			filePath: "",
		},
		{
			name:  "inline map is marshaled to a JSON string",
			value: map[string]any{"pages": 1},
			want:  `{"pages":1}`,
		},
		{
			name:  "inline string is left unchanged",
			value: `{"pages":1}`,
			want:  `{"pages":1}`,
		},
		{
			name:    "non-structured value is rejected",
			value:   true,
			want:    true,
			wantErr: "serialized_dashboard must be a string or map, got bool",
		},
		{
			name:    "inline sequence is rejected",
			value:   []any{map[string]any{"version": 1}},
			want:    []any{map[string]any{"version": 1}},
			wantErr: "serialized_dashboard must be a string or map, got sequence",
		},
		{
			name:     "both file_path and the field set by the user is rejected",
			value:    map[string]any{"pages": 1},
			filePath: "a.lvdash.json",
			want:     map[string]any{"pages": 1},
			wantErr:  "both file_path and serialized_dashboard are set; specify only one",
		},
		{
			name:     "content loaded from file_path is kept after Python",
			value:    `{"pages": 1}`,
			filePath: "a.lvdash.json",
			loaded:   map[string]string{resource: "a.lvdash.json"},
			want:     `{"pages": 1}`,
		},
		{
			name:     "edited content is kept after Python",
			value:    `{"edited": true}`,
			filePath: "a.lvdash.json",
			loaded:   map[string]string{resource: "a.lvdash.json"},
			want:     `{"edited": true}`,
		},
		{
			name:     "map set by Python is marshaled to a string",
			value:    map[string]any{"edited": true},
			filePath: "a.lvdash.json",
			loaded:   map[string]string{resource: "a.lvdash.json"},
			want:     `{"edited":true}`,
		},
		{
			name:     "sequence set by Python is rejected",
			value:    []any{1},
			filePath: "a.lvdash.json",
			loaded:   map[string]string{resource: "a.lvdash.json"},
			want:     []any{1},
			wantErr:  "serialized_dashboard must be a string or map, got sequence",
		},
		{
			name:     "another file with the old content is rejected",
			value:    `{"pages": 1}`,
			filePath: "b.lvdash.json",
			loaded:   map[string]string{resource: "a.lvdash.json"},
			want:     `{"pages": 1}`,
			wantErr:  "file_path changed from a.lvdash.json to b.lvdash.json after the content was loaded; to load the new file, also unset serialized_dashboard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loaded := maps.Clone(tt.loaded)
			readFile := func() (string, error) {
				contents, err := os.ReadFile(filepath.Join(dir, tt.filePath))
				return string(contents), err
			}
			got, diags := setSerializedDashboard(tt.value, tt.value != nil, tt.filePath, &loaded, path, readFile)
			if tt.wantErr != "" {
				require.NotEmpty(t, diags)
				assert.Equal(t, tt.wantErr, diags[0].Summary)
				want := path.String()
				if strings.HasPrefix(tt.wantErr, "file_path changed") {
					want = "resources.dashboards.my_dashboard.file_path"
				}
				assert.Equal(t, want, diags[0].Paths[0].String())
				return
			}
			require.Empty(t, diags)
			assert.Equal(t, tt.want, got)
			if tt.wantLoaded != nil {
				assert.Equal(t, tt.wantLoaded, loaded)
			}
		})
	}
}

func TestReadDashboardFileErrorNamesFilePath(t *testing.T) {
	_, err := readDashboardFile(vfs.MustNew(t.TempDir()), "does_not_exist.json")
	assert.ErrorContains(t, err, "failed to read serialized dashboard from file_path does_not_exist.json")
}

// The serialized space is read from file_path in the same way, and named after its own field.
func TestSetSerializedSpace(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "space.geniespace.json"), []byte(`{"version": 1}`), 0o600))
	path := structpath.NewPath(nil, "resources", "genie_spaces", "my_space", "serialized_space")
	var loaded map[string]string

	got, diags := setSerializedSpace(nil, false, "space.geniespace.json", &loaded, path, func() (string, error) {
		contents, err := os.ReadFile(filepath.Join(dir, "space.geniespace.json"))
		return string(contents), err
	})
	require.Empty(t, diags)
	assert.Equal(t, `{"version": 1}`, got)
	assert.Equal(t, map[string]string{"resources.genie_spaces.my_space": "space.geniespace.json"}, loaded)

	_, diags = setSerializedSpace(map[string]any{"version": 1}, true, "space.geniespace.json", &map[string]string{}, path, nil)
	require.Len(t, diags, 1)
	assert.Equal(t, "both file_path and serialized_space are set; specify only one", diags[0].Summary)
}

// A parent path that is not set is the resource path, which is not prefixed again; a written empty
// one is the workspace root, and a relative one is under /Workspace.
func TestParentPath(t *testing.T) {
	const resourcePath = "/Workspace/Users/someone@example.com/.bundle/x/dev"
	_, present := setParentPath("", false)
	assert.False(t, present)
	parentPath, present := defaultParentPath(resourcePath, false)
	assert.Equal(t, resourcePath, parentPath)
	assert.True(t, present)
	parentPath, _ = setParentPath("", true)
	assert.Equal(t, "/Workspace", parentPath)
	parentPath, _ = setParentPath("folder", false)
	assert.Equal(t, "/Workspace/folder", parentPath)
	_, present = defaultParentPath(resourcePath, true)
	assert.False(t, present)
}

// The clients of a workload type default to notebooks and jobs only where the configuration writes
// the clients: a workload type with none is left as it is, and a client written is kept.
func TestWorkloadClientsDefaultOnlyWhenWritten(t *testing.T) {
	_, present := defaultClusterNotebooks(false, false)
	assert.False(t, present)
	notebooks, present := defaultClusterNotebooks(false, true)
	assert.True(t, notebooks)
	assert.True(t, present)
	jobs, present := defaultClusterJobs(true, true)
	assert.False(t, jobs)
	assert.True(t, present)
}
