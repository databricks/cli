package sdkgo

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// policy and listPolicies stand in for a list response of sdk-go and its items.
type policy struct {
	ID   *string
	Name *string
}

type listPolicies struct {
	Policies []policy
}

func policies(resp *listPolicies) []policy {
	return resp.Policies
}

func TestPageYieldsTheItems(t *testing.T) {
	resp := &listPolicies{Policies: []policy{{ID: new("1")}, {ID: new("2")}}}
	var ids []string
	for item, err := range Page(resp, nil, policies) {
		require.NoError(t, err)
		ids = append(ids, *item.ID)
	}
	assert.Equal(t, []string{"1", "2"}, ids)
}

func TestPageYieldsTheError(t *testing.T) {
	failed := errors.New("list failed")
	var errs []error
	for item, err := range Page(nil, failed, policies) {
		assert.Nil(t, item)
		errs = append(errs, err)
	}
	assert.Equal(t, []error{failed}, errs)
}

func TestPageStops(t *testing.T) {
	resp := &listPolicies{Policies: []policy{{ID: new("1")}, {ID: new("2")}}}
	n := 0
	for _, err := range Page(resp, nil, policies) {
		require.NoError(t, err)
		n++
		break
	}
	assert.Equal(t, 1, n)
}

func policyName(p *policy) *string { return p.Name }

func policyID(p *policy) *string { return p.ID }

// listOf returns a list function that yields items, and records the User-Agent of the
// context that it was called with.
func listOf(
	userAgent *string,
	items ...policy,
) func(context.Context) iter.Seq2[*policy, error] {
	return func(ctx context.Context) iter.Seq2[*policy, error] {
		*userAgent = useragent.FromContext(ctx)
		return Page(&listPolicies{Policies: items}, nil, policies)
	}
}

func TestWithPaginationUserAgent(t *testing.T) {
	ctx := WithPaginationUserAgent(t.Context())
	assert.Contains(t, useragent.FromContext(ctx), "sdk-feature/pagination")

	// The classic SDK's map methods call their list method, so a prompt's list sends
	// both segments, in this order.
	ctx = useragent.InContext(t.Context(), "sdk-feature", "name-to-id")
	ctx = WithPaginationUserAgent(ctx)
	assert.Contains(t, useragent.FromContext(ctx), "sdk-feature/name-to-id sdk-feature/pagination")
}

func TestSCIMFirstPage(t *testing.T) {
	testCases := []struct {
		name       string
		startIndex *int64
		count      *int64
		wantCount  int64
	}{
		{
			name:      "unset",
			wantCount: 10000,
		},
		{
			name:       "start index and zero count",
			startIndex: new(int64(3)),
			count:      new(int64(0)),
			wantCount:  10000,
		},
		{
			name:       "count",
			startIndex: new(int64(3)),
			count:      new(int64(2)),
			wantCount:  2,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			startIndex, count := tc.startIndex, tc.count
			SCIMFirstPage(&startIndex, &count)
			require.NotNil(t, startIndex)
			require.NotNil(t, count)
			assert.Equal(t, int64(1), *startIndex)
			assert.Equal(t, tc.wantCount, *count)
		})
	}
}

func TestNameToIDMap(t *testing.T) {
	var userAgent string
	list := listOf(&userAgent,
		policy{ID: new("1"), Name: new("a")},
		policy{ID: new("2"), Name: new("b")},
		policy{ID: new("3")},
		policy{Name: new("c")},
	)
	got, err := NameToIDMap(t.Context(), list, policyName, policyID, "Name")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"a": "1", "b": "2", "": "3", "c": ""}, got)
	assert.Contains(t, userAgent, "sdk-feature/name-to-id")
}

// job stands in for an item of sdk-go whose id is an int64, as a job's job_id is.
type job struct {
	ID   *int64
	Name *string
}

func jobName(j *job) *string { return j.Name }

func jobID(j *job) *int64 { return j.ID }

// TestNameToIDMapWritesAnInt64ID checks that an int64 id reads as the text that
// cmdio.Select shows for the int64 of a classic map, the zero of a missing one included.
func TestNameToIDMapWritesAnInt64ID(t *testing.T) {
	jobs := []job{
		{ID: new(int64(123)), Name: new("a")},
		{ID: new(int64(-4)), Name: new("b")},
		{ID: new(int64(9007199254740993)), Name: new("c")},
		{Name: new("d")},
	}
	list := func(context.Context) iter.Seq2[*job, error] {
		return Page(&jobs, nil, func(j *[]job) []job { return *j })
	}
	got, err := NameToIDMap(t.Context(), list, jobName, jobID, "Settings.Name")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"a": "123",
		"b": "-4",
		"c": "9007199254740993",
		"d": "0",
	}, got)
}

func TestNameToIDMapFailsOnADuplicateName(t *testing.T) {
	var userAgent string
	list := listOf(&userAgent,
		policy{ID: new("1"), Name: new("a")},
		policy{ID: new("2"), Name: new("a")},
	)
	_, err := NameToIDMap(t.Context(), list, policyName, policyID, "Name")
	assert.EqualError(t, err, "duplicate .Name: a")
}

func TestNameToIDMapReturnsTheListError(t *testing.T) {
	failed := errors.New("list failed")
	list := func(context.Context) iter.Seq2[*policy, error] {
		return Page[listPolicies](nil, failed, policies)
	}
	_, err := NameToIDMap(t.Context(), list, policyName, policyID, "Name")
	assert.ErrorIs(t, err, failed)
}
