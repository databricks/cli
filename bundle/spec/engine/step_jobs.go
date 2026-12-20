package engine

import (
	"cmp"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

// The rules of jobs and clusters that rewrite a list of objects or several fields of one object at
// once, written by hand (see step_permissions.go for how a step is checked).

// stepJobTasks orders the tasks of each job by their key, as Go does after it merges them
// (merge_job_tasks.go). Tasks with the same key keep their order. A task moves with its meta, so
// the rules of the fields of a task run before or after this step with the same result: the step
// writes which key is at which position, and nothing else of a task.
//
//spec:claims jobs.*.tasks#xform#1
//spec:writes resources.jobs.*.tasks[*].task_key
func (s *state) stepJobTasks() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	for k, j := range s.cfg.Resources.Jobs {
		m := rm.JobsMeta[k]
		if j == nil || m == nil || len(j.Tasks) < 2 || len(m.TasksMeta) != len(j.Tasks) {
			continue
		}
		tasks := j.Tasks
		sorted := true
		for i := 1; i < len(tasks) && sorted; i++ {
			sorted = tasks[i-1].TaskKey <= tasks[i].TaskKey
		}
		if sorted {
			continue
		}
		order := s.order[:0]
		for i := range tasks {
			order = append(order, i)
		}
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(tasks[a].TaskKey, tasks[b].TaskKey) })
		permute(tasks, m.TasksMeta, order)
		s.order = order
	}
}

// permute moves the element at order[i] to position i, in both lists, in place: a list and the
// metas of its elements stay parallel. order is used up.
func permute[A, B any](a []A, b []B, order []int) {
	for i := range order {
		if order[i] != i {
			rotate(a, b, order, i)
		}
	}
}

// rotate follows the cycle of order that starts at position j: each position takes the element of
// its source, and the first element closes the cycle.
func rotate[A, B any](a []A, b []B, order []int, j int) {
	start, ta, tb := j, a[j], b[j]
	for {
		src := order[j]
		order[j] = j
		if src == start {
			a[j], b[j] = ta, tb
			return
		}
		a[j], b[j] = a[src], b[src]
		j = src
	}
}

// Rule ids of the two warnings of the cluster rules.
const (
	ruleNodeTypeIgnored  = "{clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.{node_type_id, driver_node_type_id}#check#1"
	ruleAttributesPruned = "{clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.{aws_attributes, azure_attributes, gcp_attributes}#check#1"
)

// clusterMeta are the metas of the fields of a cluster spec that the cluster rules write. A cluster
// resource and a cluster of a job have different meta types with the same fields.
type clusterMeta struct {
	nodeType, driverNodeType, driverPool, elasticDisk, aws, azure, gcp, numWorkers *FieldMeta
	awsMeta                                                                        **AwsAttributesMeta
	azureMeta                                                                      **AzureAttributesMeta
	gcpMeta                                                                        **GcpAttributesMeta
	workload                                                                       *WorkloadTypeMeta
}

func specMeta(m *ClusterSpecMeta) clusterMeta {
	return clusterMeta{
		nodeType: &m.F[fClusterSpec_NodeTypeId], driverNodeType: &m.F[fClusterSpec_DriverNodeTypeId],
		driverPool: &m.F[fClusterSpec_DriverInstancePoolId], elasticDisk: &m.F[fClusterSpec_EnableElasticDisk],
		aws: &m.F[fClusterSpec_AwsAttributes], azure: &m.F[fClusterSpec_AzureAttributes], gcp: &m.F[fClusterSpec_GcpAttributes],
		numWorkers: &m.F[fClusterSpec_NumWorkers],
		awsMeta:    &m.AwsAttributesMeta, azureMeta: &m.AzureAttributesMeta, gcpMeta: &m.GcpAttributesMeta,
		workload: m.WorkloadTypeMeta,
	}
}

func resourceClusterMeta(m *ClusterMeta) clusterMeta {
	return clusterMeta{
		nodeType: &m.F[fCluster_NodeTypeId], driverNodeType: &m.F[fCluster_DriverNodeTypeId],
		driverPool: &m.F[fCluster_DriverInstancePoolId], elasticDisk: &m.F[fCluster_EnableElasticDisk],
		aws: &m.F[fCluster_AwsAttributes], azure: &m.F[fCluster_AzureAttributes], gcp: &m.F[fCluster_GcpAttributes],
		numWorkers: &m.F[fCluster_NumWorkers],
		awsMeta:    &m.AwsAttributesMeta, azureMeta: &m.AzureAttributesMeta, gcpMeta: &m.GcpAttributesMeta,
		workload: m.WorkloadTypeMeta,
	}
}

// stepClusterFixups are the rules of a cluster spec: a cluster of an instance pool takes its node
// type, its disk and most of its cloud attributes from the pool, and a cluster without a pool has
// no driver pool (Go ModifyRequestOnInstancePool). The clusters of a task's for_each_task are not
// reached, as in Go. A cluster resource and a job cluster get the default workload clients.
//
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.{node_type_id, driver_node_type_id}#drop#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.{node_type_id, driver_node_type_id}#check#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.driver_instance_pool_id#drop#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.enable_elastic_disk#drop#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.aws_attributes#xform#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.azure_attributes#xform#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.gcp_attributes#xform#1
//spec:claims {clusters.*, jobs.*.job_clusters[*].new_cluster, jobs.*.tasks[*].new_cluster}.{aws_attributes, azure_attributes, gcp_attributes}#check#1
//spec:claims clusters.*.workload_type.clients.{notebooks,jobs}#default#1
//spec:claims jobs.*.job_clusters[*].new_cluster.workload_type.clients.{notebooks,jobs}#default#1
//spec:claims jobs.*.job_clusters[*].new_cluster.num_workers#default#1
//spec:writes {clusters.*,jobs.*.job_clusters[*].new_cluster,jobs.*.tasks[*].new_cluster}.{node_type_id,driver_node_type_id,driver_instance_pool_id,enable_elastic_disk,aws_attributes,azure_attributes,gcp_attributes}
//spec:writes {clusters.*,jobs.*.job_clusters[*].new_cluster}.workload_type.clients.{notebooks,jobs}
//spec:writes jobs.*.job_clusters[*].new_cluster.num_workers
func (s *state) stepClusterFixups() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	n := len(s.diags)
	res := &s.cfg.Resources
	for k, c := range res.Clusters {
		if m := rm.ClustersMeta[k]; c != nil && m != nil {
			cm := resourceClusterMeta(m)
			s.poolCluster(&c.ClusterSpec, &cm, "resources", "clusters", k)
			workloadClients(&c.ClusterSpec, cm.workload)
		}
	}
	for k, j := range res.Jobs {
		m := rm.JobsMeta[k]
		if j == nil || m == nil {
			continue
		}
		for i := range j.Tasks {
			if c := j.Tasks[i].NewCluster; c != nil && i < len(m.TasksMeta) && m.TasksMeta[i].NewClusterMeta != nil {
				cm := specMeta(m.TasksMeta[i].NewClusterMeta)
				s.poolCluster(c, &cm, "resources", "jobs", k, "tasks", i, "new_cluster")
			}
		}
		for i := range j.JobClusters {
			if c := j.JobClusters[i].NewCluster; c != nil && i < len(m.JobClustersMeta) && m.JobClustersMeta[i].NewClusterMeta != nil {
				cm := specMeta(m.JobClustersMeta[i].NewClusterMeta)
				s.poolCluster(c, &cm, "resources", "jobs", k, "job_clusters", i, "new_cluster")
				workloadClients(c, cm.workload)
				sendNumWorkers(c, cm.numWorkers)
			}
		}
	}
	s.sortDiagsFrom(n)
}

// poolCluster are the pool rules of one cluster spec. parts is the path of the spec.
func (s *state) poolCluster(c *compute.ClusterSpec, m *clusterMeta, parts ...any) {
	if c.InstancePoolId == "" {
		c.DriverInstancePoolId = ""
		*m.driverPool = FieldMeta{}
		return
	}
	// The warnings are for the values a file wrote: the user is told what the pool replaces.
	for _, f := range [...]struct {
		fm   *FieldMeta
		name string
	}{{m.nodeType, "node_type_id"}, {m.driverNodeType, "driver_node_type_id"}} {
		if f.fm.Pres == Set && f.fm.Pos.Line > 0 {
			s.report(stepRules[ruleNodeTypeIgnored], diag.Warning,
				"node type ignored: instance_pool_id is set (Go cluster_fixups.go)", f.fm.Pos, append(slices.Clone(parts), f.name)...)
		}
	}
	for _, f := range [...]struct {
		fm   *FieldMeta
		name string
	}{{m.aws, "aws_attributes"}, {m.azure, "azure_attributes"}, {m.gcp, "gcp_attributes"}} {
		if f.fm.Pres == Set && f.fm.Pos.Line > 0 {
			s.report(stepRules[ruleAttributesPruned], diag.Warning,
				"cloud attributes pruned: instance_pool_id is set (Go cluster_fixups.go)", f.fm.Pos, append(slices.Clone(parts), f.name)...)
		}
	}
	if c.AwsAttributes != nil {
		c.AwsAttributes = &compute.AwsAttributes{InstanceProfileArn: c.AwsAttributes.InstanceProfileArn}
		kept := &AwsAttributesMeta{Self: FieldMeta{Pres: Set}}
		if old := *m.awsMeta; old != nil {
			kept.Self, kept.F[fAwsAttributes_InstanceProfileArn] = old.Self, old.F[fAwsAttributes_InstanceProfileArn]
		}
		*m.awsMeta = kept
	}
	if c.AzureAttributes != nil {
		c.AzureAttributes = &compute.AzureAttributes{}
		kept := &AzureAttributesMeta{Self: FieldMeta{Pres: Set}}
		if old := *m.azureMeta; old != nil {
			kept.Self = old.Self
		}
		*m.azureMeta = kept
	}
	if c.GcpAttributes != nil {
		c.GcpAttributes = &compute.GcpAttributes{GoogleServiceAccount: c.GcpAttributes.GoogleServiceAccount}
		kept := &GcpAttributesMeta{Self: FieldMeta{Pres: Set}}
		if old := *m.gcpMeta; old != nil {
			kept.Self, kept.F[fGcpAttributes_GoogleServiceAccount] = old.Self, old.F[fGcpAttributes_GoogleServiceAccount]
		}
		*m.gcpMeta = kept
	}
	// The disk flag is cleared, not written: a false that the user wrote stays in ForceSendFields
	// and is sent, any other value is left out (Go sets the field and keeps the list).
	c.EnableElasticDisk = false
	if !slices.Contains(c.ForceSendFields, "EnableElasticDisk") {
		*m.elasticDisk = FieldMeta{}
	}
	c.NodeTypeId, c.DriverNodeTypeId = "", ""
	*m.nodeType, *m.driverNodeType = FieldMeta{}, FieldMeta{}
}

// workloadClients are the defaults of workload_type.clients: both clients are on unless written.
// They apply to a clients object that is written, as Go's defaults do not make the object.
func workloadClients(c *compute.ClusterSpec, wm *WorkloadTypeMeta) {
	if c.WorkloadType == nil || wm == nil || wm.F[fWorkloadType_Clients].Pres != Set || wm.ClientsMeta == nil {
		return
	}
	if fm := &wm.ClientsMeta.F[fClientsTypes_Notebooks]; fm.Pres == Absent {
		c.WorkloadType.Clients.Notebooks = true
		fm.Pres = Set
	}
	if fm := &wm.ClientsMeta.F[fClientsTypes_Jobs]; fm.Pres == Absent {
		c.WorkloadType.Clients.Jobs = true
		fm.Pres = Set
	}
}

// sendNumWorkers makes a job cluster without autoscaling send its number of workers when it is 0:
// the Jobs API needs the field (Go initializeNumWorkers). The spec has no rule for it. A number that
// is still a reference is left alone: its field holds 0 until the reference resolves.
func sendNumWorkers(c *compute.ClusterSpec, fm *FieldMeta) {
	if fm.Ref != 0 || c.Autoscale != nil || c.NumWorkers != 0 || slices.Contains(c.ForceSendFields, "NumWorkers") {
		return
	}
	c.ForceSendFields = append(c.ForceSendFields, "NumWorkers")
	fm.Pres = Set
}

// stepTriggerPause gives the pause status of the presets to the triggers of the jobs and to the
// schedules of the alerts that have none (Go ApplyPresets). The schedule, the continuous and the
// trigger of a job are generated rules.
//
//spec:claims jobs.*.triggers[*].pause_status#default#1
//spec:claims jobs.*.triggers[*].pause_status#xform#1
//spec:claims alerts.*.schedule.pause_status#default#1
//spec:reads presets.trigger_pause_status
//spec:writes resources.jobs.*.triggers[*].pause_status resources.alerts.*.schedule.pause_status
func (s *state) stepTriggerPause() {
	status := s.cfg.Presets.TriggerPauseStatus
	rm := s.root.ResourcesMeta
	if status == "" || rm == nil {
		return
	}
	// Go writes UNPAUSED for that value and PAUSED for any other.
	if status != config.Unpaused {
		status = config.Paused
	}
	for k, j := range s.cfg.Resources.Jobs {
		m := rm.JobsMeta[k]
		if j == nil || m == nil {
			continue
		}
		for i := range j.Triggers {
			if j.Triggers[i].PauseStatus == "" && i < len(m.TriggersMeta) {
				j.Triggers[i].PauseStatus = jobs.PauseStatus(status)
				m.TriggersMeta[i].F[fTriggerConfiguration_PauseStatus] = FieldMeta{Pres: Set}
			}
		}
	}
	for k, a := range s.cfg.Resources.Alerts {
		m := rm.AlertsMeta[k]
		if a == nil || m == nil || m.ScheduleMeta == nil {
			continue
		}
		if a.Schedule.QuartzCronSchedule != "" && a.Schedule.PauseStatus == "" {
			a.Schedule.PauseStatus = sql.SchedulePauseStatus(status)
			m.ScheduleMeta.F[fsql_CronSchedule_PauseStatus] = FieldMeta{Pres: Set}
		}
	}
}

// stepAppResourceNames warns about a resource of an app that a file wrote without a name: the
// resources of an app are merged by name, so all those without one become one.
//
//spec:claims apps.*.resources[*]#check#1
//spec:reads resources.apps.*.resources[*].name
func (s *state) stepAppResourceNames() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	n := len(s.diags)
	for k, a := range s.cfg.Resources.Apps {
		m := rm.AppsMeta[k]
		if a == nil || m == nil {
			continue
		}
		for i := range a.Resources {
			if i >= len(m.ResourcesMeta) {
				break
			}
			if fm := m.ResourcesMeta[i].F[fAppResource_Name]; a.Resources[i].Name == "" || fm.Pres != Set || fm.Pos.Line == 0 {
				s.report(stepRules["apps.*.resources[*]#check#1"], diag.Warning,
					"app resource has no name; all such resources are merged into one, as Go does silently", m.ResourcesMeta[i].Self.Pos, "resources", "apps", k, "resources", i)
			}
		}
	}
	s.sortDiagsFrom(n)
}

// stepDropEmptyStrings stops sending the empty strings of the resources (Go DropEmptyStrings): an
// optional string that is empty, written so or resolved to it, is left out of the result. The
// walkers over the types of the resources are generated (gen/drop_empty.go).
//
//spec:claims resources.*.*.**#drop#1
//spec:reads resources
func (s *state) stepDropEmptyStrings() {
	s.dropEmptyResources()
}
