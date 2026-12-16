package generate

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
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
		return dyn.InvalidValue, fmt.Errorf("generating %s is not supported yet: the workspace does not return the required field(s) %s", resourceKey, strings.Join(missing, ", "))
	}
	return v, nil
}

// missingRequiredFields returns the paths, relative to v, of the fields the schema
// requires of v or of an object in it that v leaves out, as bundle validate reports them.
func missingRequiredFields(resourceKey string, v dyn.Value) ([]string, error) {
	prefix := "resources." + resourceKey + ".*"
	trie := &dyn.TrieNode{}
	for k := range generated.RequiredFields {
		if k != prefix && !strings.HasPrefix(k, prefix+".") {
			continue
		}
		pattern, err := dyn.NewPatternFromString(k)
		if err != nil {
			return nil, err
		}
		err = trie.Insert(pattern)
		if err != nil {
			return nil, err
		}
	}

	root := dyn.V(map[string]dyn.Value{"resources": dyn.V(map[string]dyn.Value{
		resourceKey: dyn.V(map[string]dyn.Value{"generated": v}),
	})})
	var missing []string
	err := dyn.WalkReadOnly(root, func(p dyn.Path, v dyn.Value) error {
		pattern, ok := trie.SearchPath(p)
		if !ok {
			return nil
		}
		for _, field := range generated.RequiredFields[pattern.String()] {
			if f := v.Get(field); f.Kind() == dyn.KindInvalid || f.Kind() == dyn.KindNil {
				missing = append(missing, p[3:].Append(dyn.Key(field)).String())
			}
		}
		return nil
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
		// The workspace derives the full name and metastore, places the model in its
		// schema's managed storage and makes its creator the owner; create sends them all.
		// A storage location set on create reads back the same, so it is dropped as well.
		// Aliases point at versions, which another target does not have, and without an
		// aliases section deploy leaves the ones MLflow clients move alone.
		return []string{"aliases", "full_name", "metastore_id", "owner", "storage_location"}
	case *resources.Cluster:
		// What the cluster reports includes the libraries job runs installed on it; without
		// a libraries section deploy leaves them alone. A single-user cluster reads back its
		// creator as the user when none was set, as config-remote-sync assumes as well.
		return []string{"libraries", "single_user_name"}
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
					if _, ok := m.GetPairByString(key); !ok {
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
