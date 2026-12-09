package dresources

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGrantsUpdateUsesRemoteState(t *testing.T) {
	tests := []struct {
		name    string
		withID  bool
		addOnly bool
	}{
		{
			name:   "renamed parent uses the supplied snapshot",
			withID: true,
		},
		{
			name: "planned snapshot needs no extra read",
		},
		{
			name:    "late snapshot cannot revoke unapproved grants",
			addOnly: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			client := mocks.NewMockWorkspaceClient(t)
			resource := (&ResourceGrants{}).New(client.WorkspaceClient)
			remote := &GrantsState{
				SecurableType: "schema",
				FullName:      "main.resolved",
				EmbeddedSlice: []catalog.PrivilegeAssignment{
					{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeManage}},
					{Principal: "bob", Privileges: []catalog.Privilege{catalog.PrivilegeManage}},
				},
			}
			entry := &PlanEntry{RemoteState: remote, AddOnly: test.addOnly}
			changes := []catalog.PermissionsChange{
				{Principal: "alice", Add: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			}
			if !test.addOnly {
				changes[0].Remove = []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}
				changes = append(changes, catalog.PermissionsChange{Principal: "bob", Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}})
			}
			client.GetMockGrantsAPI().EXPECT().Update(ctx, catalog.UpdatePermissions{
				SecurableType: "schema",
				FullName:      "main.resolved",
				Changes:       changes,
			}).Return(&catalog.UpdatePermissionsResponse{}, nil).Once()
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
			require.NoError(t, err)
			assert.Equal(t, remote, entry.RemoteState)
		})
	}
}

func TestGrantsRevocations(test *testing.T) {
	tests := []struct {
		name     string
		desired  []catalog.PrivilegeAssignment
		remote   []catalog.PrivilegeAssignment
		addOnly  bool
		expected []catalog.PrivilegeAssignment
	}{
		{
			name: "add-only keeps extra principals and configured privileges",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage}},
				{Principal: "bob", Privileges: []catalog.Privilege{catalog.PrivilegeManage}},
			},
			addOnly: true,
		},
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
			name: "ignores empty remote principal like PATCH",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable}},
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
		},
		{
			name: "removes an empty remote assignment without privilege loss",
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice"},
			},
		},
		{
			name: "removes a principal",
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			expected: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema},
				},
			},
		},
		{
			name: "removes a privilege",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable, catalog.PrivilegeUseSchema}},
			},
			expected: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable},
				},
			},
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
			expected: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeManage},
				},
			},
		},
		{
			name: "downgrades ALL_PRIVILEGES",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
			expected: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges},
				},
			},
		},
		{
			name: "sorts principals and net losses without listing re-added privileges",
			desired: []catalog.PrivilegeAssignment{
				{
					Principal:  "bob",
					Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema},
				},
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeSelect},
				},
			},
			remote: []catalog.PrivilegeAssignment{
				{
					Principal:  "bob",
					Privileges: []catalog.Privilege{catalog.PrivilegeCreateTable, catalog.PrivilegeUseSchema, catalog.PrivilegeCreateFunction},
				},
				{
					Principal:  "charlie",
					Privileges: []catalog.Privilege{catalog.PrivilegeManage, catalog.PrivilegeAllPrivileges},
				},
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema, catalog.PrivilegeSelect},
				},
			},
			expected: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema},
				},
				{
					Principal:  "bob",
					Privileges: []catalog.Privilege{catalog.PrivilegeCreateFunction, catalog.PrivilegeCreateTable},
				},
				{
					Principal:  "charlie",
					Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
				},
			},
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
						AddOnly:     testCase.addOnly,
					}
					if format.saved {
						serialized, err := json.Marshal(entry)
						require.NoError(test, err)
						entry = &PlanEntry{}
						require.NoError(test, json.Unmarshal(serialized, entry))
					}
					revocations, err := GrantsRevocations(entry)
					require.NoError(test, err)
					assert.Equal(test, testCase.expected, revocations)
					_, patchRevocations := buildGrantChanges(testCase.desired, remoteGrantPrivileges(&PlanEntry{RemoteState: &GrantsState{EmbeddedSlice: testCase.remote}}), testCase.addOnly)
					assert.Equal(test, patchRevocations, revocations)
				})
			}
		})
	}
}

func TestGrantsRevocationsInvalidState(test *testing.T) {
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
			_, err := GrantsRevocations(entry)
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
		revokes  bool
		addOnly  bool
	}{
		{
			name:    "add-only empty assignments leave every grant untouched",
			addOnly: true,
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeAllPrivileges, catalog.PrivilegeManage},
			},
			expected: []catalog.PermissionsChange{},
		},
		{
			name:    "add-only ALL_PRIVILEGES preserves excluded privileges and remote principals",
			addOnly: true,
			desired: []catalog.PrivilegeAssignment{
				{
					Principal:  "alice",
					Privileges: []catalog.Privilege{catalog.PrivilegeAllPrivileges},
				},
			},
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeManage},
				"bob":   {catalog.PrivilegeUseSchema},
			},
			expected: []catalog.PermissionsChange{
				{
					Principal: "alice",
					Add:       []catalog.Privilege{catalog.PrivilegeAllPrivileges},
				},
			},
		},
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
			name:    "skips ALL_PRIVILEGES removal when granting ALL_PRIVILEGES",
			revokes: true,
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
			name:    "revokes excluded privilege dropped while keeping ALL_PRIVILEGES",
			revokes: true,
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
			name:    "revokes excluded privilege of a removed principal",
			revokes: true,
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
			name:    "revokes excluded privilege when downgrading off ALL_PRIVILEGES",
			revokes: true,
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
		{
			name: "reset and re-add preserves actually held privileges",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema, catalog.PrivilegeCreateTable}},
			},
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeUseSchema},
			},
			expected: []catalog.PermissionsChange{
				{Principal: "alice", Add: []catalog.Privilege{catalog.PrivilegeUseSchema, catalog.PrivilegeCreateTable}, Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
		},
		{
			name: "reset loses a concrete privilege not re-added",
			desired: []catalog.PrivilegeAssignment{
				{Principal: "alice", Privileges: []catalog.Privilege{catalog.PrivilegeUseSchema}},
			},
			remote: map[string][]catalog.Privilege{
				"alice": {catalog.PrivilegeCreateTable},
			},
			expected: []catalog.PermissionsChange{
				{Principal: "alice", Add: []catalog.Privilege{catalog.PrivilegeUseSchema}, Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
			revokes: true,
		},
		{
			name: "removing an empty remote assignment loses no privilege",
			remote: map[string][]catalog.Privilege{
				"alice": {},
			},
			expected: []catalog.PermissionsChange{
				{Principal: "alice", Remove: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changes, revocations := buildGrantChanges(tt.desired, tt.remote, tt.addOnly)
			assert.Equal(t, tt.expected, changes)
			assert.Equal(t, tt.revokes, len(revocations) > 0)
		})
	}
}

func TestGrantChangesExcludedPrivilegeLoss(test *testing.T) {
	for _, excluded := range allPrivilegesExcludes {
		test.Run(string(excluded), func(test *testing.T) {
			for _, testCase := range []struct {
				name    string
				desired []catalog.Privilege
				remote  []catalog.Privilege
				remove  []catalog.Privilege
				revokes bool
			}{
				{
					name:    "retain without ALL",
					desired: []catalog.Privilege{excluded},
					remote:  []catalog.Privilege{excluded},
					remove:  []catalog.Privilege{catalog.PrivilegeAllPrivileges},
				},
				{
					name:    "remove without ALL",
					remote:  []catalog.Privilege{excluded},
					remove:  []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					revokes: true,
				},
				{
					name:    "retain alongside ALL",
					desired: []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					remote:  []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
				},
				{
					name:    "remove while retaining ALL",
					desired: []catalog.Privilege{catalog.PrivilegeAllPrivileges},
					remote:  []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					remove:  []catalog.Privilege{excluded},
					revokes: true,
				},
				{
					name:    "retain excluded but lose ALL capability",
					desired: []catalog.Privilege{excluded, catalog.PrivilegeSelect},
					remote:  []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					remove:  []catalog.Privilege{catalog.PrivilegeAllPrivileges},
					revokes: true,
				},
				{
					name:    "lose excluded and ALL capability",
					desired: []catalog.Privilege{catalog.PrivilegeSelect},
					remote:  []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					remove:  []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					revokes: true,
				},
				{
					name:    "add ALL while retaining excluded",
					desired: []catalog.Privilege{catalog.PrivilegeAllPrivileges, excluded},
					remote:  []catalog.Privilege{excluded},
				},
				{
					name:    "add ALL but lose excluded",
					desired: []catalog.Privilege{catalog.PrivilegeAllPrivileges},
					remote:  []catalog.Privilege{excluded},
					remove:  []catalog.Privilege{excluded},
					revokes: true,
				},
			} {
				test.Run(testCase.name, func(test *testing.T) {
					desired := []catalog.PrivilegeAssignment{{Principal: "alice", Privileges: testCase.desired}}
					remote := &GrantsState{EmbeddedSlice: []catalog.PrivilegeAssignment{{Principal: "alice", Privileges: testCase.remote}}}
					changes, revocations := buildGrantChanges(desired, remoteGrantPrivileges(&PlanEntry{RemoteState: remote}), false)
					assert.Equal(test, []catalog.PermissionsChange{{Principal: "alice", Add: testCase.desired, Remove: testCase.remove}}, changes)
					assert.Equal(test, testCase.revokes, len(revocations) > 0)
					newState, err := structvar.NewStructVar(&GrantsState{EmbeddedSlice: desired}, nil).ToJSON()
					require.NoError(test, err)
					entry := &PlanEntry{NewState: newState, RemoteState: remote}
					for _, saved := range []bool{false, true} {
						if saved {
							raw, err := json.Marshal(entry)
							require.NoError(test, err)
							entry = &PlanEntry{}
							require.NoError(test, json.Unmarshal(raw, entry))
						}
						approvalRevocations, err := GrantsRevocations(entry)
						require.NoError(test, err)
						assert.Equal(test, revocations, approvalRevocations, "saved=%v", saved)
					}
				})
			}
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
