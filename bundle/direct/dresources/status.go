package dresources

// ResourceStatus classifies what a read of a resource found (see IResource.Status). Every caller
// switches over all of them, without a default, so that the exhaustive linter flags a caller that
// a new status would leave unhandled.
type ResourceStatus int

const (
	// StatusReady: the resource settled in a usable state; plan and apply as usual.
	StatusReady ResourceStatus = iota
	// StatusPending: in a transition (provisioning, starting, updating), which the deploy waits for.
	StatusPending
	// StatusFailed: settled in a failed state the config cannot express, such as an index whose
	// sync failed. The deploy fails it, and with it the resources that depend on it.
	StatusFailed
	// StatusDeleting: being torn down. A GET still returns it, but it is not usable, and a second
	// delete is rejected.
	StatusDeleting
)

func (s ResourceStatus) String() string {
	switch s {
	case StatusReady:
		return "ready"
	case StatusPending:
		return "pending"
	case StatusFailed:
		return "failed"
	case StatusDeleting:
		return "deleting"
	}
	return "unknown"
}
