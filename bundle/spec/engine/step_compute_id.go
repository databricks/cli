package engine

import (
	"github.com/databricks/cli/libs/diag"
)

const computeIDDeprecated = "compute_id is deprecated, please use cluster_id instead"

// stepComputeID folds the old name compute_id into cluster_id, in the bundle section and in every
// target (Go ComputeIdToClusterId): the value of compute_id replaces the one of cluster_id, and
// compute_id is not part of the tree afterwards. The old name of the bundle section is reported
// here; the one of a target when that target is selected (stepTargetComputeID).
//
//spec:phase load
//spec:claims bundle.cluster_id#alias#1
func (s *state) stepComputeID() {
	b := &s.cfg.Bundle
	if bm := s.root.BundleMeta; bm != nil && bm.F[fBundle_ComputeId].Pres() == Set {
		s.report(stepRule("bundle.cluster_id#alias#1"), diag.Warning, computeIDDeprecated, bm.F[fBundle_ComputeId].Pos(s.meta), "bundle", "compute_id")
		s.foldComputeID(&b.ClusterId, &bm.F[fBundle_ClusterId], &b.ComputeId, &bm.F[fBundle_ComputeId])
		s.ver[fRoot_Bundle]++
	}
	for k, t := range s.cfg.Targets {
		if tm := s.root.TargetsMeta[k]; t != nil && tm != nil && tm.F[fTarget_ComputeId].Pres() == Set {
			if s.targetComputeID == nil {
				s.targetComputeID = map[string]Pos{}
			}
			s.targetComputeID[k] = tm.F[fTarget_ComputeId].Pos(s.meta)
			s.foldComputeID(&t.ClusterId, &tm.F[fTarget_ClusterId], &t.ComputeId, &tm.F[fTarget_ComputeId])
		}
	}
}

// foldComputeID moves the value of compute_id to cluster_id, with its location.
func (s *state) foldComputeID(cluster *string, cm *FieldMeta, compute *string, om *FieldMeta) {
	*cluster, *cm = *compute, *om
	*compute, *om = "", FieldMeta{}
}

// stepTargetComputeID reports the old name compute_id of the selected target (Go select_target.go:
// the warning of a target waits for its selection).
//
//spec:phase select
//spec:claims targets.*.cluster_id#alias#1
//spec:reads targets bundle.target
func (s *state) stepTargetComputeID() {
	name := s.cfg.Bundle.Target
	if pos, ok := s.targetComputeID[name]; ok {
		s.report(stepRule("targets.*.cluster_id#alias#1"), diag.Warning, computeIDDeprecated, pos, "targets", name, "compute_id")
	}
}
