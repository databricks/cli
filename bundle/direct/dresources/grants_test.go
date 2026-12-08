package dresources

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestGrantsUpdateReadsMissingRemoteState(t *testing.T) {
	tests := []struct {
		name       string
		withID     bool
		hasRemote  bool
		transient  bool
		readDenied bool
	}{
		{
			name: "first update reads existing assignments",
		},
		{
			name:      "read retries transient failures",
			transient: true,
		},
		{
			name:   "renamed parent uses resolved identity",
			withID: true,
		},
		{
			name:      "planned snapshot needs no extra read",
			hasRemote: true,
		},
		{
			name:       "failed read prevents grants update",
			readDenied: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			client := mocks.NewMockWorkspaceClient(t)
			resource := (&ResourceGrants{}).New(client.WorkspaceClient)
			remote := &GrantsState{
				SecurableType: "schema",
				FullName:      "main.resolved",
				EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: "bob", Privileges: []catalog.Privilege{catalog.PrivilegeManage}}},
			}
			entry := &PlanEntry{}
			if test.hasRemote {
				entry.RemoteState = remote
			} else {
				request := catalog.GetGrantRequest{SecurableType: remote.SecurableType, FullName: remote.FullName}
				if test.transient {
					client.GetMockGrantsAPI().EXPECT().Get(mock.Anything, request).
						Return(nil, &apierr.APIError{StatusCode: 504, ErrorCode: "TEMPORARILY_UNAVAILABLE"}).Once()
				}
				if test.readDenied {
					client.GetMockGrantsAPI().EXPECT().Get(mock.Anything, request).Return(nil, apierr.ErrPermissionDenied).Once()
				} else {
					client.GetMockGrantsAPI().EXPECT().Get(mock.Anything, request).
						Return(&catalog.GetPermissionsResponse{PrivilegeAssignments: remote.EmbeddedSlice}, nil).Once()
				}
			}
			if !test.readDenied {
				client.GetMockGrantsAPI().EXPECT().Update(ctx, catalog.UpdatePermissions{
					SecurableType: "schema",
					FullName:      "main.resolved",
					Changes: []catalog.PermissionsChange{
						{Principal: "alice", Add: []catalog.Privilege{catalog.PrivilegeUseSchema}, Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
						{Principal: "bob", Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}},
					},
				}).Return(&catalog.UpdatePermissionsResponse{}, nil).Once()
			}
			desired := &GrantsState{
				SecurableType: "schema",
				FullName:      "main.resolved",
				EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}}},
			}
			var err error
			if test.withID {
				var id string
				id, _, err = resource.DoUpdateWithID(ctx, "schema/main.old", desired, entry)
				assert.Equal(t, "schema/main.resolved", id)
			} else {
				_, err = resource.DoUpdate(ctx, "schema/main.resolved", desired, entry)
			}
			if test.readDenied {
				require.ErrorIs(t, err, apierr.ErrPermissionDenied)
				assert.Nil(t, entry.RemoteState)
			} else {
				require.NoError(t, err)
				assert.Equal(t, remote, entry.RemoteState)
			}
		})
	}
}

func TestGrantsHaveRevocations(test *testing.T) {
	tests := []struct {
		name     string
		desired  []catalog.PrivilegeAssignment
		remote   []catalog.PrivilegeAssignment
		expected bool
	}{
		{
			name: "adds grants to empty remote assignments",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
		},
		{
			name: "adds a principal",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
				{Principal: "bob", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
		},
		{
			name: "adds a privilege",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable, catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
		},
		{
			name: "matching assignments",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
		},
		{
			name: "removes a principal",
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			expected: true,
		},
		{
			name: "removes a privilege",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable, catalog.PrivilegeUseSchema}},
			},
			expected: true,
		},
		{
			name: "ALL_PRIVILEGES retains implied privileges",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable, catalog.PrivilegeUseSchema}},
			},
		},
		{
			name: "ALL_PRIVILEGES does not retain excluded privileges",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}},
			},
			expected: true,
		},
		{
			name: "downgrades ALL_PRIVILEGES",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
			expected: true,
		},
	}
	for _, testCase := range tests {
		test.Run(testCase.name, func(test *testing.T) {
			for _, format := range []struct {
				name  string
				saved bool
			}{
				{
					name: "in-memory",
				},
				{
					name:  "saved plan",
					saved: true,
				},
			} {
				test.Run(format.name, func(test *testing.T) {
					desired := structvar.NewStructVar(&GrantsState{EmbeddedSlice: testCase.desired}, nil)
					newState, err := desired.ToJSON()
					require.NoError(test, err)
					entry := &PlanEntry{
						NewState:    newState,
						RemoteState: &GrantsState{EmbeddedSlice: testCase.remote},
					}
					if format.saved {
						serialized, err := json.Marshal(entry)
						require.NoError(test, err)
						entry = &PlanEntry{}
						require.NoError(test, json.Unmarshal(serialized, entry))
					}
					revokes, err := GrantsHaveRevocations(entry)
					require.NoError(test, err)
					assert.Equal(test, testCase.expected, revokes)
				})
			}
		})
	}
}

func TestGrantsHaveRevocationsInvalidState(test *testing.T) {
	tests := []struct {
		name     string
		newState string
		remote   any
		wantErr  string
	}{
		{
			name:     "invalid desired state",
			newState: `{"__embed__":"invalid"}`,
			wantErr:  "reading desired grants for approval",
		},
		{
			name:     "unserializable remote state",
			newState: `{}`,
			remote:   make(chan int),
			wantErr:  "encoding remote grants for approval",
		},
		{
			name:     "invalid remote state",
			newState: `{}`,
			remote:   []string{"invalid"},
			wantErr:  "reading remote grants for approval",
		},
	}
	for _, testCase := range tests {
		test.Run(testCase.name, func(test *testing.T) {
			entry := &PlanEntry{
				NewState:    &structvar.StructVarJSON{Value: json.RawMessage(testCase.newState)},
				RemoteState: testCase.remote,
			}
			_, err := GrantsHaveRevocations(entry)
			assert.ErrorContains(test, err, testCase.wantErr)
		})
	}
}

func TestBuildGrantChanges(t *testing.T) {
	tests := []struct {
		name     string
		desired  []catalog.PrivilegeAssignment
		remote   map[string][]catalog.Privilege
		expected []catalog.PermissionsChange
	}{
		{
			name: "removes all other privileges for desired principal",
			desired: []catalog.PrivilegeAssignment{
				{
					Principal: "alice",
					Privileges: []catalog.Privilege{
						catalog.PrivilegeApplyTag,
						catalog.PrivilegeCreateTable,
					},
				},
			},
			expected: []catalog.PermissionsChange{
				{
					Principal: "alice",
					Add: []catalog.Privilege{
						catalog.PrivilegeApplyTag,
						catalog.PrivilegeCreateTable,
					},
					Remove: []catalog.Privilege{
						catalog.PrivilegeAllPrivileges,
					},
				},
			},
		},
		{
			name: "skips ALL_PRIVILEGES removal when granting ALL_PRIVILEGES",
			desired: []catalog.PrivilegeAssignment{
				{
					Principal: "alice",
					Privileges: []catalog.Privilege{
						catalog.PrivilegeAllPrivileges,
					},
				},
			},
			remote: map[string][]catalog.Privilege{
				"bob": {catalog.PrivilegeAllPrivileges},
			},
			expected: []catalog.PermissionsChange{
				{
					Principal: "alice",
					Add: []catalog.Privilege{
						catalog.PrivilegeAllPrivileges,
					},
				},
				{
					Principal: "bob",
					Remove: []catalog.Privilege{
						catalog.PrivilegeAllPrivileges,
					},
				},
			},
		},
		{
			// ALL_PRIVILEGES stays granted, so MANAGE (which it does not imply and
			// which its removal would not clear) must be revoked by name.
			name: "revokes excluded privilege dropped while keeping ALL_PRIVILEGES",
			desired: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges},
				},
			},
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
			},
			expected: []catalog.PermissionsChange{
				{
					Principal: "alice",
					Add:       []catalog.Privilege{catalog.PrivilegeAllPrivileges},
					Remove:    []catalog.Privilege{catalog.PrivilegeManage},
				},
			},
		},
		{
			// Removing a principal that holds MANAGE: ALL_PRIVILEGES removal clears
			// everything it implies, and MANAGE (which it does not imply) is revoked
			// by name so the principal is fully removed instead of lingering.
			name: "revokes excluded privilege of a removed principal",
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
			},
			expected: []catalog.PermissionsChange{
				{
					Principal: "alice",
					Remove:    []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
				},
			},
		},
		{
			// Downgrading a principal off ALL_PRIVILEGES: MANAGE must be revoked by
			// name too, since removing ALL_PRIVILEGES does not clear it.
			name: "revokes excluded privilege when downgrading off ALL_PRIVILEGES",
			desired: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeSelect},
				},
			},
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
			},
			expected: []catalog.PermissionsChange{
				{
					Principal: "alice",
					Add:       []catalog.Privilege{catalog.PrivilegeSelect},
					Remove:    []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, buildGrantChanges(tt.desired, tt.remote))
		})
	}
}

// Calls through the adapter so the optional-method wiring is covered too.
func TestGrantsIsEmptyState(t *testing.T) {
	tests := []struct {
		name     string
		state    *GrantsState
		expected bool
	}{
		{
			name:     "empty grants list",
			state:    &GrantsState{SecurableType: "schema", EmbeddedSlice: []catalog.PrivilegeAssignment{}},
			expected: true,
		},
		{
			name:     "unset grants list",
			state:    &GrantsState{SecurableType: "schema"},
			expected: true,
		},
		{
			name: "one assignment",
			state: &GrantsState{
				SecurableType: "schema",
				EmbeddedSlice: []catalog.PrivilegeAssignment{
					{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeSelect}},
				},
			},
			expected: false,
		},
	}

	adapter, err := NewAdapter(SupportedResources["schemas.grants"], "schemas.grants", nil)
	require.NoError(t, err)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			empty, err := adapter.IsEmptyState(tt.state)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, empty)
		})
	}
}

// Resources without IsEmptyState are never treated as empty.
func TestIsEmptyStateNotImplemented(t *testing.T) {
	adapter, err := NewAdapter(SupportedResources["schemas"], "schemas", nil)
	require.NoError(t, err)

	empty, err := adapter.IsEmptyState(&catalog.CreateSchema{Name: "myschema"})
	require.NoError(t, err)
	assert.False(t, empty)
}

func TestGrantsIDFromState(t *testing.T) {
	tests := []struct {
		resourceType string
		state        any
		id           string
	}{
		{
			resourceType: "schemas.grants",
			state:        &GrantsState{SecurableType: "schema", FullName: "main.foo"},
			id:           "schema/main.foo",
		},
		{
			resourceType: "catalogs.grants",
			state:        &GrantsState{SecurableType: "catalog", FullName: "main"},
			id:           "catalog/main",
		},
	}
	for _, tt := range tests {
		t.Run(tt.resourceType, func(t *testing.T) {
			adapter, err := NewAdapter(SupportedResources[tt.resourceType], tt.resourceType, nil)
			require.NoError(t, err)
			id, err := adapter.IDFromState(tt.state)
			require.NoError(t, err)
			assert.Equal(t, tt.id, id)
		})
	}
}

func TestResourcesWithoutCreateRejectDestructiveLifecycle(t *testing.T) {
	tests := []struct {
		name         string
		resourceType string
		internalID   string
		wantErr      string
	}{
		{
			name:         "rejects destructive resources",
			resourceType: "schemas",
			wantErr:      "resources without DoCreate cannot implement DoDelete or configure internal_id_field",
		},
		{
			name:         "rejects internal IDs",
			resourceType: "schemas.grants",
			internalID:   "full_name",
			wantErr:      "resources without DoCreate cannot implement DoDelete or configure internal_id_field",
		},
		{
			name:         "accepts grants",
			resourceType: "schemas.grants",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter, err := NewAdapter(SupportedResources[test.resourceType], test.resourceType, nil)
			require.NoError(t, err)
			adapter.doCreate = nil
			resourceConfig := *adapter.resourceConfig
			resourceConfig.InternalIDField = test.internalID
			adapter.resourceConfig = &resourceConfig
			err = adapter.validate()
			if test.wantErr != "" {
				assert.EqualError(t, err, test.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestNormalizeAssignments(t *testing.T) {
	tests := []struct {
		name     string
		input    []catalog.PrivilegeAssignment
		expected []catalog.PrivilegeAssignment
	}{
		{
			name: "sorts privileges",
			input: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema, catalog.PrivilegeApplyTag}},
			},
			expected: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeApplyTag, catalog.PrivilegeUseSchema}},
			},
		},
		{
			// Regression test for #6030: ALL_PRIVILEGES implies every concrete
			// privilege, so a principal holding it collapses to just
			// ALL_PRIVILEGES. Applied to both config and remote, this stops the
			// backend's extra concrete privileges from showing as drift.
			name: "collapses ALL_PRIVILEGES with concrete privileges",
			input: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseCatalog, catalog.PrivilegeAllPrivileges, catalog.PrivilegeCreateSchema}},
			},
			expected: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
		},
		{
			// ALL_PRIVILEGES does not imply MANAGE, READ_METADATA, EXTERNAL_USE_SCHEMA
			// or EXTERNAL_USE_LOCATION, so all four must survive the collapse instead
			// of being dropped alongside the concrete privileges (e.g. USE_CATALOG).
			name: "keeps privileges not implied by ALL_PRIVILEGES",
			input: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{
					catalog.PrivilegeUseCatalog,
					catalog.PrivilegeManage,
					catalog.PrivilegeReadMetadata,
					catalog.PrivilegeExternalUseSchema,
					catalog.PrivilegeExternalUseLocation,
					catalog.PrivilegeAllPrivileges,
				}},
			},
			expected: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{
					catalog.PrivilegeAllPrivileges,
					catalog.PrivilegeExternalUseLocation,
					catalog.PrivilegeExternalUseSchema,
					catalog.PrivilegeManage,
					catalog.PrivilegeReadMetadata,
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			normalizeAssignments(tt.input)
			assert.Equal(t, tt.expected, tt.input)
		})
	}
}
