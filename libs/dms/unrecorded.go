package dms

// FilesStateKey is the bundle's files node (resources.internal_files.bundle), which the service
// has no resource type for yet: it rejects a version that stages it ("operations.resource_key must
// have a known resource type prefix"). The type is DEPLOYMENT_RESOURCE_TYPE_INTERNAL_FILES with the
// "internal_files" prefix in universe's bundle/metadata-service (service.proto and
// parser/ResourceTypes.java). Until it is deployed, the node is left out of history, and a
// deployment whose state the service holds doesn't register it (see files.RegisterFilesNode).
const FilesStateKey = StatePrefix + "internal_files.bundle"

// IsRecorded reports whether the service can record the state entry with this key, such as
// "resources.jobs.foo".
func IsRecorded(stateKey string) bool {
	return stateKey != FilesStateKey
}
