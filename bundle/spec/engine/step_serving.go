package engine

import (
	"maps"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go/service/serving"
)

// servedModelFields pairs each field of a served model with the field of a served entity that
// takes its value and its meta (Go model_serving_endpoint_fixups.go servedModelToServedEntity). Go
// copies no burst_scaling_enabled.
var servedModelFields = [][2]int{
	{fServedModelInput_ModelName, fServedEntityInput_EntityName},
	{fServedModelInput_ModelVersion, fServedEntityInput_EntityVersion},
	{fServedModelInput_EnvironmentVars, fServedEntityInput_EnvironmentVars},
	{fServedModelInput_InstanceProfileArn, fServedEntityInput_InstanceProfileArn},
	{fServedModelInput_MaxProvisionedThroughput, fServedEntityInput_MaxProvisionedThroughput},
	{fServedModelInput_MinProvisionedThroughput, fServedEntityInput_MinProvisionedThroughput},
	{fServedModelInput_Name, fServedEntityInput_Name},
	{fServedModelInput_ProvisionedModelUnits, fServedEntityInput_ProvisionedModelUnits},
	{fServedModelInput_ScaleToZeroEnabled, fServedEntityInput_ScaleToZeroEnabled},
	{fServedModelInput_WorkloadSize, fServedEntityInput_WorkloadSize},
	{fServedModelInput_WorkloadType, fServedEntityInput_WorkloadType},
	{fServedModelInput_MaxProvisionedConcurrency, fServedEntityInput_MaxProvisionedConcurrency},
	{fServedModelInput_MinProvisionedConcurrency, fServedEntityInput_MinProvisionedConcurrency},
}

// stepServedModels turns the served models of an endpoint, the old name, into served entities, and
// reports the old name. An endpoint that has both is left to the check of the field.
//
//spec:claims model_serving_endpoints.*.config.served_entities#alias#1
//spec:claims model_serving_endpoints.*.config.served_entities[*].entity_name#alias#1
//spec:claims model_serving_endpoints.*.config.served_entities[*].entity_version#alias#1
//spec:reads resources.model_serving_endpoints.*.config.served_models
//spec:writes resources.model_serving_endpoints.*.config.served_entities resources.model_serving_endpoints.*.config.served_models
func (s *state) stepServedModels() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(s.cfg.Resources.ModelServingEndpoints)) {
		e, m := s.cfg.Resources.ModelServingEndpoints[key], rm.ModelServingEndpointsMeta[key]
		if e == nil || m == nil || e.Config == nil || m.ConfigMeta == nil {
			continue
		}
		c, cm := e.Config, m.ConfigMeta
		if len(c.ServedModels) == 0 || len(c.ServedEntities) > 0 || len(c.ServedModels) != len(cm.ServedModelsMeta) {
			continue
		}
		s.report(stepRule("model_serving_endpoints.*.config.served_entities#alias#1"), diag.Warning, "Using served_models is deprecated",
			Pos{}, "resources", "model_serving_endpoints", key, "config", "served_models")
		c.ServedEntities = make([]serving.ServedEntityInput, len(c.ServedModels))
		cm.ServedEntitiesMeta = make([]ServedEntityInputMeta, len(c.ServedModels))
		for i, model := range c.ServedModels {
			c.ServedEntities[i] = serving.ServedEntityInput{
				EntityName:                model.ModelName,
				EntityVersion:             model.ModelVersion,
				EnvironmentVars:           model.EnvironmentVars,
				InstanceProfileArn:        model.InstanceProfileArn,
				MaxProvisionedThroughput:  model.MaxProvisionedThroughput,
				MinProvisionedThroughput:  model.MinProvisionedThroughput,
				Name:                      model.Name,
				ProvisionedModelUnits:     model.ProvisionedModelUnits,
				ScaleToZeroEnabled:        model.ScaleToZeroEnabled,
				WorkloadSize:              model.WorkloadSize,
				WorkloadType:              serving.ServingModelWorkloadType(model.WorkloadType),
				MaxProvisionedConcurrency: model.MaxProvisionedConcurrency,
				MinProvisionedConcurrency: model.MinProvisionedConcurrency,
				ForceSendFields:           utils.FilterFields[serving.ServedEntityInput](model.ForceSendFields),
			}
			mm, em := &cm.ServedModelsMeta[i], &cm.ServedEntitiesMeta[i]
			em.Self = mm.Self
			for _, p := range servedModelFields {
				em.F[p[1]] = mm.F[p[0]]
			}
			em.EnvironmentVarsMeta = mm.EnvironmentVarsMeta
		}
		cm.F[fEndpointCoreConfigInput_ServedEntities] = cm.F[fEndpointCoreConfigInput_ServedModels]
		cm.F[fEndpointCoreConfigInput_ServedModels] = FieldMeta{}
		c.ServedModels, cm.ServedModelsMeta = nil, nil
		s.ver[fRoot_Resources]++
	}
}
