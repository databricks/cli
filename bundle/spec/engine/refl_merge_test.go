package engine

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
)

// bundleDirs are the folders under the acceptance tests and the test bundles that hold a bundle
// root file.
func bundleDirs(t *testing.T) []string {
	var dirs []string
	for _, top := range []string{"../../../acceptance", "../testdata"} {
		err := filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && slices.Contains(rootFileNames, d.Name()) {
				dirs = append(dirs, filepath.Dir(p))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return slices.Compact(dirs)
}

// genMerges and typedMerges are the two merges under comparison: the generated functions, and the
// one merge that reads the decoder's tables.
type merges struct {
	root     func(mm *Meta, dst *config.Root, dm *RootMeta, src *config.Root, sm *RootMeta)
	section  func(mm *Meta, name string, dst *config.Root, dm *RootMeta, t *config.Target, tm *TargetMeta)
	artifact func(mm *Meta, dst *config.Artifact, dm *ArtifactMeta, src *config.Artifact, sm *ArtifactMeta)
	job      func(mm *Meta, j *resources.Job, m *JobMeta)
}

var genMerges = merges{
	root: mergeRoot,
	section: func(mm *Meta, name string, dst *config.Root, dm *RootMeta, t *config.Target, tm *TargetMeta) {
		switch name {
		case "bundle":
			mergeBundle(mm, &dst.Bundle, dm.BundleMeta, t.Bundle, tm.BundleMeta)
		case "workspace":
			mergeWorkspace(mm, &dst.Workspace, dm.WorkspaceMeta, t.Workspace, tm.WorkspaceMeta)
		case "resources":
			mergeResources(mm, &dst.Resources, dm.ResourcesMeta, t.Resources, tm.ResourcesMeta)
		case "sync":
			mergeSync(mm, &dst.Sync, dm.SyncMeta, t.Sync, tm.SyncMeta)
		case "presets":
			mergePresets(mm, &dst.Presets, dm.PresetsMeta, &t.Presets, tm.PresetsMeta)
		}
	},
	artifact: mergeArtifact,
	job: func(mm *Meta, j *resources.Job, m *JobMeta) {
		j.JobClusters, m.JobClustersMeta = genByKey(mm, j.JobClusters, m.JobClustersMeta, jobClusterKey, mergeJobCluster)
		j.Tasks, m.TasksMeta = genByKey(mm, j.Tasks, m.TasksMeta, taskKey, mergeTask)
		j.Parameters, m.ParametersMeta = genByKey(mm, j.Parameters, m.ParametersMeta, parameterKey, mergeJobParameterDefinition)
	},
}

var typedMerges = merges{
	root: func(mm *Meta, dst *config.Root, dm *RootMeta, src *config.Root, sm *RootMeta) {
		mergeTyped(mm, dst, dm, src, sm)
	},
	section: func(mm *Meta, name string, dst *config.Root, dm *RootMeta, t *config.Target, tm *TargetMeta) {
		switch name {
		case "bundle":
			mergeTyped(mm, &dst.Bundle, dm.BundleMeta, t.Bundle, tm.BundleMeta)
		case "workspace":
			mergeTyped(mm, &dst.Workspace, dm.WorkspaceMeta, t.Workspace, tm.WorkspaceMeta)
		case "resources":
			mergeTyped(mm, &dst.Resources, dm.ResourcesMeta, t.Resources, tm.ResourcesMeta)
		case "sync":
			mergeTyped(mm, &dst.Sync, dm.SyncMeta, t.Sync, tm.SyncMeta)
		case "presets":
			mergeTyped(mm, &dst.Presets, dm.PresetsMeta, &t.Presets, tm.PresetsMeta)
		}
	},
	artifact: func(mm *Meta, dst *config.Artifact, dm *ArtifactMeta, src *config.Artifact, sm *ArtifactMeta) {
		mergeTyped(mm, dst, dm, src, sm)
	},
	job: func(mm *Meta, j *resources.Job, m *JobMeta) {
		j.JobClusters, m.JobClustersMeta = mergeByKey(mm, j.JobClusters, m.JobClustersMeta, jobClusterKey)
		j.Tasks, m.TasksMeta = mergeByKey(mm, j.Tasks, m.TasksMeta, taskKey)
		j.Parameters, m.ParametersMeta = mergeByKey(mm, j.Parameters, m.ParametersMeta, parameterKey)
	},
}

// mergedWith loads the files of a bundle as the loader does, with the merges of m, then merges every
// target into the tree, one after the other: its sections, its artifacts, and the keyed lists of the
// jobs. The tree after all targets is no bundle, but every merge the engine makes has run on it.
func mergedWith(t *testing.T, dir string, m merges) (*config.Root, *Meta, bool) {
	rootPath, err := findRoot(dir)
	if err != nil {
		return nil, nil, false
	}
	meta := &Meta{Files: []string{""}, Refs: []string{""}, Root: &RootMeta{}}
	cfg := &config.Root{}
	var patterns []string
	{
		s, err := readStream(rootPath)
		if err != nil {
			return nil, nil, false
		}
		c, cm, _ := decodeStream(meta, rootPath, s)
		patterns = c.Include
		m.root(meta, cfg, meta.Root, c, cm)
	}
	for _, f := range includeFiles(dir, patterns) {
		s, err := readStream(f)
		if err != nil {
			return nil, nil, false
		}
		c, cm, _ := decodeStream(meta, f, s)
		m.root(meta, cfg, meta.Root, c, cm)
	}
	root := meta.Root
	for _, name := range slices.Sorted(mapKeys(cfg.Targets)) {
		tg, tm := cfg.Targets[name], root.TargetsMeta[name]
		if tg == nil || tm == nil {
			continue
		}
		if tg.Bundle != nil && tm.BundleMeta != nil {
			if root.BundleMeta == nil {
				root.BundleMeta = &BundleMeta{}
			}
			m.section(meta, "bundle", cfg, root, tg, tm)
		}
		if tg.Workspace != nil && tm.WorkspaceMeta != nil {
			if root.WorkspaceMeta == nil {
				root.WorkspaceMeta = &WorkspaceMeta{}
			}
			m.section(meta, "workspace", cfg, root, tg, tm)
		}
		if tg.Resources != nil && tm.ResourcesMeta != nil {
			if root.ResourcesMeta == nil {
				root.ResourcesMeta = &ResourcesMeta{}
			}
			m.section(meta, "resources", cfg, root, tg, tm)
		}
		if tg.Sync != nil && tm.SyncMeta != nil {
			if root.SyncMeta == nil {
				root.SyncMeta = &SyncMeta{}
			}
			m.section(meta, "sync", cfg, root, tg, tm)
		}
		if tm.PresetsMeta != nil {
			if root.PresetsMeta == nil {
				root.PresetsMeta = &PresetsMeta{}
			}
			m.section(meta, "presets", cfg, root, tg, tm)
		}
		for _, k := range slices.Sorted(mapKeys(tg.Artifacts)) {
			a, am := tg.Artifacts[k], tm.ArtifactsMeta[k]
			if a == nil || am == nil || cfg.Artifacts[k] == nil || root.ArtifactsMeta[k] == nil {
				continue
			}
			m.artifact(meta, cfg.Artifacts[k], root.ArtifactsMeta[k], a, am)
		}
	}
	if rm := root.ResourcesMeta; rm != nil {
		for _, k := range slices.Sorted(mapKeys(cfg.Resources.Jobs)) {
			if j, jm := cfg.Resources.Jobs[k], rm.JobsMeta[k]; j != nil && jm != nil && len(j.Tasks) == len(jm.TasksMeta) && len(j.JobClusters) == len(jm.JobClustersMeta) && len(j.Parameters) == len(jm.ParametersMeta) {
				// every element under one key, so the lists fold into one element each
				for i := range j.Tasks {
					j.Tasks[i].TaskKey = "k"
				}
				for i := range j.JobClusters {
					j.JobClusters[i].JobClusterKey = "k"
				}
				for i := range j.Parameters {
					j.Parameters[i].Name = "k"
				}
				m.job(meta, j, jm)
			}
		}
	}
	return cfg, meta, true
}

// genByKey is mergeByKey with a generated merge function.
func genByKey[E, M any](mm *Meta, list []E, metas []M, key func(*E) string, merge func(mm *Meta, dst *E, dm *M, src *E, sm *M)) ([]E, []M) {
	n := 0
	for i := range list {
		first := -1
		for q := range n {
			if key(&list[q]) == key(&list[i]) {
				first = q
				break
			}
		}
		if first >= 0 {
			merge(mm, &list[first], &metas[first], &list[i], &metas[i])
			continue
		}
		list[n], metas[n] = list[i], metas[i]
		n++
	}
	clear(list[n:])
	clear(metas[n:])
	return list[:n], metas[:n]
}

func mapKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// TestTypedMergeMatchesGenerated runs every merge of the engine on every bundle of the acceptance
// tests and of the test bundles with the generated merge functions and with the merge that reads
// the decoder's tables, and requires the same tree and the same meta.
func TestTypedMergeMatchesGenerated(t *testing.T) {
	dirs := bundleDirs(t)
	compared, targets := 0, 0
	for _, dir := range dirs {
		gc, gm, ok := mergedWith(t, dir, genMerges)
		if !ok {
			continue
		}
		tc, tm, _ := mergedWith(t, dir, typedMerges)
		compared++
		targets += len(gc.Targets)
		if !reflect.DeepEqual(gc, tc) {
			t.Errorf("%s: the trees differ", dir)
		}
		if !reflect.DeepEqual(gm, tm) {
			t.Errorf("%s: the metas differ", dir)
		}
	}
	t.Logf("%d bundles compared, %d targets merged", compared, targets)
	if compared < 1000 {
		t.Errorf("only %d bundles compared", compared)
	}
}
