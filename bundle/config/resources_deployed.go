package config

import (
	"reflect"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config/resources"
)

// DeployedResource is what the deployment state sets on a resource of the
// configuration. A field is nil for a resource type that does not have it.
type DeployedResource struct {
	ID             *string
	ModifiedStatus *resources.ModifiedStatus

	// Null is set for a resource that is written as null: there is nothing to set.
	Null bool
}

// resourceGroupFields maps the name of a resource group in the configuration, such as
// "jobs", to the index of its field in [Resources].
var resourceGroupFields = sync.OnceValue(func() map[string]int {
	fields := map[string]int{}
	t := reflect.TypeFor[Resources]()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			fields[name] = i
		}
	}
	return fields
})

// Deployed returns the deployment fields of the resource name of a group. A resource
// that the configuration does not have is added empty when create is set, which is how
// a resource that is only in the deployment state gets into the configuration. It
// reports false when there is no such group, or no such resource and create is not set.
func (r *Resources) Deployed(group, name string, create bool) (d DeployedResource, created, ok bool) {
	field, ok := resourceGroupFields()[group]
	if !ok {
		return d, false, false
	}
	m := reflect.ValueOf(r).Elem().Field(field)
	resource := m.MapIndex(reflect.ValueOf(name))
	if resource.IsValid() && resource.IsNil() {
		return DeployedResource{Null: true}, false, true
	}
	if !resource.IsValid() {
		if !create {
			return d, false, false
		}
		if m.IsNil() {
			m.Set(reflect.MakeMap(m.Type()))
		}
		resource = reflect.New(m.Type().Elem().Elem())
		m.SetMapIndex(reflect.ValueOf(name), resource)
		created = true
	}
	return deployedFields(resource.Elem()), created, true
}

// AllDeployed calls fn with the deployment fields of every resource of the
// configuration, in no particular order.
func (r *Resources) AllDeployed(fn func(group, name string, d DeployedResource)) {
	groups := reflect.ValueOf(r).Elem()
	for group, field := range resourceGroupFields() {
		iter := groups.Field(field).MapRange()
		for iter.Next() {
			if iter.Value().IsNil() {
				fn(group, iter.Key().String(), DeployedResource{Null: true})
				continue
			}
			fn(group, iter.Key().String(), deployedFields(iter.Value().Elem()))
		}
	}
}

func deployedFields(resource reflect.Value) DeployedResource {
	var d DeployedResource
	if f := resource.FieldByName("ID"); f.IsValid() {
		d.ID = f.Addr().Interface().(*string)
	}
	if f := resource.FieldByName("ModifiedStatus"); f.IsValid() {
		d.ModifiedStatus = f.Addr().Interface().(*resources.ModifiedStatus)
	}
	return d
}
