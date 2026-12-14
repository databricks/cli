package dresources

import "context"

type defaultWarehouseIdType struct{}

// WithDefaultWarehouseId attaches the bundle's default SQL warehouse ID (bundle.default_warehouse_id)
// for resources that run SQL statements. It is ambient compute, like the auth configuration and
// [WithCurrentUser], rather than part of the resource ID: changing the warehouse does not change
// the identity of resources it is used for, and a precomputed plan (deploy --plan) is applied with
// the warehouse of the invocation that applies it.
//
// DeploymentBundle.CalculatePlan attaches it from the config it plans; callers that plan without
// config (destroy) or apply a plan attach it themselves.
func WithDefaultWarehouseId(ctx context.Context, warehouseId string) context.Context {
	return context.WithValue(ctx, defaultWarehouseIdType{}, warehouseId)
}

// DefaultWarehouseId returns the warehouse ID attached by [WithDefaultWarehouseId], or "" if none.
func DefaultWarehouseId(ctx context.Context) string {
	warehouseId, _ := ctx.Value(defaultWarehouseIdType{}).(string)
	return warehouseId
}
