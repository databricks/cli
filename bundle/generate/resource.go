package generate

import (
	"fmt"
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
	if e, ok := resource.(*resources.MlflowExperiment); ok {
		resource = withoutSystemTags(e)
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
		if len(p) > 0 && slices.ContainsFunc(computed, structPath(p).HasPatternPrefix) {
			return dyn.InvalidValue, dyn.ErrDrop
		}
		return v, nil
	})
	if err != nil {
		return dyn.InvalidValue, err
	}

	var missing []string
	for _, field := range generated.RequiredFields["resources."+resourceKey+".*"] {
		if f := v.Get(field); f.Kind() == dyn.KindInvalid || f.Kind() == dyn.KindNil {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return dyn.InvalidValue, fmt.Errorf("generating %s is not supported yet: the workspace does not return the required field(s) %s", resourceKey, strings.Join(missing, ", "))
	}
	return v, nil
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
		// a libraries section deploy leaves them alone.
		return []string{"libraries"}
	case *resources.MlflowExperiment:
		// An experiment created without an artifact location gets one named after its ID.
		if strings.HasPrefix(r.ArtifactLocation, "dbfs:/databricks/mlflow-tracking/") {
			return []string{"artifact_location"}
		}
	}
	return nil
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

// structPath converts p, a path in a dyn value, to the form the lifecycle rules match.
func structPath(p dyn.Path) *structpath.PathNode {
	var node *structpath.PathNode
	for _, c := range p {
		if key := c.Key(); key != "" {
			node = structpath.NewStringKey(node, key)
		} else {
			node = structpath.NewIndex(node, c.Index())
		}
	}
	return node
}
