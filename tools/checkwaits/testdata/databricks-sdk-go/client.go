// Package databricks stands in for the SDK's client in checkwaits's tests: a function that takes a
// *WorkspaceClient counts as a request.
package databricks

type WorkspaceClient struct{}

// Create stands in for a request.
func Create(w *WorkspaceClient) {}

// WaitReady stands in for a wait: its name starts with Wait.
func WaitReady() {}

// WaitReadyErr stands in for a wait that returns an error.
func WaitReadyErr() error { return nil }
