// Package retries stands in for the SDK's retries package in checkwaits's tests.
package retries

import (
	"context"
	"time"
)

type Err struct{}

func Continues(msg string) *Err { return nil }

func Poll[T any](ctx context.Context, timeout time.Duration, fn func() (*T, *Err)) (*T, error) {
	return nil, nil
}
