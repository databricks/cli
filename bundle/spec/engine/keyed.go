package engine

import (
	"reflect"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// mergeResolvedKeys merges the elements of the keyed lists of the jobs that have the same key once
// the references are resolved. The files and the target are merged before any reference is
// resolved, so an element keyed "${var.k}" and one keyed with the value of that variable are two
// elements until then. Go merges the keyed lists after it resolves the references
// (resource_mutator.go: MergeJobClusters, MergeJobParameters and MergeJobTasks run after
// ResolveVariableReferencesOnlyResources), so there they are one. A list without a key that was
// written as a reference is already merged, and is not looked at.
//
// Go's merge by key writes the key into every element, an empty one too
// (libs/dyn/merge/elements_by_key.go), so the key of every element is a written field afterwards.
func (s *state) mergeResolvedKeys() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	changed := false
	for k, j := range s.cfg.Resources.Jobs {
		m := rm.JobsMeta[k]
		if j == nil || m == nil {
			continue
		}
		writtenKeys(m.JobClustersMeta, jobClusterKeyMeta)
		writtenKeys(m.TasksMeta, taskKeyMeta)
		writtenKeys(m.ParametersMeta, parameterKeyMeta)
		if !s.meta.RefSeen {
			continue
		}
		if len(j.JobClusters) == len(m.JobClustersMeta) && refKeyed(m.JobClustersMeta, jobClusterKeyMeta) {
			j.JobClusters, m.JobClustersMeta = mergeByKey(s.meta, j.JobClusters, m.JobClustersMeta, jobClusterKey)
			changed = true
		}
		if len(j.Tasks) == len(m.TasksMeta) && refKeyed(m.TasksMeta, taskKeyMeta) {
			j.Tasks, m.TasksMeta = mergeByKey(s.meta, j.Tasks, m.TasksMeta, taskKey)
			changed = true
		}
		if len(j.Parameters) == len(m.ParametersMeta) && refKeyed(m.ParametersMeta, parameterKeyMeta) {
			j.Parameters, m.ParametersMeta = mergeByKey(s.meta, j.Parameters, m.ParametersMeta, parameterKey)
			changed = true
		}
	}
	for k, p := range s.cfg.Resources.Pipelines {
		m := rm.PipelinesMeta[k]
		if p == nil || m == nil || len(p.Clusters) != len(m.ClustersMeta) {
			continue
		}
		if s.meta.RefSeen && refKeyed(m.ClustersMeta, clusterLabelMeta) {
			p.Clusters, m.ClustersMeta = mergeClusterLabels(s.meta, p.Clusters, m.ClustersMeta)
			changed = true
		}
	}
	if changed {
		s.ver[fRoot_Resources]++
		s.keys = [keyCaches]keyCache{}
	}
}

// foldKeyedLists merges the elements of the keyed lists of the jobs that have the same key as
// written. The merge of the files and of the target leaves every element (stream_merge.go,
// refl_merge.go), as the old pipeline does until its initialize phase; the rules of that phase read
// one element per key.
func (s *state) foldKeyedLists() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	changed := false
	for k, j := range s.cfg.Resources.Jobs {
		m := rm.JobsMeta[k]
		if j == nil || m == nil {
			continue
		}
		if n := len(j.JobClusters); n > 1 && n == len(m.JobClustersMeta) {
			j.JobClusters, m.JobClustersMeta = mergeByKey(s.meta, j.JobClusters, m.JobClustersMeta, jobClusterKey)
			changed = changed || len(j.JobClusters) != n
		}
		if n := len(j.Tasks); n > 1 && n == len(m.TasksMeta) {
			j.Tasks, m.TasksMeta = mergeByKey(s.meta, j.Tasks, m.TasksMeta, taskKey)
			changed = changed || len(j.Tasks) != n
		}
		if n := len(j.Parameters); n > 1 && n == len(m.ParametersMeta) {
			j.Parameters, m.ParametersMeta = mergeByKey(s.meta, j.Parameters, m.ParametersMeta, parameterKey)
			changed = changed || len(j.Parameters) != n
		}
	}
	for k, p := range s.cfg.Resources.Pipelines {
		m := rm.PipelinesMeta[k]
		if p == nil || m == nil || len(p.Clusters) == 0 || len(p.Clusters) != len(m.ClustersMeta) {
			continue
		}
		// a label written as a reference is compared once it is resolved (mergeResolvedKeys)
		if !refKeyed(m.ClustersMeta, clusterLabelMeta) {
			p.Clusters, m.ClustersMeta = mergeClusterLabels(s.meta, p.Clusters, m.ClustersMeta)
			changed = true
		}
	}
	if changed {
		s.ver[fRoot_Resources]++
		s.keys = [keyCaches]keyCache{}
	}
}

// mergeClusterLabels merges the clusters of a pipeline that have the same label. The label is
// compared in lower case and a cluster without one has the label "default"; the label compared is
// the one written into the cluster (merge_pipeline_clusters.go, libs/dyn/merge/elements_by_key.go).
func mergeClusterLabels(mm *Meta, list []pipelines.PipelineCluster, metas []PipelineClusterMeta) ([]pipelines.PipelineCluster, []PipelineClusterMeta) {
	for i := range list {
		// a label written as "" is a label; one that is not written, or written as a null, is not
		if metas[i].F[fPipelineCluster_Label].Pres() != Set {
			list[i].Label = "default"
		} else {
			list[i].Label = strings.ToLower(list[i].Label)
		}
	}
	writtenKeys(metas, clusterLabelMeta)
	return mergeByKey(mm, list, metas, clusterLabel)
}

func clusterLabel(c *pipelines.PipelineCluster) string { return c.Label }

func clusterLabelMeta(m *PipelineClusterMeta) *FieldMeta { return &m.F[fPipelineCluster_Label] }

func jobClusterKey(c *jobs.JobCluster) string            { return c.JobClusterKey }
func jobClusterKeyMeta(m *JobClusterMeta) *FieldMeta     { return &m.F[fJobCluster_JobClusterKey] }
func taskKey(t *jobs.Task) string                        { return t.TaskKey }
func taskKeyMeta(m *TaskMeta) *FieldMeta                 { return &m.F[fTask_TaskKey] }
func parameterKey(p *jobs.JobParameterDefinition) string { return p.Name }
func parameterKeyMeta(m *JobParameterDefinitionMeta) *FieldMeta {
	return &m.F[fJobParameterDefinition_Name]
}

// writtenKeys marks the key of every element of a keyed list as written.
func writtenKeys[M any](metas []M, key func(*M) *FieldMeta) {
	for i := range metas {
		if fm := key(&metas[i]); fm.Pres() != Set {
			fm.setPres(Set)
		}
	}
}

// refKeyed reports whether the key of an element of a list was written as a reference.
func refKeyed[M any](metas []M, key func(*M) *FieldMeta) bool {
	for i := range metas {
		if key(&metas[i]).hasRef() {
			return true
		}
	}
	return false
}

// mergeByKey merges every element into the first element with its key, the later values last, and
// removes it, in the list and in the metas. The first elements keep their order.
func mergeByKey[E, M any](mm *Meta, list []E, metas []M, key func(*E) string) ([]E, []M) {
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
			mergeTyped(mm, &list[first], &metas[first], &list[i], &metas[i])
			mm.also(metaSelf(&metas[first]).Pos(mm), metaSelf(&metas[i]).Pos(mm))
			continue
		}
		list[n], metas[n] = list[i], metas[i]
		n++
	}
	clear(list[n:])
	clear(metas[n:])
	return list[:n], metas[:n]
}

// metaSelf is the meta of the struct itself in the meta struct m points to.
func metaSelf(m any) FieldMeta {
	return *reflMeta(reflect.ValueOf(m).Elem().Field(0))
}
