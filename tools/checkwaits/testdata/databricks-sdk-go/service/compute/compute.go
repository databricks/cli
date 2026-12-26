// Package compute stands in for an SDK service package in checkwaits's tests.
package compute

import "time"

type ClustersAPI struct{}

// Create stands in for a request that returns a waiter.
func (a *ClustersAPI) Create() (*WaitGetClusterRunning, error) { return nil, nil }

func (a *ClustersAPI) Get() error { return nil }

func (a *ClustersAPI) WaitGetClusterRunning() error { return nil }

type WaitGetClusterRunning struct{}

func (w *WaitGetClusterRunning) GetWithTimeout(timeout time.Duration) error { return nil }

type LibrariesAPI struct{}

func (a *LibrariesAPI) ClusterStatusByClusterId() error { return nil }

// CreateAndWait stands in for a request and the wait for it in one call.
func (a *ClustersAPI) CreateAndWait() error { return nil }
