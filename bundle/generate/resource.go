package generate

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

// ConvertResourceToValue serializes a bundle resource of the given resource key
// ("catalogs") for a generated YAML file. Nil fields are dropped and the remaining
// keys are sorted alphabetically.
//
// lifecycle is left out: for clusters and warehouses the remote read reports the
// current run state there, and writing it would make every deploy start or stop them.
//
// Fields the workspace set are left out too (computedFields, assignedFields): the
// user does not set them, and a deploy to another target would send the source
// resource's values.
//
// A resource missing a field its schema requires is rejected: the workspace did not
// return it, and the file would not deploy.
func ConvertResourceToValue(resourceKey string, resource any) (dyn.Value, error) {
	switch r := resource.(type) {
	case *resources.MlflowExperiment:
		resource = withoutSystemTags(r)
	case *resources.Catalog:
		c := *r
		c.Properties = withoutBackendDefaultProperties(resourceKey, r.Properties)
		resource = &c
	case *resources.Schema:
		s := *r
		s.Properties = withoutBackendDefaultProperties(resourceKey, r.Properties)
		resource = &s
	case *resources.MaterializationSet:
		resource = withoutServerIDs(r)
	case *resources.QualityMonitor:
		resource = withoutPauseStatus(r)
	}
	skip := append([]string{"lifecycle"}, assignedFields(resource)...)
	v, err := yamlsaver.ConvertToMapValue(resource, yamlsaver.NewOrder(nil), skip, make(map[string]dyn.Value))
	if err != nil {
		return dyn.InvalidValue, err
	}

	computed, err := computedFields(resourceKey, reflect.TypeOf(resource))
	if err != nil {
		return dyn.InvalidValue, err
	}
	v, err = dyn.Walk(v, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		if len(p) > 0 && slices.ContainsFunc(computed, dyn.ToStructPath(p).HasPatternPrefix) {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		// Text from the workspace is literal: escaped, a ${...} in it is not resolved as a
		// bundle reference, and dynvar.Unescape gives back the original on deploy.
		if s, ok := v.AsString(); ok && strings.Contains(s, "${") {
			return dyn.NewValue(strings.ReplaceAll(s, "${", "$${"), v.Locations()), nil
		}
		// ConvertToMapValue sorts only maps outside lists; inside them, Go map order would
		// change the file on every run.
		if m, ok := v.AsMap(); ok {
			pairs := slices.Clone(m.Pairs())
			slices.SortStableFunc(pairs, func(a, b dyn.Pair) int {
				return strings.Compare(a.Key.MustString(), b.Key.MustString())
			})
			return dyn.NewValue(dyn.NewMappingFromPairs(pairs), v.Locations()), nil
		}
		return v, nil
	})
	if err != nil {
		return dyn.InvalidValue, err
	}

	missing, err := missingRequiredFields(resourceKey, v)
	if err != nil {
		return dyn.InvalidValue, err
	}
	if len(missing) > 0 {
		v, err = restoreReturnedFields(resource, v, missing)
		if err != nil {
			return dyn.InvalidValue, err
		}
		missing, err = missingRequiredFields(resourceKey, v)
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	if len(missing) > 0 {
		return dyn.InvalidValue, fmt.Errorf("generating %s is not supported yet: the workspace does not return the required field(s) %s", resourceKey, strings.Join(missing, ", "))
	}
	return v, nil
}

// restoreReturnedFields sets the booleans and numbers at paths, relative to v, that
// resource holds as a deploy sends them (omitempty and ForceSendFields applied). The
// conversion drops a zero value it is not forced to keep, such as a required
// enabled: false, although a deploy sends it. An empty string or object is what the
// resource holds for a field the workspace left out, so those stay missing.
func restoreReturnedFields(resource any, v dyn.Value, paths []string) (dyn.Value, error) {
	for _, s := range paths {
		f, err := structaccess.GetByString(resource, s)
		if err != nil || f == nil {
			continue
		}
		var value any
		switch rv := reflect.ValueOf(f); rv.Kind() {
		case reflect.Bool:
			value = rv.Bool()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			value = rv.Int()
		case reflect.Float32, reflect.Float64:
			value = rv.Float()
		default:
			continue
		}
		p, err := dyn.NewPathFromString(s)
		if err != nil {
			return dyn.InvalidValue, err
		}
		v, err = dyn.SetByPath(v, p, dyn.V(value))
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	return v, nil
}

// missingRequiredFields returns the paths, relative to v, of the fields the schema
// requires of v or of an object in it that v leaves out, as bundle validate warns about them.
func missingRequiredFields(resourceKey string, v dyn.Value) ([]string, error) {
	root := dyn.V(map[string]dyn.Value{"resources": dyn.V(map[string]dyn.Value{
		resourceKey: dyn.V(map[string]dyn.Value{"generated": v}),
	})})
	var missing []string
	err := validate.WalkMissingRequiredFields(root, func(p dyn.Path, _ dyn.Value, field string) {
		missing = append(missing, p[3:].Append(dyn.Key(field)).String())
	})
	slices.Sort(missing)
	return missing, err
}

// computedFields returns the fields of a resourceKey resource of type typ that only
// the backend sets: those the deployment engine ignores as output-only, and those
// the bundle config type tags readonly or internal.
func computedFields(resourceKey string, typ reflect.Type) ([]*structpath.PatternNode, error) {
	var fields []*structpath.PatternNode
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceKey),
		dresources.GetGeneratedResourceConfig(resourceKey),
	} {
		for _, rule := range rc.IgnoreRemoteChanges {
			if rule.Reason == "output_only" || rule.Reason == "spec:output_only" {
				fields = append(fields, rule.Field)
			}
		}
	}
	err := structwalk.WalkType(typ, func(path *structpath.PatternNode, _ reflect.Type, field *reflect.StructField) bool {
		if field == nil {
			return true
		}
		tag := structtag.BundleTag(field.Tag.Get("bundle"))
		if tag.ReadOnly() || tag.Internal() {
			fields = append(fields, path)
			return false
		}
		return true
	})
	return fields, err
}

// assignedFields returns the top-level fields of resource that config can set but
// whose value the workspace picked, so they would not deploy to another target.
func assignedFields(resource any) []string {
	switch r := resource.(type) {
	case *resources.Volume:
		// Only an external volume takes a storage location: a managed one is placed in its
		// schema's managed storage, and create rejects the path.
		if r.VolumeType != catalog.VolumeTypeExternal {
			return []string{"storage_location"}
		}
	case *resources.RegisteredModel:
		// The workspace derives the full name and metastore and places the model in its
		// schema's managed storage; create sends them all. A storage location set on
		// create reads back the same, so it is dropped as well. Aliases point at
		// versions, which another target does not have, and without an aliases section
		// deploy leaves the ones MLflow clients move alone.
		fields := []string{"aliases", "full_name", "metastore_id", "storage_location"}
		// A model created without an owner is owned by its creator, whom a deploy to
		// another target would make the owner. Any other owner was chosen.
		if r.Owner == r.CreatedBy {
			fields = append(fields, "owner")
		}
		return fields
	case *resources.Cluster:
		// What the cluster reports includes the libraries job runs installed on it; without
		// a libraries section deploy leaves them alone. Generate names them in a warning.
		return []string{"libraries"}
	case *resources.MlflowExperiment:
		// An experiment created without an artifact location gets one named after its ID.
		if strings.HasPrefix(r.ArtifactLocation, "dbfs:/databricks/mlflow-tracking/") {
			return []string{"artifact_location"}
		}
	case *resources.ClusterPolicy:
		// A policy family's policy reads back the definition computed from the family, and
		// create rejects a definition next to policy_family_id.
		if r.PolicyFamilyId != "" {
			return []string{"definition"}
		}
	case *resources.QualityMonitor:
		// The message of the monitor's last failed refresh.
		return []string{"latest_monitor_failure_msg"}
	}
	return nil
}

// withoutBackendDefaultProperties returns properties without the entries the deployment
// engine treats as backend defaults, such as the UC managed defaults added to every
// catalog and schema: declaring them would make deploy revert the backend's later changes.
func withoutBackendDefaultProperties(resourceKey string, properties map[string]string) map[string]string {
	rc := dresources.GetResourceConfig(resourceKey)
	out := maps.Clone(properties)
	maps.DeleteFunc(out, func(k, v string) bool {
		return rc.IsBackendDefault(structpath.NewBracketString(structpath.NewDotString(nil, "properties"), k), v)
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

// MissingInputOnlyFields returns the fields of v, a generated resourceKey resource, that
// the deployment engine marks input-only and v leaves out although the object holding
// them is there: the workspace accepts them but never returns them, so v cannot carry
// the values the resource was created with.
func MissingInputOnlyFields(resourceKey string, v dyn.Value) []string {
	var missing []string
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceKey),
		dresources.GetGeneratedResourceConfig(resourceKey),
	} {
		for _, rule := range rc.IgnoreRemoteChanges {
			if !strings.HasPrefix(rule.Reason, "input_only") && rule.Reason != "spec:input_only" {
				continue
			}
			key, ok := rule.Field.StringKey()
			if !ok || slices.Contains(missing, rule.Field.String()) {
				continue
			}
			parent := rule.Field.Parent()
			found := false
			_, _ = dyn.Walk(v, func(p dyn.Path, pv dyn.Value) (dyn.Value, error) {
				path := dyn.ToStructPath(p)
				if found || path.Len() != parent.Len() || !path.HasPatternPrefix(parent) {
					return pv, nil
				}
				if m, ok := pv.AsMap(); ok {
					if _, ok := m.GetPairByString(key); !ok && !setsSecretReference(m, key) {
						found = true
					}
				}
				return pv, nil
			})
			if found {
				missing = append(missing, rule.Field.String())
			}
		}
	}
	slices.Sort(missing)
	return missing
}

// setsSecretReference reports whether m sets the secret reference that key, a plaintext
// secret, is the alternative to (secret_reference next to plaintext, openai_api_key next
// to openai_api_key_plaintext), so the resource never had the plaintext value.
func setsSecretReference(m dyn.Mapping, key string) bool {
	alternative := "secret_reference"
	if key != "plaintext" {
		var ok bool
		alternative, ok = strings.CutSuffix(key, "_plaintext")
		if !ok {
			return false
		}
	}
	_, ok := m.GetPairByString(alternative)
	return ok
}

// withoutServerIDs returns a copy of s without the IDs the workspace assigned to the set
// and its members, which another target assigns itself.
func withoutServerIDs(s *resources.MaterializationSet) *resources.MaterializationSet {
	c := *s
	c.MaterializationSetId = ""
	c.ForceSendFields = withoutForceSend(s.ForceSendFields, "MaterializationSetId")
	c.MaterializedFeatures = slices.Clone(s.MaterializedFeatures)
	for i := range c.MaterializedFeatures {
		c.MaterializedFeatures[i].MaterializedFeatureId = ""
		c.MaterializedFeatures[i].ForceSendFields = withoutForceSend(c.MaterializedFeatures[i].ForceSendFields, "MaterializedFeatureId")
	}
	return &c
}

// withoutPauseStatus returns a copy of q without its schedule's pause status, which is
// read-only: written as UNPAUSED, it would keep the schedule that development mode
// otherwise drops from a monitor.
func withoutPauseStatus(q *resources.QualityMonitor) *resources.QualityMonitor {
	if q.Schedule == nil {
		return q
	}
	c := *q
	s := *q.Schedule
	s.PauseStatus = ""
	c.Schedule = &s
	return &c
}

// withoutForceSend returns fields without name: reading JSON records every field it saw.
func withoutForceSend(fields []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(fields), func(f string) bool { return f == name })
}

// experimentSystemTags are the tags MLflow puts on every experiment itself.
var experimentSystemTags = []string{"mlflow.experiment.sourceName", "mlflow.experimentType", "mlflow.ownerEmail", "mlflow.ownerId"}

// withoutSystemTags returns a copy of e without experimentSystemTags, which name the
// source experiment's owner and cannot be set.
func withoutSystemTags(e *resources.MlflowExperiment) *resources.MlflowExperiment {
	c := *e
	c.Tags = slices.DeleteFunc(slices.Clone(e.Tags), func(t ml.ExperimentTag) bool {
		return slices.Contains(experimentSystemTags, t.Key)
	})
	if len(c.Tags) == 0 {
		c.Tags = nil
	}
	return &c
}
