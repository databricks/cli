// Package resources is a stand-in for bundle/direct/dresources in checkprogress's tests.
package resources

import "context"

func Progress(ctx context.Context, id string, state any, step string) {}

type WidgetState struct{ Name string }

type ResourceWidget struct{}

func (r *ResourceWidget) DoCreate(ctx context.Context, config *WidgetState) (string, any, error) {
	Progress(ctx, "w", config, "good")
	Progress(ctx, "w", *config, "wrong type")
	r.helper(ctx, config)
	return "", nil, nil
}

func (r *ResourceWidget) helper(ctx context.Context, config *WidgetState) {
	func() { Progress(ctx, "w", config, "good, in a closure") }()
}

type notAResource struct{}

func (notAResource) step(ctx context.Context, config *WidgetState) {
	Progress(ctx, "w", config, "no DoCreate")
}

func free(ctx context.Context, config *WidgetState) {
	Progress(ctx, "w", config, "not a method")
}
