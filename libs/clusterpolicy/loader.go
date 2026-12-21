package clusterpolicy

import (
	"context"
	"fmt"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/compute"
)

// LookupError wraps a failure to read or parse the policy with the given ID.
type LookupError struct {
	PolicyID string
	Err      error
}

func (e *LookupError) Error() string {
	return fmt.Sprintf("reading cluster policy %s: %v", e.PolicyID, e.Err)
}

func (e *LookupError) Unwrap() error { return e.Err }

// Loader reads policy definitions by ID and caches both definitions and failures for
// its lifetime, so one loader serves a single operation against one workspace. It is safe
// for concurrent use: the planner reads policies from parallel goroutines, and each policy
// is read once without holding up reads of the others.
type Loader struct {
	api compute.ClusterPoliciesInterface
	mu  sync.Mutex
	// definitions maps a policy ID to a function that reads the policy on its first call.
	definitions map[string]func() (Definition, error)
}

func NewLoader(api compute.ClusterPoliciesInterface) *Loader {
	return &Loader{api: api, definitions: make(map[string]func() (Definition, error))}
}

// Get returns the effective definition of a policy, including policy-family overrides.
// Failures are returned as *LookupError.
func (l *Loader) Get(ctx context.Context, policyID string) (Definition, error) {
	l.mu.Lock()
	read, ok := l.definitions[policyID]
	if !ok {
		read = sync.OnceValues(func() (Definition, error) {
			return l.read(ctx, policyID)
		})
		l.definitions[policyID] = read
	}
	l.mu.Unlock()
	return read()
}

func (l *Loader) read(ctx context.Context, policyID string) (Definition, error) {
	policy, err := l.api.GetByPolicyId(ctx, policyID)
	if err != nil {
		return nil, &LookupError{PolicyID: policyID, Err: err}
	}
	rules, err := ParseDefinition(policy.Definition)
	if err != nil {
		return nil, &LookupError{PolicyID: policyID, Err: err}
	}
	return rules, nil
}
