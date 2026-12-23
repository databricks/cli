package testserver

import (
	"maps"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// Some collections preserve the catalog's spelling even though UC ignores case.
func lookupSecurable[T any](items map[string]T, name string) (T, bool) {
	if item, ok := items[name]; ok {
		return item, true
	}
	for _, key := range slices.Sorted(maps.Keys(items)) {
		if strings.EqualFold(key, name) {
			return items[key], true
		}
	}
	var zero T
	return zero, false
}

// Keep a securable's metadata together so renaming or dropping it affects all three APIs.
type securableMetadata struct {
	tags         map[string]catalog.EntityTagAssignment
	policies     map[string]catalog.PolicyInfo
	destinations []catalog.NotificationDestination
}

func (s *FakeWorkspace) metadataForWrite(key string) *securableMetadata {
	if s.ucMetadata[key] == nil {
		s.ucMetadata[key] = &securableMetadata{
			tags:     make(map[string]catalog.EntityTagAssignment),
			policies: make(map[string]catalog.PolicyInfo),
		}
	}
	return s.ucMetadata[key]
}

// The caller holds the workspace lock. An empty new name drops the metadata.
func (s *FakeWorkspace) changeMetadata(kind, oldName, newName string, cascade bool) {
	key := grantsKey(kind, oldName)
	s.moveMetadata(key, kind, newName)
	if !cascade {
		return
	}

	// A case-only rename keeps the map keys but still changes the names in responses.
	prefix := strings.ToLower(oldName) + "."
	for _, childKey := range slices.Collect(maps.Keys(s.ucMetadata)) {
		childType, name, _ := strings.Cut(childKey, ":")
		if !isCatalogChild(catalog.SecurableType(childType)) ||
			!strings.HasPrefix(name, prefix) {
			continue
		}
		childName := ""
		if newName != "" {
			childName = newName + "." + name[len(prefix):]
		}
		s.moveMetadata(childKey, childType, childName)
	}
}

func (s *FakeWorkspace) moveMetadata(key, kind, newName string) {
	data := s.ucMetadata[key]
	if data == nil {
		return
	}
	delete(s.ucMetadata, key)
	if newName == "" {
		return
	}
	for key, tag := range data.tags {
		tag.EntityName = newName
		data.tags[key] = tag
	}
	for key, policy := range data.policies {
		policy.OnSecurableFullname = newName
		data.policies[key] = policy
	}
	s.ucMetadata[grantsKey(kind, newName)] = data
}
