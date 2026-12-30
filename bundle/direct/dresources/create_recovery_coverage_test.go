package dresources

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createRecoveryOptOut lists the resources whose DoCreate does not recover from a failed create
// request, with the reason. TestCreateRecoveryCoverage fails for a resource that neither recovers
// nor is listed here, and for a listed resource that recovers.
//
// A resource recovers in one of five ways:
//   - its create is idempotent (a PUT, or a set of the desired value), so DoCreate wraps the error
//     with retrySafe and DeploymentUnit.Create repeats the request;
//   - its create request carries an idempotency token, so DoCreate repeats it with the same token
//     (repeatTokenCreate, createRepeatsWithToken);
//   - the bundle chooses its name and the API keeps it unique, so DoCreate calls recoverCreate,
//     which looks the resource up by name and uses it if it was created after the first request;
//   - the create request marks the resource as this deploy's (jobs and pipelines carry the
//     deployment history version), so DoCreate calls recoverStampedCreate, which looks it up by name
//     and that mark;
//   - its config has a create_time_field, so DoCreate returns the error and the framework looks it
//     up by name and binds it (see DeploymentUnit.Create in bundle/direct/apply.go).
//
// None works for an unstamped resource whose id the backend assigns, unless the create request
// takes an idempotency token, or for one whose read response has no create time: a resource found
// by name could then predate the deploy, and taking it over would let two bundles share it.
var createRecoveryOptOut = map[string]string{
	"clusters":         "the backend assigns the cluster id, names are not unique, and the create request takes no idempotency token",
	"sql_warehouses":   "the backend assigns the warehouse id, and the create request takes no idempotency token",
	"instance_pools":   "the backend assigns the pool id, and the create request takes no idempotency token",
	"alerts":           "the backend assigns the alert id, display names are not unique, and the create request takes no idempotency token",
	"genie_spaces":     "the backend assigns the space id, titles are not unique, and the create request takes no idempotency token",
	"feature_specs":    "the read response has no create time",
	"secret_scopes":    "the read response has no create time",
	"quality_monitors": "the read response has no create time",

	"data_quality_monitors":  "the read response has no create time",
	"vector_search_indexes":  "the read response has no create time",
	"synced_database_tables": "the read response has no create time; the Unity Catalog table it registers would have to be read for one",

	"internal_immutable_snapshots": "the snapshot is an immutable upload, and it is not known whether a second upload to the same path is accepted",

	// Candidates: these could recover, each with a change of its own.
	"genie_agents":       "candidate: the backend assigns the agent id when omitted; recovery with an explicitly supplied id is not implemented",
	"experiments":        "candidate: experiment names are unique and the read response has creation_time, but libs/testserver has neither get-by-name nor creation_time",
	"models":             "candidate: model names are unique and the read response has creation_timestamp, but libs/testserver does not set it",
	"postgres_data_apis": "candidate: a database has one Data API, but the read response takes its spec from the status, which can be empty while it is being enabled, so a recovered Data API needs a wait the create operation would otherwise do",
}

// createRepeatsWithToken lists the resources whose create request carries an idempotency token
// minted once per DoCreate (repeatTokenCreate). They recover by sending the request again with the
// same token, which the backend answers with what the first request created, so a resend is not a
// second resource. Their own tests check that one run or set results.
var createRepeatsWithToken = map[string]bool{
	"job_runs":             true,
	"materialization_sets": true,
}

// createRecoveryNoCreatorCheck lists the resources that recover with recoverCreate but cannot check
// who created the resource they find, with the reason. Such a resource takes a resource that
// another principal created under the same name within the create-time window.
// TestCreateRecoveryRejectsResourceOfAnotherPrincipal fails for a resource that takes another
// principal's resource and is not listed here, and for a listed resource that does not.
var createRecoveryNoCreatorCheck = map[string]string{
	"dashboards":             "the read response does not name the creator",
	"postgres_branches":      "the read response does not name the creator",
	"postgres_endpoints":     "the read response does not name the creator",
	"postgres_roles":         "the read response does not name the creator",
	"postgres_databases":     "the read response does not name the creator",
	"postgres_synced_tables": "the read response does not name the creator; the Unity Catalog table it registers would have to be read for it",
}

// createRecoveryStamped lists the resources that recover with recoverStampedCreate, which finds
// only a resource carrying this deploy's deployment history stamp and checks no creator: another
// principal's resource carries its own deployment's stamp. The other principal in
// TestCreateRecoveryRejectsResourceOfAnotherPrincipal creates from the same state, stamp included,
// so the deploy takes its resource; the test fails for a listed resource that does not.
var createRecoveryStamped = map[string]string{
	"jobs":      "found by the deployment history stamp",
	"pipelines": "found by the deployment history stamp",
}

// createRecoveryGuestCannotCreate lists the resources that another principal cannot create from the
// test's state, so there is no resource of theirs for DoCreate to take.
// TestCreateRecoveryRejectsResourceOfAnotherPrincipal fails for a listed resource that the other
// principal can create.
var createRecoveryGuestCannotCreate = map[string]string{
	"jobs.permissions":      "the state names the job's owner, and only a workspace admin can change it",
	"pipelines.permissions": "the pipeline is the test identity's, and the other principal cannot manage it",
	"zero_ops_agents":       "run_as.user_name must be the caller, and the state names the test identity",
}

// mutatingRequest is the method and path of a request that is not a read.
type mutatingRequest struct {
	method string
	path   string
}

// idSegment matches a path segment that holds an id the backend assigned, such as a job id or a
// UUID: those differ between the test servers.
var idSegment = regexp.MustCompile(`/[0-9a-f-]*[0-9][0-9a-f-]*(/|$)`)

// withoutIDs returns the request with the ids in its path replaced by a placeholder.
func (r mutatingRequest) withoutIDs() mutatingRequest {
	return mutatingRequest{r.method, idSegment.ReplaceAllString(r.path, "/{id}$1")}
}

// faultTransport records the mutating requests sent once armed, and fails the one at index failAt
// with a 504 that carries an empty message, as the gateway's timeouts do. With applied, the request
// reaches the server first, so its effect is kept.
type faultTransport struct {
	mu       sync.Mutex
	armed    bool
	failAt   int
	applied  bool
	injected *mutatingRequest
	// lost is the response body the server sent to the injected request when it was applied.
	lost     []byte
	requests []mutatingRequest
}

func (f *faultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	inject := false
	if req.Method != http.MethodGet {
		f.mu.Lock()
		if f.armed {
			r := mutatingRequest{req.Method, req.URL.Path}
			inject = len(f.requests) == f.failAt
			if inject {
				f.injected = &r
			}
			f.requests = append(f.requests, r)
		}
		f.mu.Unlock()
	}
	if !inject {
		return http.DefaultTransport.RoundTrip(req)
	}
	if f.applied {
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		f.mu.Lock()
		f.lost = body
		f.mu.Unlock()
	}
	return &http.Response{
		StatusCode: http.StatusGatewayTimeout,
		Status:     "504 Gateway Timeout",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error_code": "DEADLINE_EXCEEDED", "message": ""}`)),
		Request:    req,
	}, nil
}

// arm starts recording, and failing the request at index failAt if it is not negative.
func (f *faultTransport) arm(failAt int, applied bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.armed = true
	f.failAt = failAt
	f.applied = applied
}

func (f *faultTransport) recorded() []mutatingRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// newFaultClient returns a client for a new test server that sends its requests through the
// returned transport.
func newFaultClient(t *testing.T) (*databricks.WorkspaceClient, *faultTransport) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	transport := &faultTransport{}
	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:               server.URL,
		Token:              "testtoken",
		RateLimitPerSecond: math.MaxInt,
		HTTPTransport:      transport,
	})
	require.NoError(t, err)
	return client, transport
}

// newGuestClient returns a client for the test server behind client that acts as another
// principal in the same workspace: the as-test-sp guest of libs/testserver.
func newGuestClient(t *testing.T, client *databricks.WorkspaceClient) *databricks.WorkspaceClient {
	guest, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:               client.Config.Host,
		Token:              testserver.GuestServicePrincipalTokenPrefix + client.Config.Token,
		RateLimitPerSecond: math.MaxInt,
	})
	require.NoError(t, err)
	return guest
}

// doCreateLikeApply calls DoCreate and, like DeploymentUnit.Create in bundle/direct/apply.go,
// repeats it while IsRetrySafe. repeated reports whether it did.
func doCreateLikeApply(ctx context.Context, adapter *Adapter, state any) (id string, repeated bool, err error) {
	id, err = retry.With(ctx, func(ctx context.Context, err error) bool {
		safe := IsRetrySafe(ctx, err)
		repeated = repeated || safe
		return safe
	}, func(ctx context.Context) (string, error) {
		id, _, err := adapter.DoCreate(ctx, state)
		return id, err
	})
	return id, repeated, UnwrapRetrySafe(err)
}

// withPlannedName attaches state's name to ctx as the one job or pipeline of the plan, as
// DeploymentBundle.Apply does for a deploy.
func withPlannedName(ctx context.Context, state any) context.Context {
	names := NewPlannedNames()
	switch v := state.(type) {
	case *jobs.JobSettings:
		names.Add("jobs", v.Name, true)
	case *PipelineState:
		names.Add("pipelines", v.Name, true)
	}
	return WithPlannedNames(ctx, names)
}

// TestCreateRecoveryCoverage checks that every resource's DoCreate, run as the deploy runs it,
// succeeds when its create request fails with a 504, both when the backend applied the request and
// when it did not. A resource that cannot recover goes in createRecoveryOptOut with the reason.
func TestCreateRecoveryCoverage(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		t.Run(resourceType, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)

			// Find the create request: the first mutating request a successful DoCreate sends. DoCreate
			// may send it more than once on its way to success (a dashboard's is repeated after
			// creating its folder), so fail the last of them: the one the backend applies.
			client, transport := newFaultClient(t)
			adapter, err := NewAdapter(resource, resourceType, client)
			require.NoError(t, err)
			state := prepareTestState(t, resourceType, adapter, client)
			ctx = withPlannedName(ctx, state)
			transport.arm(-1, false)
			_, _, err = adapter.DoCreate(ctx, state)
			require.NoError(t, err)
			requests := transport.recorded()
			require.NotEmpty(t, requests, "DoCreate sent no mutating request")
			createReq := requests[0]
			failAt, occurrences := 0, 0
			for i, req := range requests {
				if req == createReq {
					failAt = i
					occurrences++
				}
			}

			for _, applied := range []bool{true, false} {
				name := "applied"
				if !applied {
					name = "not_applied"
				}
				t.Run(name, func(t *testing.T) {
					client, transport := newFaultClient(t)
					adapter, err := NewAdapter(resource, resourceType, client)
					require.NoError(t, err)
					state := prepareTestState(t, resourceType, adapter, client)
					transport.arm(failAt, applied)
					start := time.Now()
					id, repeated, err := doCreateLikeApply(ctx, adapter, state)
					require.NotNil(t, transport.injected, "DoCreate sent fewer mutating requests than on success")
					require.Equal(t, createReq.withoutIDs(), transport.injected.withoutIDs(), "DoCreate sent other requests than on success")

					if adapter.ResourceConfig().CreateTimeField != "" {
						apiErr, isAPIErr := errors.AsType[*apierr.APIError](err)
						require.True(t, isAPIErr && apiErr.StatusCode == http.StatusGatewayTimeout,
							"%s is recovered by the framework, which needs DoCreate to return the failed %s %s (got %v)", resourceType, createReq.method, createReq.path, err)
						// The framework's lookup (DeploymentUnit.Create): the resource is read at its
						// name, and one the request created is taken as this deployment's.
						remote, readErr := adapter.DoRead(ctx, adapter.Name(state))
						if !applied {
							require.True(t, apierr.IsMissing(readErr), "%s: reading a resource the request did not create: %v", resourceType, readErr)
							return
						}
						require.NoError(t, readErr)
						require.NoError(t, adapter.CheckCreated(ctx, adapter.Name(state), remote, start, err), "%s: the create_time_field or creator_field of the created resource", resourceType)
						return
					}
					if reason, ok := createRecoveryOptOut[resourceType]; ok {
						apiErr, isAPIErr := errors.AsType[*apierr.APIError](err)
						require.True(t, isAPIErr && apiErr.StatusCode == http.StatusGatewayTimeout,
							"%s recovers from a failed %s %s or fails for another reason (%v); if it recovers, remove it from createRecoveryOptOut (%s)", resourceType, createReq.method, createReq.path, err, reason)
						return
					}
					require.NoError(t, err, "%s does not recover from a failed %s %s; call recoverCreate in DoCreate, or add it to createRecoveryOptOut with the reason", resourceType, createReq.method, createReq.path)
					remote, err := adapter.DoRead(ctx, id)
					require.NoError(t, err)
					require.NotNil(t, remote)

					if applied && !repeated && !createRepeatsWithToken[resourceType] {
						// The resource exists, so the recovery must find it rather than send the request
						// again, which for a backend-assigned id would create a second one.
						sent := 0
						for _, req := range transport.recorded() {
							if req == *transport.injected {
								sent++
							}
						}
						assert.Equal(t, occurrences, sent, "%s sent %s %s again after the backend applied it", resourceType, createReq.method, createReq.path)
					}
				})
			}
		})
	}
}

// TestCreateRecoveryRejectsResourceOfAnotherPrincipal checks that a failed create request does not
// make DoCreate take a resource that another principal created under the same name just before:
// the create request fails with a 504 that the backend did not apply, so the deployment created
// nothing. A resource whose read response does not name the creator cannot tell and goes in
// createRecoveryNoCreatorCheck with the reason.
func TestCreateRecoveryRejectsResourceOfAnotherPrincipal(t *testing.T) {
	for resourceType, resource := range SupportedResources {
		if _, ok := createRecoveryOptOut[resourceType]; ok {
			continue
		}
		t.Run(resourceType, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)
			client, transport := newFaultClient(t)
			adapter, err := NewAdapter(resource, resourceType, client)
			require.NoError(t, err)
			state := prepareTestState(t, resourceType, adapter, client)
			ctx = withPlannedName(ctx, state)

			// Another principal creates the resource.
			guestAdapter, err := NewAdapter(resource, resourceType, newGuestClient(t, client))
			require.NoError(t, err)
			_, _, err = guestAdapter.DoCreate(ctx, state)
			if reason, ok := createRecoveryGuestCannotCreate[resourceType]; ok {
				require.Error(t, err, "another principal creates %s; remove it from createRecoveryGuestCannotCreate (%s)", resourceType, reason)
				return
			}
			require.NoError(t, err)

			transport.arm(0, false)
			start := time.Now()
			_, repeated, err := doCreateLikeApply(ctx, adapter, state)
			if adapter.ResourceConfig().CreateTimeField != "" && transport.injected != nil {
				// Recovered by the framework (DeploymentUnit.Create): DoCreate returns the 504, and the
				// resource at the name, the other principal's, goes through the framework's check.
				apiErr, isAPIErr := errors.AsType[*apierr.APIError](err)
				require.True(t, isAPIErr && apiErr.StatusCode == http.StatusGatewayTimeout, "%s is recovered by the framework, which needs DoCreate to return the failed create request (got %v)", resourceType, err)
				remote, readErr := adapter.DoRead(ctx, adapter.Name(state))
				require.NoError(t, readErr)
				err = adapter.CheckCreated(ctx, adapter.Name(state), remote, start, err)
			}
			if repeated || transport.injected == nil {
				// An idempotent create sets the desired value whoever set it before, and sends no
				// request when the value is already set.
				return
			}
			if createRepeatsWithToken[resourceType] {
				// The repeat carries this deploy's idempotency token, which the other principal's
				// create did not use, so it creates this deploy's own resource.
				require.NoError(t, err)
				return
			}
			if reason, ok := createRecoveryStamped[resourceType]; ok {
				require.NoError(t, err, "%s does not take a resource carrying its stamp; remove it from createRecoveryStamped (%s)", resourceType, reason)
				return
			}
			if reason, ok := createRecoveryNoCreatorCheck[resourceType]; ok {
				require.NoError(t, err, "%s does not take a resource another principal created; remove it from createRecoveryNoCreatorCheck (%s)", resourceType, reason)
				return
			}
			require.Error(t, err, "%s takes a resource that another principal created; set createdBy in its createRecovery or creator_field in its config, or add it to createRecoveryNoCreatorCheck with the reason", resourceType)
			require.ErrorContains(t, err, "exists but was created by "+testserver.TestUserSP.UserName+", not by the deploying identity "+testserver.TestUser.UserName)
		})
	}
}
