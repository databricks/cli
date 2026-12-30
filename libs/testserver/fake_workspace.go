package testserver

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/databricks/databricks-sdk-go/service/agentbricks"
	"github.com/databricks/databricks-sdk-go/service/aifunctions"
	"github.com/databricks/databricks-sdk-go/service/aisearch"
	"github.com/databricks/databricks-sdk-go/service/billing"
	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/computemigrations"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/dataclassification"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/disasterrecovery"
	"github.com/databricks/databricks-sdk-go/service/domains"
	"github.com/databricks/databricks-sdk-go/service/environments"
	"github.com/databricks/databricks-sdk-go/service/genieagents"
	"github.com/databricks/databricks-sdk-go/service/networking"
	"github.com/databricks/databricks-sdk-go/service/oauth2"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/service/sandbox"

	"github.com/databricks/cli/libs/notebook"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/testserver/filesapi"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/marketplace"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/settings"
	"github.com/databricks/databricks-sdk-go/service/settingsv2"
	"github.com/databricks/databricks-sdk-go/service/sharing"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/tags"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

const (
	UserNameTokenPrefix         = "dbapi0"
	ServicePrincipalTokenPrefix = "dbapi1"
	// GuestServicePrincipalTokenPrefix marks an as-test-sp guest sharing another
	// identity's workspace, kept distinct from a test whose primary identity is
	// itself a service principal.
	GuestServicePrincipalTokenPrefix = "dbapi2"
	// EventualConsistencyTokenPrefix identifies workspaces that simulate eventual
	// consistency / propagation delays: the first GET after a create returns 404
	// (not yet visible), and a deleted synced table stays in DELETING instead of
	// disappearing (so the direct engine's post-delete poll has a teardown to wait out).
	EventualConsistencyTokenPrefix = "dbapi3"
	// AssumedGroupTokenPrefix marks a caller authorized by an assumed group: identity/me
	// returns that group as the principal.
	AssumedGroupTokenPrefix = "dbapi4"
	// IdentityMeNotEnabledTokenPrefix marks a caller of a workspace that does not serve
	// identity/me or its parent-groups endpoint yet: both answer 501 NOT_IMPLEMENTED, as the
	// service does for an account without identity/me, and SCIM /Me still answers.
	IdentityMeNotEnabledTokenPrefix = "dbapi5"
	// AssumedGroupIdentityMeNotEnabledTokenPrefix marks a caller authorized by an assumed group
	// in a workspace that does not serve identity/me, the two cases above combined: the only
	// current-user read left, SCIM /Me, rejects that caller.
	AssumedGroupIdentityMeNotEnabledTokenPrefix = "dbapi6"
	UserID                                      = "1000012345"
	TestDefaultClusterId                        = "0123-456789-cluster0"
	TestDefaultWarehouseId                      = "8ec9edc1-db0c-40df-af8d-7580020fe61e"
	TestDefaultInstancePoolId                   = "0123-456789-pool0"
)

var TestUser = iam.User{
	Id:       UserID,
	UserName: "tester@databricks.com",
}

var TestUserSP = iam.User{
	Id:       UserID,
	UserName: "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee",
}

// guestServicePrincipalDisplayName is reported on /Me for the as-test-sp guest,
// matching the named SP used on cloud.
const guestServicePrincipalDisplayName = "deco-test-spn"

// isAssumedGroupToken reports whether a token authenticates an assumed group, alone or in a
// workspace without identity/me.
func isAssumedGroupToken(token string) bool {
	return strings.HasPrefix(token, AssumedGroupTokenPrefix) || strings.HasPrefix(token, AssumedGroupIdentityMeNotEnabledTokenPrefix)
}

// isIdentityMeNotEnabledToken reports whether a token belongs to a workspace that does not serve
// identity/me, alone or under an assumed-group caller.
func isIdentityMeNotEnabledToken(token string) bool {
	return strings.HasPrefix(token, IdentityMeNotEnabledTokenPrefix) || strings.HasPrefix(token, AssumedGroupIdentityMeNotEnabledTokenPrefix)
}

// isGuestToken reports whether a token is an as-test-sp guest. Job permission
// checks apply only to guests; the primary identity is treated as an admin.
func isGuestToken(token string) bool {
	return strings.HasPrefix(token, GuestServicePrincipalTokenPrefix)
}

// isServicePrincipalToken reports whether a token authenticates a service principal
// (primary or guest).
func isServicePrincipalToken(token string) bool {
	return strings.HasPrefix(token, ServicePrincipalTokenPrefix) || isGuestToken(token)
}

// userForToken returns the identity behind a token: any service-principal token
// (primary or guest) is the SP, otherwise the user.
func userForToken(token string) iam.User {
	if isServicePrincipalToken(token) {
		return TestUserSP
	}
	return TestUser
}

// MeUser returns the /Me identity for a token. Only the guest SP carries a
// display name, so single-identity SP tests are unaffected.
func (s *FakeWorkspace) MeUser(token string) iam.User {
	user := userForToken(token)
	if isGuestToken(token) {
		user.DisplayName = guestServicePrincipalDisplayName
	}
	return user
}

// AssumedGroupId and AssumedGroupName identify the group an AssumedGroupTokenPrefix token acts as.
const (
	AssumedGroupId   = "42"
	AssumedGroupName = "data-engineers"
)

// IdentityMe returns the GET /api/2.0/identity/me body for a token. It describes the
// same identity as MeUser, as a user, a service principal or an assumed group.
func (s *FakeWorkspace) IdentityMe(token string) any {
	if strings.HasPrefix(token, AssumedGroupTokenPrefix) {
		return map[string]any{"group": map[string]any{"group_id": AssumedGroupId, "group_name": AssumedGroupName}}
	}
	me := s.MeUser(token)
	if isServicePrincipalToken(token) {
		return map[string]any{"service_principal": map[string]any{
			"service_principal_id": me.Id,
			"application_id":       me.UserName,
			"display_name":         me.DisplayName,
			"account_sp_status":    "ACTIVE",
		}}
	}
	return map[string]any{"user": map[string]any{
		"user_id":             me.Id,
		"username":            me.UserName,
		"account_user_status": "ACTIVE",
	}}
}

var (
	idMutex      sync.Mutex
	lastNowNano  int64
	lastNowMilli int64
	workspaceID  atomic.Int64
)

// nextTreenodeID returns 16-digit ids, like real workspace object ids. Scripts register them as
// literal replacements, which apply before the harness's patterns; a short id would also match
// inside other numbers in the output (timestamps, UUIDs, ports) and cut them up. A 16-digit id
// starting with 4 practically never occurs inside those, and never looks like a timestamp.
func nextTreenodeID() int64 {
	return 4_000_000_000_000_000 + workspaceID.Add(1)
}

// nextID returns nanosecond timestamp but offset but strictly incremental
// (saves last value, protects with mutex and ensures next value is at least last+1)
func nowNano() int64 {
	idMutex.Lock()
	defer idMutex.Unlock()

	newTime := time.Now().UnixNano()
	if newTime <= lastNowNano {
		lastNowNano++
	} else {
		lastNowNano = newTime
	}

	return lastNowNano
}

func nowMilli() int64 {
	idMutex.Lock()
	defer idMutex.Unlock()

	newTime := time.Now().UnixMilli()
	if newTime <= lastNowMilli {
		lastNowMilli++
	} else {
		lastNowMilli = newTime
	}

	return lastNowMilli
}

// nowMilli is nowMilli for a handler that stamps a resource with the time of this request. A
// request sent by a hook can shift it, so that a test gets e.g. a resource that was created 30
// seconds ago without waiting for 30 seconds. Handlers that call the workspace's nowMilli
// ignore the shift.
func (r Request) nowMilli() int64 {
	// A test that calls a handler directly may pass a Request with no workspace or context.
	if r.Workspace == nil {
		return nowMilli()
	}
	if r.Context == nil {
		return r.Workspace.nowMilli()
	}
	offset, _ := r.Context.Value(clockOffsetKey{}).(int64)
	return r.Workspace.nowMilli() + offset
}

type FileEntry struct {
	Info workspace.ObjectInfo
	Data []byte

	// exportFormat is the format a notebook was imported in (SOURCE or JUPYTER), which the real
	// API keeps: it reports it as repos_export_format and converts from it on export. The same
	// bytes can be either, e.g. an ipynb document imported with format=SOURCE stays source.
	exportFormat workspace.ExportFormat

	// Modified is when an import or the Files API last wrote the file, or zero
	// for a file written otherwise, such as a dashboard (see nextModifiedLocked).
	Modified time.Time
}

// fakeModifiedEpoch is the first modification time the fake gives a file.
var fakeModifiedEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// nextModifiedLocked returns the modification time of a file written now. The
// fake's clock starts at fakeModifiedEpoch and moves one second per write, so
// that every write changes Last-Modified, whose resolution is a second: a real
// file rewritten within the same second keeps it.
func (s *FakeWorkspace) nextModifiedLocked() time.Time {
	s.filesWritten++
	return fakeModifiedEpoch.Add(time.Duration(s.filesWritten) * time.Second)
}

type fakeDashboard struct {
	dashboards.Dashboard

	// Input value of the serialized dashboard provided. This is used
	// to detect if the etag needs to be updated.
	InputSerializedDashboard string `json:"-"`
}

// snapshotRecord holds the create-request fields and the out-of-band modification flag for one
// immutable snapshot. Its JSON tags match what the accept test's info endpoint returns so the
// test script can call the endpoint and assert the fields with jq.
type snapshotRecord struct {
	Dirty     bool             `json:"dirty"`
	RelPath   string           `json:"relative_path"`
	ACL       []map[string]any `json:"access_control_list"`
	CanManage []map[string]any `json:"can_manage_principals"`
}

// FakeWorkspace holds a state of a workspace for acceptance tests.
type FakeWorkspace struct {
	mu                 sync.Mutex
	url                string
	isServicePrincipal bool

	// ids mints the workspace's ids and timestamps (see idSource).
	ids idSource
	// recorder, if set, records the requests the workspace handles (see Server.RecordWorkspaces).
	recorder *recorder

	// eventualConsistency simulates propagation delays (see EventualConsistencyTokenPrefix).
	// For synced tables it makes deletion slow: a deleted table stays in DELETING and keeps
	// being returned by GET, so the direct engine's post-delete poll (WaitAfterDelete) has a
	// real teardown to wait out. Off by default, so the default path and terraform (which
	// recreates without polling) keep immediate deletion.
	eventualConsistency bool

	directories  map[string]workspace.ObjectInfo
	files        map[string]FileEntry
	repoIdByPath map[string]int64

	// Agent Kit stores use full resource names. Entries and sessions use bare IDs.
	memoryStores  map[string]*agentMemoryStore
	sessionStores map[string]*agentSessionStore

	// filesAPI is the Files API state other than files (see filesapi).
	filesAPI filesapi.State

	// tableNames holds every lowercased full name that a stored table has had, so that
	// TablesGet makes up no table for a name that was deleted or renamed away.
	tableNames map[string]bool

	// filesWritten counts the imported files and notebooks, for their
	// Last-Modified.
	filesWritten int

	// dbfs is the DBFS namespace, created on first use (see dbfs.go).
	dbfs *fakeDbfs

	// sandboxFiles holds the filesystem of each sandbox, created on first use (see sandbox_files.go).
	sandboxFiles     map[string]*fakeSandboxFs
	deletedSandboxes map[string]bool

	softwareArtifacts map[string]fakeSoftwareArtifact
	searchEndpoints   map[string]aisearch.Endpoint
	searchIndexes     map[string]*fakeSearchIndex

	// snapshots records immutable-snapshot content paths. Breaking the glass on a
	// recorded path flips it dirty for good, as in the real API.
	snapshots map[string]*snapshotRecord

	appSpaces          map[string]apps.Space
	spaceOperations    map[string]longRunningOperation
	appTemplates       map[string]apps.CustomTemplate
	deploymentFindings map[string][]apps.AppDeploymentScanFinding

	baseEnvironments      map[string]environments.WorkspaceBaseEnvironment
	environmentOperations map[string]longRunningOperation
	environmentRequests   map[string]string
	defaultEnvironment    environments.DefaultWorkspaceBaseEnvironment

	// appCreateRejectedWhileDeleting names the DELETING apps that have rejected a create
	// (see AppsUpsert).
	appCreateRejectedWhileDeleting map[string]bool
	// appReadWhileDeleting names the DELETING apps that a read found so after they rejected a
	// create: the next read finds them gone.
	appReadWhileDeleting map[string]bool
	// appListedWhileDeleting names the DELETING apps that a list already found so.
	appListedWhileDeleting map[string]bool

	Domains   map[string]domains.Domain
	lakewatch lakewatchState

	Jobs                  map[int64]jobs.Job
	JobRuns               map[int64]jobs.Run
	JobRunOutputs         map[int64]jobs.RunOutput
	JobRunIdempotency     map[string]int64
	JobTaskRunNotebooks   map[int64]string
	taskPools             map[int64]string // Accelerator pool each task run was submitted with, by task run ID.
	Pipelines             map[string]pipelines.GetPipelineResponse
	PipelineGraphs        map[string][]pipelines.GraphElement // By pipelineGraphKey.
	PipelineUpdates       map[string]pipelines.UpdateInfo
	PipelineEventLog      map[string][]pipelines.PipelineEvent // By pipeline ID, oldest first.
	Monitors              map[string]catalog.MonitorInfo
	MonitorPendingReads   map[string]int
	DataQualityMonitors   map[string]dataquality.Monitor
	monitorRefreshes      map[string]map[int64]dataquality.Refresh
	lastRefreshID         int64
	Sandboxes             map[string]sandbox.Sandbox
	Apps                  map[string]apps.App
	Schemas               map[string]catalog.SchemaInfo
	Grants                map[string][]catalog.PrivilegeAssignment
	Volumes               map[string]catalog.VolumeInfo
	Dashboards            *EventualMap[string, *fakeDashboard]
	PublishedDashboards   map[string]dashboards.PublishedDashboard
	GenieSpaces           map[string]*fakeGenieSpace
	GenieAgents           map[string]genieagents.GenieAgent
	GenieAgentIDsInTrash  map[string]bool
	ZeroOpsAgents         map[string]zeroops.ZeroOpsAgent
	ZeroOpsNotifications  map[string]zeroops.ZeroOpsAgentNotificationSubscription
	SqlWarehouses         map[string]sql.GetWarehouseResponse
	sqlQueries            map[string]sql.Query
	sqlAlerts             map[string]sql.Alert
	queryVisualizations   map[string][]sql.Visualization
	tagPolicies           map[string]tags.TagPolicy
	ucMetadata            map[string]*securableMetadata
	workspaceTags         map[string]tags.TagAssignment
	principalSecrets      map[string]oauth2.SecretInfo
	Alerts                map[string]sql.AlertV2
	PurgedAlertIDs        map[string]bool
	Experiments           map[string]ml.GetExperimentResponse
	issueDetectionRuns    map[string]*issueDetectionRun
	issues                map[string]ml.Issue
	loggedModels          map[string]*ml.LoggedModel
	mlflowRuns            map[string]*mlflowRun
	ModelRegistryModels   map[string]*registryModel
	ModelRegistryWebhooks map[string]ml.RegistryWebhook
	Clusters              map[string]compute.ClusterDetails
	ClusterLibraries      map[string][]compute.Library // cluster id -> installed libraries
	InstancePools         map[string]compute.GetInstancePool
	ComputePolicies       map[string]compute.ComputePolicy
	ServerlessComputes    []compute.ServerlessCompute
	ClusterPolicies       map[string]compute.Policy
	Catalogs              map[string]catalog.CatalogInfo
	Connections           map[string]catalog.ConnectionInfo
	ExternalLocations     map[string]catalog.ExternalLocationInfo
	Functions             map[string]catalog.FunctionInfo
	Metastores            map[string]catalog.MetastoreInfo
	Tables                map[string]catalog.TableInfo
	RegisteredModels      map[string]catalog.RegisteredModelInfo
	OnlineTables          map[string]catalog.OnlineTable
	Skills                map[string]catalog.Skill
	ModelServices         map[string]catalog.ModelService
	McpServices           map[string]catalog.McpService
	// McpUserCredentials holds the caller's sign-in to each MCP service, keyed by the service full name. The fake has one
	// caller.
	McpUserCredentials    map[string]catalog.McpServiceUserMappedCredential
	ModelProviderServices map[string]catalog.ModelProviderService

	// DefaultWarehouseOverrides holds the default warehouse overrides, keyed by name.
	DefaultWarehouseOverrides map[string]sql.DefaultWarehouseOverride

	// MarketplaceInstallations holds the workspace's installations of marketplace listings,
	// which every identity in the workspace lists, keyed by ID.
	MarketplaceInstallations map[string]marketplace.InstallationDetail
	// MarketplacePersonalizationRequests holds every consumer's personalization requests for
	// marketplace listings, keyed by ID. A consumer sees only its own.
	MarketplacePersonalizationRequests map[string]marketplace.PersonalizationRequest
	// MarketplaceListings holds the listings that the caller's provider profiles own, keyed by
	// ID (see marketplace_listings.go).
	MarketplaceListings map[string]marketplace.Listing

	// The Marketplace objects of the provider and exchange APIs, keyed by ID (see
	// marketplace.go).
	MarketplaceProviders        map[string]marketplace.ProviderInfo
	MarketplaceFiles            map[string]marketplace.FileInfo
	MarketplaceExchanges        map[string]marketplace.Exchange
	MarketplaceExchangeFilters  map[string]marketplace.ExchangeFilter
	MarketplaceExchangeListings map[string]marketplace.ExchangeListing
	// MarketplaceAnalyticsDashboard is the provider analytics dashboard, nil until created.
	MarketplaceAnalyticsDashboard *marketplace.ListProviderAnalyticsDashboardResponse

	// KnowledgePages uses bare page IDs. Links use full resource names.
	KnowledgePages map[string]*fakeKnowledgePage
	// KnowledgeAssistants uses bare IDs. Examples and sources use full resource names.
	KnowledgeAssistants map[string]*fakeKnowledgeAssistant
	// SupervisorAgents uses bare IDs. Examples and tools use full resource names.
	SupervisorAgents map[string]*fakeSupervisorAgent

	// CustomLlms holds the custom LLMs of Agent Bricks, keyed by ID.
	CustomLlms map[string]agentbricks.CustomLlm

	// AiBatches holds the batches of AI Functions, keyed by name.
	AiBatches map[string]aifunctions.Batch

	CleanRooms     map[string]cleanrooms.CleanRoom
	CleanRoomRules map[string][]cleanrooms.CleanRoomAutoApprovalRule

	// CleanRoomAssets holds the revisions of each clean room asset, oldest first, keyed by
	// clean room, asset type and asset name (see cleanRoomAssetKey). The last revision is the
	// asset as it is now.
	CleanRoomAssets map[string][]cleanrooms.CleanRoomAsset

	// ComputeMigrations holds the compute migrations, keyed by ID,
	// DeletedComputeMigrations the deleted ones as they were deleted, and
	// ComputeMigrationRequests the ID of the migration that each create's request_id made.
	ComputeMigrations        map[string]computemigrations.Migration
	DeletedComputeMigrations map[string]computemigrations.Migration
	ComputeMigrationRequests map[string]string

	// RegisteredModelVersions holds the versions registered on each model, keyed by its modelKey.
	RegisteredModelVersions map[string]registeredModelVersions

	CatalogConfigs map[string]dataclassification.CatalogConfig
	KafkaConfigs   map[string]ml.KafkaConfig
	Streams        map[string]ml.Stream
	// Only standalone features live here. Set members live in MaterializationSets.
	MaterializedFeatures map[string]ml.MaterializedFeature
	OnlineStores         map[string]ml.OnlineStore
	PublishedTables      map[string]publishedTable

	Features              map[string]ml.Feature
	ServingEndpoints      map[string]serving.ServingEndpointDetailed
	VectorSearchEndpoints map[string]vectorsearch.EndpointInfo
	VectorSearchIndexes   map[string]fakeVectorSearchIndex

	// VectorSearchIndexesPendingDeletion counts how many further CREATEs an
	// already-deleted index name must reject with "pending deletion". See
	// VectorSearchIndexDelete.
	VectorSearchIndexesPendingDeletion map[string]int

	MaterializationSets map[string]ml.MaterializationSet
	// Operations belongs to MaterializationSets: the operations its handlers return, keyed by name.
	Operations map[string]ml.Operation
	// MaterializationSetCreates maps the request_id of each materialization set create to the
	// response it got, which a repeat with the same request_id gets again.
	MaterializationSetCreates map[string]Response

	FeatureSpecs map[string]ml.FeatureSpec

	tokens         map[string]fakeToken
	gitCredentials map[int64]gitCredentials
	ipAccessLists  map[string]settings.IpAccessListInfo

	SecretScopes map[string]workspace.SecretScope
	Secrets      map[string]map[string]string // scope -> key -> value
	Acls         map[string][]workspace.AclItem
	UCSecrets    map[string]catalog.Secret // full_name -> secret (Unity Catalog secrets)

	// WorkspaceSettings holds settings written through the settings v2 public API, keyed by name.
	WorkspaceSettings map[string]settingsv2.Setting

	// Account resources, keyed by name, such as accounts/{account_id}/endpoints/{endpoint_id}.
	NetworkingEndpoints       map[string]networking.Endpoint
	AccountFederationPolicies map[string]oauth2.FederationPolicy
	FailoverGroups            map[string]disasterrecovery.FailoverGroup
	StableUrls                map[string]disasterrecovery.StableUrl

	// LogDeliveryConfigurations have no name, so they are keyed by their path,
	// accounts/{account_id}/log-delivery/{config_id}.
	LogDeliveryConfigurations map[string]billing.LogDeliveryConfiguration

	NotificationDestinations map[string]settings.NotificationDestination

	externalMetadata map[string]catalog.ExternalMetadata
	externalLineage  []catalog.ExternalLineageRelationship
	shares           map[string]*deltaShare
	providers        map[string]deltaProvider

	// Recipients holds the Delta Sharing recipients, keyed by name.
	Recipients map[string]sharing.RecipientInfo
	// RecipientActivationTokens maps the token of each unused activation link to its
	// recipient.
	RecipientActivationTokens map[string]string
	// RecipientFederationPolicies is keyed by "<recipient name>/<policy name>".
	RecipientFederationPolicies map[string]sharing.FederationPolicy

	// clusterPendingEnforcements holds the policy enforcements that wait for a cluster to
	// terminate, keyed by cluster ID.
	clusterPendingEnforcements map[string]pendingClusterEnforcement

	// Generic permissions storage: key is "{object_type}:{object_id}"
	Permissions map[string]iam.ObjectPermissions

	// groupMembers holds, per principal (see principalOf), the IDs of the groups that principal
	// belongs to; the parent-groups endpoint lists exactly these for the caller's principal.
	groupMembers map[string]map[string]bool

	// scim holds the Users, Groups and ServicePrincipals of the SCIM API, keyed by
	// resource type, then by ID.
	scim map[string]map[string]scimResource

	// RestrictedSharingGroups holds the IDs of the SCIM groups that are restricted.
	RestrictedSharingGroups map[string]bool

	// CustomAppIntegrations holds the account's custom OAuth app integrations, keyed by
	// integration ID. The fake ignores the account ID in their paths.
	CustomAppIntegrations map[string]oauth2.GetCustomAppIntegrationOutput

	Repos map[string]workspace.RepoInfo

	DatabaseInstances    map[string]database.DatabaseInstance
	databaseRoles        map[string]map[string]database.DatabaseInstanceRole
	DatabaseTables       map[string]database.DatabaseTable
	DatabaseCatalogs     map[string]database.DatabaseCatalog
	SyncedDatabaseTables map[string]database.SyncedDatabaseTable

	PostgresProjects          map[string]postgres.Project
	PostgresBranches          map[string]postgres.Branch
	PostgresCatalogs          map[string]postgres.Catalog
	PostgresDatabases         map[string]postgres.Database
	PostgresEndpoints         map[string]postgres.Endpoint
	PostgresRoles             map[string]postgres.Role
	PostgresSyncedTables      map[string]postgres.SyncedTable
	PostgresSnapshotSchedules map[string]postgres.SnapshotSchedule
	PostgresDataApis          map[string]postgres.DataApi
	PostgresMigrations        map[string]postgres.Migration
	PostgresAssessments       map[string]postgres.Assessment
	PostgresSnapshots         map[string]postgres.Snapshot
	PostgresCdfConfigs        map[string]postgres.CdfConfig
	PostgresOperations        map[string]postgres.Operation
	postgresRolePasswords     map[string]string

	// Branches and endpoints that the server provisioned implicitly together
	// with their parent (e.g. the production branch on a new project, or the
	// primary endpoint on a new branch). The real backend rejects independent
	// deletion of these — they go away only when the parent is deleted.
	postgresImplicitBranches  map[string]bool
	postgresImplicitEndpoints map[string]bool

	// clusterVenvs caches Python venvs per existing cluster ID,
	// matching cloud behavior where libraries are cached on running clusters.
	clusterVenvs map[string]*clusterEnv

	// DmsDeployments holds Deployment Metadata Service (DMS) records, keyed by
	// deployment ID. Each record carries its versions and latest resource state.
	DmsDeployments map[string]*DmsDeployment

	// DmsDeploymentNodes maps deployment ID to the workspace node CreateDeployment made for
	// it. An ID appears here before DmsDeployments has a record, which its first version
	// creates, so the node is what makes the ID valid in between.
	DmsDeploymentNodes map[string]string

	// GitWebhookTriggers holds auto-deploy triggers, keyed by trigger ID.
	GitWebhookTriggers map[string]*fakeWebhookTrigger

	// sshTunnelHostKeyPEM is the SSH host key every sshd of this workspace's tunnel
	// serves, generated on first use. See sshTunnelHostKey.
	sshTunnelHostKeyPEM []byte
	// sshTunnelHostPublicKey is sshTunnelHostKeyPEM in authorized-key form, published
	// to the tunnel's secret scope so a client can pin it.
	sshTunnelHostPublicKey []byte
}

func (s *FakeWorkspace) LockUnlock() func() {
	if s == nil {
		panic("LockUnlock called on nil FakeWorkspace")
	}
	s.mu.Lock()
	return func() { s.mu.Unlock() }
}

// parseUpdateFields decodes an update payload into its raw fields, so a handler can tell
// a field explicitly set to a zero value from one the caller omitted.
func parseUpdateFields(body []byte) (map[string]json.RawMessage, *Response) {
	var fields map[string]json.RawMessage

	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, &Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}
	return fields, nil
}

// parseUCUpdate is parseUpdateFields for the UC APIs that reject a payload carrying no
// field to act on, answering "<operation> Nothing to update." (400) rather than treating it
// as a no-op. A key set to null does not count.
//
// Verified against a real workspace for schemas, volumes and catalogs: {} and
// {"comment": null} are rejected, while {"comment": ""} and
// {"custom_max_retention_hours": 0} are accepted. Registered models accept {} instead, so
// they use parseUpdateFields. UC's model version update handler rejects {} as well, but no
// real workspace run checked it.
func parseUCUpdate(body []byte, operation string) (map[string]json.RawMessage, *Response) {
	fields, errResponse := parseUpdateFields(body)
	if errResponse != nil {
		return nil, errResponse
	}

	for _, value := range fields {
		if string(value) != "null" {
			return fields, nil
		}
	}

	resp := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
		operation+" Nothing to update.")
	return nil, &resp
}

// UC accepts custom_max_retention_hours of 0 (purge on drop) or a value within per-metastore
// bounds. The bounds come from UC flags; these are the ones the test workspaces enforce.
const (
	minCustomMaxRetentionHours = 7 * 24
	maxCustomMaxRetentionHours = 30 * 24
)

// validateCustomMaxRetentionHours returns UC's 400 for a catalog or schema retention that is
// neither 0 nor within the metastore's bounds, and nil otherwise.
func validateCustomMaxRetentionHours(hours int64) *Response {
	if hours == 0 || (hours >= minCustomMaxRetentionHours && hours <= maxCustomMaxRetentionHours) {
		return nil
	}
	resp := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
		"The recovery period must be 0 or between 7 and 30 days.")
	return &resp
}

// applyUpdatedFields copies every field the update payload names from update onto
// existing, matched by JSON name, and marks it force-send so a zero value survives the
// response encoding (the stored *Info types are all omitempty).
//
// Fields the payload omits are left untouched: a partial-update API changes only what the
// caller names, and modeling that is the whole point of these fakes. Fields the payload
// names but the stored type lacks (new_name, force) are skipped for the caller to handle.
// existing must be a pointer; update is passed by value.
func applyUpdatedFields(existing, update any, fields map[string]json.RawMessage) {
	dst := reflect.ValueOf(existing).Elem()
	src := reflect.ValueOf(update)

	for i := range src.Type().NumField() {
		name := structtag.JSONTag(src.Type().Field(i).Tag.Get("json")).Name()
		if name == "" || name == "-" {
			continue
		}
		if _, ok := fields[name]; !ok {
			continue
		}
		dstField := dst.FieldByName(src.Type().Field(i).Name)
		if !dstField.IsValid() || !dstField.CanSet() || dstField.Type() != src.Field(i).Type() {
			continue
		}
		dstField.Set(src.Field(i))
		forceSend := dst.FieldByName("ForceSendFields")
		if forceSend.IsValid() && forceSend.CanSet() {
			goName := src.Type().Field(i).Name
			// Repeated updates would otherwise keep appending the same name.
			if !slices.Contains(forceSend.Interface().([]string), goName) {
				forceSend.Set(reflect.Append(forceSend, reflect.ValueOf(goName)))
			}
		}
	}
}

// Generic functions to handle map operations
func MapGet[T any](w *FakeWorkspace, collection map[string]T, key string) Response {
	defer w.LockUnlock()()

	value, ok := collection[key]
	if !ok {
		return resourceNotFound[T](key)
	}
	return Response{
		Body: value,
	}
}

// MapGetSettled is MapGet for a resource the fake creates in a transitional state, as a real
// workspace does: the read returns it as stored, and the stored copy becomes settle's result, so
// the next read finds it settled. A deploy then polls once before it sees the resource ready.
func MapGetSettled[T any](w *FakeWorkspace, collection map[string]T, key string, settle func(T) T) Response {
	defer w.LockUnlock()()

	value, ok := collection[key]
	if !ok {
		return resourceNotFound[T](key)
	}
	collection[key] = settle(value)
	return Response{
		Body: value,
	}
}

// resourceNotFound is the 404 that MapGet returns for a missing key of a map of T.
func resourceNotFound[T any](key string) Response {
	var value T
	return Response{
		StatusCode: 404,
		Body:       map[string]string{"message": fmt.Sprintf("Resource %T not found: %v", value, key)},
	}
}

// apiError is an error response with the body that the Databricks REST APIs return.
func apiError(statusCode int, errorCode, message string) Response {
	return Response{
		StatusCode: statusCode,
		Body:       map[string]string{"error_code": errorCode, "message": message},
	}
}

// namedResourceNotFound returns a 404 with the full resource name.
func namedResourceNotFound(name string) Response {
	return apiError(http.StatusNotFound, "NOT_FOUND", name+" does not exist")
}

// invalidParameter returns a 400 with the API's INVALID_PARAMETER_VALUE code.
func invalidParameter(message string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

// getOrDeleteChild returns the named child or removes it on DELETE.
// A missing child gets a 404. The caller must hold the workspace lock.
func getOrDeleteChild[T any](req Request, children map[string]T, name string) Response {
	item, ok := children[name]
	if !ok {
		return namedResourceNotFound(name)
	}
	if req.Method == http.MethodDelete {
		delete(children, name)
		return Response{}
	}
	return Response{Body: item}
}

// listChildren returns the items of a collection keyed by resource name whose name starts
// with prefix, such as "accounts/abc/endpoints/", in name order.
func listChildren[T any](collection map[string]T, prefix string) []T {
	var items []T
	for _, name := range slices.Sorted(maps.Keys(collection)) {
		if strings.HasPrefix(name, prefix) {
			items = append(items, collection[name])
		}
	}
	return items
}

// pageByOffset returns the page of items that a list request's page size, read from its
// pageSizeParam query parameter, and page_token select, with the offset of a page's first
// item as its token, and the next page's token, which is empty on the last page. An
// invalid token gets a 400 response.
func pageByOffset[T any](req Request, items []T, pageSizeParam string) ([]T, string, *Response) {
	pageSize, _ := strconv.Atoi(req.URL.Query().Get(pageSizeParam))
	if pageSize <= 0 || pageSize > 1000 {
		pageSize = 1000
	}
	return pageAtOffset(req, items, pageSize)
}

// pageWithLimits uses defaultSize for a missing or zero page_size and caps it at
// maxSize. Negative or non-numeric values get a 400 response.
func pageWithLimits[T any](
	req Request, items []T, defaultSize, maxSize int,
) ([]T, string, *Response) {
	query := req.URL.Query()
	size, err := strconv.Atoi(query.Get("page_size"))
	if size < 0 || (err != nil && query.Has("page_size")) {
		resp := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Invalid page_size")
		return nil, "", &resp
	}
	if size == 0 {
		size = defaultSize
	}
	return pageFromToken(items, min(size, maxSize), query.Get("page_token"))
}

// pageAtOffset is pageByOffset with a page size that the caller picks.
func pageAtOffset[T any](req Request, items []T, pageSize int) ([]T, string, *Response) {
	return pageFromToken(items, pageSize, req.URL.Query().Get("page_token"))
}

// Search endpoints can send the page token in the body instead of the URL.
func pageFromToken[T any](
	items []T, pageSize int, token string,
) ([]T, string, *Response) {
	if pageSize < 1 {
		resp := apiError(400, "INVALID_PARAMETER_VALUE", "Invalid page size.")
		return nil, "", &resp
	}
	offset, err := strconv.Atoi(token)
	if token != "" && (err != nil || offset < 0 || offset > len(items)) {
		resp := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Invalid page_token")
		return nil, "", &resp
	}
	end := offset + min(pageSize, len(items)-offset)
	var nextPageToken string
	if end < len(items) {
		nextPageToken = strconv.Itoa(end)
	}
	return items[offset:end], nextPageToken, nil
}

// pageUC is pageUCItems over the items of a Unity Catalog collection that keep accepts,
// or all of them when keep is nil, in key order so the pages don't depend on map order.
func pageUC[T any](req Request, collection map[string]T, keep func(T) bool) ([]T, string, *Response) {
	var items []T
	for _, key := range slices.Sorted(maps.Keys(collection)) {
		if keep == nil || keep(collection[key]) {
			items = append(items, collection[key])
		}
	}
	return pageUCItems(req, items)
}

// inUCSchema reports whether a securable's catalog and schema names are those of the
// schema wantCatalog.wantSchema, which UC matches case-insensitively.
func inUCSchema(catalogName, schemaName, wantCatalog, wantSchema string) bool {
	return strings.EqualFold(catalogName, wantCatalog) && strings.EqualFold(schemaName, wantSchema)
}

// pageUCItems is pageByOffset sized by max_results, which Unity Catalog rejects when
// it is negative.
func pageUCItems[T any](req Request, items []T) ([]T, string, *Response) {
	if maxResults, err := strconv.Atoi(req.URL.Query().Get("max_results")); err == nil && maxResults < 0 {
		resp := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"max_results must not be negative")
		return nil, "", &resp
	}
	return pageByOffset(req, items, "max_results")
}

// MapGetUC is MapGet for Unity Catalog securables. The CLI surfaces the API's
// message verbatim, and UC words it as "Volume 'main.s.v' does not exist."
func MapGetUC[T any](w *FakeWorkspace, collection map[string]T, key, securable, errorCode string) Response {
	defer w.LockUnlock()()

	value, ok := collection[key]
	if !ok {
		return ucDoesNotExist(errorCode, securable, key)
	}
	return Response{
		Body: value,
	}
}

// ucDoesNotExist is UC's 404 for a missing securable, such as TABLE_DOES_NOT_EXIST with
// "Table 'main.default.t' does not exist.", which names the securable as the request did.
func ucDoesNotExist(errorCode, securable, name string) Response {
	return apiError(http.StatusNotFound, errorCode,
		fmt.Sprintf("%s '%s' does not exist.", securable, name))
}

func MapList[K cmp.Ordered, T any](w *FakeWorkspace, collection map[K]T, responseFieldName string) Response {
	defer w.LockUnlock()()

	items := make([]T, 0, len(collection))

	// In key order, so that a replay answers a list exactly as the recording did.
	for _, key := range slices.Sorted(maps.Keys(collection)) {
		items = append(items, collection[key])
	}

	// Create a map with the provided field name containing the items
	wrapper := map[string]any{
		responseFieldName: items,
	}

	return Response{
		Body: wrapper,
	}
}

func MapDelete[K comparable, V any](w *FakeWorkspace, collection map[K]V, key K) Response {
	defer w.LockUnlock()()

	_, ok := collection[key]
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}
	delete(collection, key)
	return Response{}
}

func NewFakeWorkspace(url, token string) *FakeWorkspace {
	return newFakeWorkspace(url, token, wallIDs{})
}

func newFakeWorkspace(url, token string, ids idSource) *FakeWorkspace {
	eventualConsistency := strings.HasPrefix(token, EventualConsistencyTokenPrefix)
	s := &FakeWorkspace{
		url:                 url,
		ids:                 ids,
		isServicePrincipal:  strings.HasPrefix(token, ServicePrincipalTokenPrefix),
		eventualConsistency: eventualConsistency,
		memoryStores:        make(map[string]*agentMemoryStore),
		sessionStores:       make(map[string]*agentSessionStore),

		appSpaces:          make(map[string]apps.Space),
		spaceOperations:    make(map[string]longRunningOperation),
		appTemplates:       make(map[string]apps.CustomTemplate),
		deploymentFindings: make(map[string][]apps.AppDeploymentScanFinding),

		baseEnvironments:      make(map[string]environments.WorkspaceBaseEnvironment),
		environmentOperations: make(map[string]longRunningOperation),
		environmentRequests:   make(map[string]string),
		defaultEnvironment: environments.DefaultWorkspaceBaseEnvironment{
			Name: "default-workspace-base-environment",
		},

		directories: map[string]workspace.ObjectInfo{
			"/Workspace": {
				ObjectType: "DIRECTORY",
				Path:       "/Workspace",
				ObjectId:   ids.nextTreenodeID(),
			},
			"/Users": {
				ObjectType: "DIRECTORY",
				Path:       "/Users",
				ObjectId:   ids.nextTreenodeID(),
			},
			"/Users/" + TestUser.UserName: {
				ObjectType: "DIRECTORY",
				Path:       "/Users/" + TestUser.UserName,
				ObjectId:   ids.nextTreenodeID(),
			},
			"/Users/" + TestUserSP.UserName: {
				ObjectType: "DIRECTORY",
				Path:       "/Users/" + TestUserSP.UserName,
				ObjectId:   ids.nextTreenodeID(),
			},
			// The user home also exists under the /Workspace alias on real
			// workspaces, so model it here too. Imports require the parent
			// directory to exist (see WorkspaceFilesImportFile).
			"/Workspace/Users": {
				ObjectType: "DIRECTORY",
				Path:       "/Workspace/Users",
				ObjectId:   ids.nextTreenodeID(),
			},
			"/Workspace/Users/" + TestUser.UserName: {
				ObjectType: "DIRECTORY",
				Path:       "/Workspace/Users/" + TestUser.UserName,
				ObjectId:   ids.nextTreenodeID(),
			},
			"/Workspace/Users/" + TestUserSP.UserName: {
				ObjectType: "DIRECTORY",
				Path:       "/Workspace/Users/" + TestUserSP.UserName,
				ObjectId:   ids.nextTreenodeID(),
			},
		},
		files:        make(map[string]FileEntry),
		repoIdByPath: make(map[string]int64),
		snapshots:    make(map[string]*snapshotRecord),
		tableNames:   make(map[string]bool),

		softwareArtifacts: newSoftwareArtifacts(),
		searchEndpoints:   make(map[string]aisearch.Endpoint),
		searchIndexes:     make(map[string]*fakeSearchIndex),

		appCreateRejectedWhileDeleting: map[string]bool{},
		appReadWhileDeleting:           map[string]bool{},
		appListedWhileDeleting:         map[string]bool{},

		Jobs:                map[int64]jobs.Job{},
		JobRuns:             map[int64]jobs.Run{},
		JobRunOutputs:       map[int64]jobs.RunOutput{},
		JobRunIdempotency:   map[string]int64{},
		JobTaskRunNotebooks: map[int64]string{},
		taskPools:           map[int64]string{},
		Grants:              map[string][]catalog.PrivilegeAssignment{},
		Pipelines:           map[string]pipelines.GetPipelineResponse{},
		PipelineGraphs:      map[string][]pipelines.GraphElement{},
		PipelineUpdates:     map[string]pipelines.UpdateInfo{},
		PipelineEventLog:    map[string][]pipelines.PipelineEvent{},
		Monitors:            map[string]catalog.MonitorInfo{},
		MonitorPendingReads: map[string]int{},
		DataQualityMonitors: map[string]dataquality.Monitor{},
		monitorRefreshes:    map[string]map[int64]dataquality.Refresh{},
		Sandboxes:           map[string]sandbox.Sandbox{},
		Apps:                map[string]apps.App{},
		Catalogs:            map[string]catalog.CatalogInfo{},
		Connections:         map[string]catalog.ConnectionInfo{},
		ExternalLocations:   map[string]catalog.ExternalLocationInfo{},
		Functions:           map[string]catalog.FunctionInfo{},
		// The workspace's own metastore, which metastores current and summary report.
		Metastores: map[string]catalog.MetastoreInfo{
			TestMetastore.MetastoreId: {
				MetastoreId: TestMetastore.MetastoreId,
				Name:        testMetastoreName,
				Region:      "us-west-2",
			},
		},
		Domains:   map[string]domains.Domain{},
		lakewatch: newLakewatchState(),

		Tables:                map[string]catalog.TableInfo{},
		Schemas:               map[string]catalog.SchemaInfo{},
		RegisteredModels:      map[string]catalog.RegisteredModelInfo{},
		OnlineTables:          map[string]catalog.OnlineTable{},
		Skills:                map[string]catalog.Skill{},
		ModelServices:         map[string]catalog.ModelService{},
		McpServices:           map[string]catalog.McpService{},
		McpUserCredentials:    map[string]catalog.McpServiceUserMappedCredential{},
		ModelProviderServices: map[string]catalog.ModelProviderService{},
		CatalogConfigs:        map[string]dataclassification.CatalogConfig{},
		KafkaConfigs:          map[string]ml.KafkaConfig{},
		Streams:               map[string]ml.Stream{},
		MaterializedFeatures:  map[string]ml.MaterializedFeature{},
		OnlineStores:          map[string]ml.OnlineStore{},
		PublishedTables:       map[string]publishedTable{},
		Features:              map[string]ml.Feature{},
		MaterializationSets:   map[string]ml.MaterializationSet{},
		Operations:            map[string]ml.Operation{},
		FeatureSpecs:          map[string]ml.FeatureSpec{},
		Volumes:               map[string]catalog.VolumeInfo{},
		Dashboards:            NewEventualMap[string, *fakeDashboard](eventualConsistency),
		PublishedDashboards:   map[string]dashboards.PublishedDashboard{},
		GenieSpaces:           map[string]*fakeGenieSpace{},
		GenieAgents:           map[string]genieagents.GenieAgent{},
		GenieAgentIDsInTrash:  map[string]bool{},
		ComputePolicies:       map[string]compute.ComputePolicy{},
		ZeroOpsAgents:         map[string]zeroops.ZeroOpsAgent{},
		ZeroOpsNotifications:  map[string]zeroops.ZeroOpsAgentNotificationSubscription{},

		MaterializationSetCreates: map[string]Response{},
		SqlWarehouses: map[string]sql.GetWarehouseResponse{
			TestDefaultWarehouseId: {
				Id:    TestDefaultWarehouseId,
				Name:  "DEFAULT Test SQL Warehouse",
				State: sql.StateRunning,
			},
		},
		ServingEndpoints:          map[string]serving.ServingEndpointDetailed{},
		VectorSearchEndpoints:     map[string]vectorsearch.EndpointInfo{},
		VectorSearchIndexes:       map[string]fakeVectorSearchIndex{},
		Repos:                     map[string]workspace.RepoInfo{},
		tokens:                    map[string]fakeToken{},
		gitCredentials:            map[int64]gitCredentials{},
		ipAccessLists:             map[string]settings.IpAccessListInfo{},
		SecretScopes:              map[string]workspace.SecretScope{},
		Secrets:                   map[string]map[string]string{},
		Acls:                      map[string][]workspace.AclItem{},
		WorkspaceSettings:         map[string]settingsv2.Setting{},
		NetworkingEndpoints:       map[string]networking.Endpoint{},
		AccountFederationPolicies: map[string]oauth2.FederationPolicy{},
		FailoverGroups:            map[string]disasterrecovery.FailoverGroup{},
		StableUrls:                map[string]disasterrecovery.StableUrl{},
		LogDeliveryConfigurations: map[string]billing.LogDeliveryConfiguration{},
		NotificationDestinations:  map[string]settings.NotificationDestination{},
		externalMetadata:          map[string]catalog.ExternalMetadata{},
		shares:                    map[string]*deltaShare{},
		providers:                 map[string]deltaProvider{},
		Recipients:                map[string]sharing.RecipientInfo{},
		RecipientActivationTokens: map[string]string{},
		Permissions:               map[string]iam.ObjectPermissions{},
		groupMembers:              map[string]map[string]bool{},
		scim:                      newSCIMStore(),
		RestrictedSharingGroups:   map[string]bool{},
		CustomAppIntegrations:     map[string]oauth2.GetCustomAppIntegrationOutput{},
		DatabaseInstances:         map[string]database.DatabaseInstance{},
		databaseRoles:             map[string]map[string]database.DatabaseInstanceRole{},
		DatabaseTables:            map[string]database.DatabaseTable{},
		DatabaseCatalogs:          map[string]database.DatabaseCatalog{},
		SyncedDatabaseTables:      map[string]database.SyncedDatabaseTable{},
		PostgresProjects:          map[string]postgres.Project{},
		PostgresBranches:          map[string]postgres.Branch{},
		PostgresCatalogs:          map[string]postgres.Catalog{},
		PostgresDatabases:         map[string]postgres.Database{},
		PostgresEndpoints:         map[string]postgres.Endpoint{},
		PostgresRoles:             map[string]postgres.Role{},
		PostgresSyncedTables:      map[string]postgres.SyncedTable{},
		PostgresSnapshotSchedules: map[string]postgres.SnapshotSchedule{},
		PostgresDataApis:          map[string]postgres.DataApi{},
		PostgresMigrations:        map[string]postgres.Migration{},
		PostgresAssessments:       map[string]postgres.Assessment{},
		PostgresSnapshots:         map[string]postgres.Snapshot{},
		PostgresCdfConfigs:        map[string]postgres.CdfConfig{},
		PostgresOperations:        map[string]postgres.Operation{},
		postgresRolePasswords:     map[string]string{},
		postgresImplicitBranches:  map[string]bool{},
		postgresImplicitEndpoints: map[string]bool{},
		clusterVenvs:              map[string]*clusterEnv{},
		DmsDeployments:            map[string]*DmsDeployment{},
		DmsDeploymentNodes:        map[string]string{},
		GitWebhookTriggers:        map[string]*fakeWebhookTrigger{},
		sqlQueries:                map[string]sql.Query{},
		sqlAlerts:                 map[string]sql.Alert{},
		queryVisualizations:       map[string][]sql.Visualization{},
		tagPolicies:               map[string]tags.TagPolicy{},
		ucMetadata:                map[string]*securableMetadata{},
		workspaceTags:             map[string]tags.TagAssignment{},
		principalSecrets:          map[string]oauth2.SecretInfo{},
		Alerts:                    map[string]sql.AlertV2{},
		PurgedAlertIDs:            map[string]bool{},
		DefaultWarehouseOverrides: map[string]sql.DefaultWarehouseOverride{},
		MarketplaceListings:       map[string]marketplace.Listing{},
		KnowledgePages:            map[string]*fakeKnowledgePage{},
		KnowledgeAssistants:       map[string]*fakeKnowledgeAssistant{},
		SupervisorAgents:          map[string]*fakeSupervisorAgent{},
		CustomLlms:                map[string]agentbricks.CustomLlm{},
		AiBatches:                 map[string]aifunctions.Batch{},
		CleanRooms:                map[string]cleanrooms.CleanRoom{},
		CleanRoomRules:            map[string][]cleanrooms.CleanRoomAutoApprovalRule{},
		CleanRoomAssets:           map[string][]cleanrooms.CleanRoomAsset{},
		ComputeMigrations:         map[string]computemigrations.Migration{},
		DeletedComputeMigrations:  map[string]computemigrations.Migration{},
		ComputeMigrationRequests:  map[string]string{},
		Experiments:               map[string]ml.GetExperimentResponse{},
		issueDetectionRuns:        map[string]*issueDetectionRun{},
		issues:                    map[string]ml.Issue{},
		loggedModels:              map[string]*ml.LoggedModel{},
		mlflowRuns:                map[string]*mlflowRun{},
		ModelRegistryModels:       map[string]*registryModel{},
		ModelRegistryWebhooks:     map[string]ml.RegistryWebhook{},
		Clusters: map[string]compute.ClusterDetails{
			// A running dedicated single-user cluster: the shape `ssh connect --cluster`
			// requires (ValidateClusterAccess rejects anything else), matching the cloud
			// TEST_DEFAULT_CLUSTER_ID this stands in for.
			TestDefaultClusterId: {
				ClusterId:        TestDefaultClusterId,
				ClusterName:      "DEFAULT Test Cluster",
				State:            compute.StateRunning,
				DataSecurityMode: compute.DataSecurityModeSingleUser,
				SingleUserName:   TestUser.UserName,
			},
		},
		InstancePools:    map[string]compute.GetInstancePool{},
		ClusterLibraries: map[string][]compute.Library{},
		ClusterPolicies: map[string]compute.Policy{
			// Seeded so the stateful list keeps backing the variable-lookup tests
			// (e.g. acceptance/bundle/variables/env_overrides resolves these by name).
			"5678": {PolicyId: "5678", Name: "wrong-cluster-policy"},
			"9876": {PolicyId: "9876", Name: "some-test-cluster-policy"},
		},
		VectorSearchIndexesPendingDeletion: map[string]int{},
		RegisteredModelVersions:            map[string]registeredModelVersions{},
		MarketplaceInstallations:           map[string]marketplace.InstallationDetail{},
		MarketplacePersonalizationRequests: map[string]marketplace.PersonalizationRequest{},
		MarketplaceProviders:               map[string]marketplace.ProviderInfo{},
		MarketplaceFiles:                   map[string]marketplace.FileInfo{},
		MarketplaceExchanges:               map[string]marketplace.Exchange{},
		MarketplaceExchangeFilters:         map[string]marketplace.ExchangeFilter{},
		MarketplaceExchangeListings:        map[string]marketplace.ExchangeListing{},
		RecipientFederationPolicies:        map[string]sharing.FederationPolicy{},
		clusterPendingEnforcements:         map[string]pendingClusterEnforcement{},
	}
	// Interactive computes are provisioned outside the policy API.
	s.ServerlessComputes = []compute.ServerlessCompute{
		{
			ServerlessComputeId: s.nextUUID(),
			Name:                "Default",
			IsDefault:           true,
			CanUse:              true,
			CreateTime:          nowTime(s),
		},
		{
			ServerlessComputeId: s.nextUUID(),
			Name:                "Analytics",
			CanUse:              true,
			CanManage:           true,
			CreateTime:          nowTime(s),
		},
	}
	return s
}

func (s *FakeWorkspace) CurrentUser() iam.User {
	if s != nil && s.isServicePrincipal {
		return TestUserSP
	} else {
		return TestUser
	}
}

func (s *FakeWorkspace) currentUserID() int64 {
	// Both test identities have a decimal ID.
	id, _ := strconv.ParseInt(s.CurrentUser().Id, 10, 64)
	return id
}

// gitInfoBlock is the git_info block get-status adds for return_git_info=true.
// workspace.ObjectInfo does not model it (the field is undocumented), so it is
// merged into the response separately, see withExtraFields.
//
// A Git folder that has Git CLI access does not store the git metadata on the
// workspace object, so Branch, HeadCommitID and URL are empty for one; only a
// standard Git folder reports them.
type gitInfoBlock struct {
	Branch       string `json:"branch,omitempty"`
	HeadCommitID string `json:"head_commit_id,omitempty"`
	ID           int64  `json:"id"`
	Path         string `json:"path"`
	URL          string `json:"url,omitempty"`
}

// withExtraFields returns info as an object with the given fields added, such as the
// git_info block or repos_export_format, which ObjectInfo has no field for.
//
// It cannot be a struct embedding workspace.ObjectInfo: ObjectInfo declares
// MarshalJSON, which gets promoted to the embedding struct, so the outer
// fields would be dropped from the output without any error. The
// intermediate map holds json.RawMessage rather than any, so that large ids do
// not lose precision by passing through float64.
func withExtraFields(info workspace.ObjectInfo, extra map[string]any) (any, error) {
	infoJSON, err := json.Marshal(info)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(infoJSON, &out); err != nil {
		return nil, err
	}
	for key, value := range extra {
		valueJSON, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		out[key] = valueJSON
	}
	return out, nil
}

// gitFolderFor returns the Git folder containing objectPath, which is the
// longest registered Git folder path that is a prefix of it. get-status reports
// the containing folder's metadata for paths inside a Git folder, not just for
// its root.
func (s *FakeWorkspace) gitFolderFor(objectPath string) (workspace.RepoInfo, bool) {
	longest := ""
	for repoPath := range s.repoIdByPath {
		if objectPath != repoPath && !strings.HasPrefix(objectPath, repoPath+"/") {
			continue
		}
		if len(repoPath) > len(longest) {
			longest = repoPath
		}
	}
	if longest == "" {
		return workspace.RepoInfo{}, false
	}
	return s.Repos[strconv.FormatInt(s.repoIdByPath[longest], 10)], true
}

// isGitCliFolder reports whether a Git folder at this path has Git CLI access.
// Those are materialized as plain DIRECTORY nodes outside /Repos, while a
// standard Git folder under /Repos keeps the REPO object type. The /Workspace
// mount prefix is optional on a request, so it is not part of the distinction.
func isGitCliFolder(repoPath string) bool {
	return !strings.HasPrefix(strings.TrimPrefix(repoPath, "/Workspace"), "/Repos/")
}

// cleanWorkspacePath returns the key an absolute workspace path from a request body or
// query string is stored and looked up under, with duplicate slashes and dot segments
// collapsed, as the real API resolves them. A relative path, which the real API
// rejects, is returned as is, so it matches nothing.
func cleanWorkspacePath(p string) string {
	if !strings.HasPrefix(p, "/") {
		return p
	}
	return path.Clean(p)
}

func (s *FakeWorkspace) WorkspaceGetStatus(requestPath string, returnGitInfo, returnExportInfo bool) Response {
	if !strings.HasPrefix(requestPath, "/") {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			fmt.Sprintf("Path (%s) doesn't start with '/'", requestPath))
	}

	defer s.LockUnlock()()

	// The real API collapses duplicate slashes, so look up the cleaned path.
	cleaned := path.Clean(requestPath)

	var info workspace.ObjectInfo
	var exportFormat workspace.ExportFormat
	// A Git folder root is reported as the repo, before any directory entry for
	// the same path: mkdirs of a path inside a Git folder seeds its ancestors,
	// which would otherwise shadow the root and report the wrong object id.
	if repoId, ok := s.repoIdByPath[cleaned]; ok {
		// Control-plane repos (under /Repos) report the REPO object type, while
		// Git-CLI-enabled folders elsewhere are materialized as plain DIRECTORY
		// nodes. Both resolve to a valid repo ID via the repos API.
		objectType := workspace.ObjectTypeRepo
		if isGitCliFolder(cleaned) {
			objectType = workspace.ObjectTypeDirectory
		}
		info = workspace.ObjectInfo{ObjectType: objectType, Path: cleaned, ObjectId: repoId}
	} else if dirInfo, ok := s.directories[cleaned]; ok {
		info = dirInfo
	} else if entry, ok := s.files[cleaned]; ok {
		info = entry.Info
		exportFormat = notebookExportFormat(entry)
	} else if entry, ok := s.dashboardEntry(cleaned); ok {
		info = entry.Info
	} else {
		// Match the real Workspace API wording, which echoes the requested path.
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Path (%s) doesn't exist.", requestPath)},
		}
	}

	// A doubled leading slash ("//Workspace/...", which some tests use to avoid
	// Windows path conversion) is sent to the backend verbatim, and it responds
	// with the "/Workspace" mount stripped from the path. A normal single-slash
	// "/Workspace/..." is preserved instead, so only strip the doubled form.
	if strings.HasPrefix(requestPath, "//Workspace/") {
		info.Path = strings.TrimPrefix(info.Path, "/Workspace")
	}

	extra := map[string]any{}
	if returnGitInfo {
		if repo, ok := s.gitFolderFor(cleaned); ok {
			// The real API reports the Git folder root without the /Workspace mount
			// prefix, whichever spelling the folder was created with.
			gi := gitInfoBlock{ID: repo.Id, Path: strings.TrimPrefix(repo.Path, "/Workspace")}
			if isGitCliFolder(repo.Path) {
				info.DirectoryInfo = &workspace.DirectoryInfo{IsGitFolder: true}
			} else {
				gi.Branch = repo.Branch
				gi.HeadCommitID = repo.HeadCommitId
				gi.URL = repo.Url
			}
			extra["git_info"] = gi
		}
	}
	if returnExportInfo && exportFormat != "" {
		extra["repos_export_format"] = exportFormat
	}
	if len(extra) == 0 {
		return Response{Body: info}
	}

	body, err := withExtraFields(info, extra)
	if err != nil {
		return Response{
			StatusCode: 500,
			Body:       fmt.Sprintf("internal error: %s", err),
		}
	}
	return Response{Body: body}
}

// notebookExportFormat returns the format get-status reports as repos_export_format
// for a notebook: the format it was imported in. It is empty for objects other than notebooks.
func notebookExportFormat(entry FileEntry) workspace.ExportFormat {
	if entry.Info.ObjectType != workspace.ObjectTypeNotebook {
		return ""
	}
	return entry.exportFormat
}

func (s *FakeWorkspace) WorkspaceList(listPath string) Response {
	defer s.LockUnlock()()

	// The real API collapses duplicate slashes, so look up the cleaned path.
	cleaned := cleanWorkspacePath(listPath)

	// The real API 404s on a missing path rather than reporting an empty directory.
	// Repos are listable but tracked outside s.directories, so admit them too.
	// The root always exists in a real workspace.
	// Listing a file or notebook returns that object alone.
	if entry, ok := s.files[cleaned]; ok {
		return Response{
			Body: workspace.ListResponse{Objects: []workspace.ObjectInfo{entry.Info}},
		}
	}

	_, isDir := s.directories[cleaned]
	_, isRepo := s.repoIdByPath[cleaned]
	if !isDir && !isRepo && cleaned != "/" {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Path (%s) doesn't exist.", listPath)},
		}
	}

	var objects []workspace.ObjectInfo

	for filePath, entry := range s.files {
		if path.Dir(filePath) == cleaned {
			objects = append(objects, entry.Info)
		}
	}
	for dirPath, dirInfo := range s.directories {
		if dirPath != cleaned && path.Dir(dirPath) == cleaned {
			objects = append(objects, dirInfo)
		}
	}

	slices.SortFunc(objects, func(a, b workspace.ObjectInfo) int {
		return strings.Compare(a.Path, b.Path)
	})

	return Response{
		Body: workspace.ListResponse{Objects: objects},
	}
}

// RecordSnapshot stores a create-request record for the snapshot at contentPath.
func (s *FakeWorkspace) RecordSnapshot(contentPath, relPath string, acl, canManage []map[string]any) {
	defer s.LockUnlock()()
	s.snapshots[contentPath] = &snapshotRecord{
		Dirty:     false,
		RelPath:   relPath,
		ACL:       acl,
		CanManage: canManage,
	}
}

// SnapshotDirty reports whether the immutable snapshot at contentPath was modified out of band,
// and whether a snapshot is recorded there at all.
func (s *FakeWorkspace) SnapshotDirty(contentPath string) (dirty, ok bool) {
	defer s.LockUnlock()()
	rec, ok := s.snapshots[contentPath]
	if !ok {
		return false, false
	}
	return rec.Dirty, true
}

// SnapshotInfo returns the stored create-request record for the snapshot at contentPath.
// ok is false when no snapshot is recorded there.
func (s *FakeWorkspace) SnapshotInfo(contentPath string) (*snapshotRecord, bool) {
	defer s.LockUnlock()()
	rec, ok := s.snapshots[contentPath]
	return rec, ok
}

// BreakGlassSnapshot marks the snapshot at contentPath dirty. The real API flips the flag when
// the glass is broken, not when a file changes: until then the content is read-only to callers.
// ok is false when no snapshot is recorded there.
func (s *FakeWorkspace) BreakGlassSnapshot(contentPath string) (ok bool) {
	defer s.LockUnlock()()
	rec, ok := s.snapshots[contentPath]
	if ok {
		rec.Dirty = true
	}
	return ok
}

func (s *FakeWorkspace) WorkspaceMkdirs(request workspace.Mkdirs) {
	defer s.LockUnlock()()
	// The real mkdirs API creates all intermediate directories ("mkdir -p"),
	// so seed every ancestor up to the root.
	// Keys are stored cleaned, as get-status, list and delete look them up.
	for dir := cleanWorkspacePath(request.Path); dir != "/" && dir != "" && dir != "."; dir = path.Dir(dir) {
		if _, exists := s.directories[dir]; !exists {
			s.directories[dir] = workspace.ObjectInfo{
				ObjectType: "DIRECTORY",
				Path:       dir,
				ObjectId:   s.nextTreenodeID(),
			}
		}
	}
}

// WorkspaceExport returns the body of GET /api/2.0/workspace/export for path in
// format, nil when nothing is at path, or a non-zero Response when the real API
// rejects the export.
func (s *FakeWorkspace) WorkspaceExport(path string, format workspace.ExportFormat) ([]byte, Response) {
	path = cleanWorkspacePath(path)
	defer s.LockUnlock()()
	if _, isDir := s.directories[path]; isDir {
		return exportDirectory(path), Response{}
	}
	entry, ok := s.files[path]
	if !ok {
		return nil, Response{}
	}
	return exportObject(path, entry, format)
}

// exportDirectory mimics the real API, which exports a directory as a ZIP archive even with
// direct_download=true. Only the directory's own entry is included: callers just need to see
// that they got an archive rather than a file.
func exportDirectory(dirPath string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if _, err := zw.Create(path.Base(dirPath) + "/"); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// purgeTrashedDashboards removes the trashed dashboards whose files are at or under p: a workspace
// delete of a trashed dashboard's file deletes the dashboard for good (AWS, 2026-12). The caller
// must hold the lock.
func (s *FakeWorkspace) purgeTrashedDashboards(p string) {
	for filePath, entry := range s.files {
		if entry.Info.ObjectType != workspace.ObjectTypeDashboard || !isAtOrUnder(filePath, p) {
			continue
		}
		if d, ok := s.Dashboards.ReadStrong(entry.Info.ResourceId); ok && d.LifecycleState == dashboards.LifecycleStateTrashed {
			s.Dashboards.Delete(entry.Info.ResourceId)
		}
	}
}

// WorkspaceDelete implements POST /api/2.0/workspace/delete. As in the real API, a
// non-recursive delete of a directory that still has children fails instead of removing
// it, which is what lets a caller delete a directory only if it is empty, and a delete
// of a path where nothing exists is a 404.
func (s *FakeWorkspace) WorkspaceDelete(requestPath string, recursive bool) Response {
	defer s.LockUnlock()()
	// The real API collapses duplicate slashes, as in get-status.
	cleaned := cleanWorkspacePath(requestPath)
	// Resolve the dashboard alias the way get-status does: only when no object is at the path itself.
	_, fileExists := s.files[cleaned]
	_, dirExists := s.directories[cleaned]
	if !fileExists && !dirExists && strings.HasPrefix(cleaned, "/") {
		if dashboard, ok := s.dashboardEntry(cleaned); ok {
			cleaned = dashboard.Info.Path
		}
	}
	_, isFile := s.files[cleaned]
	_, isDir := s.directories[cleaned]
	_, isRepo := s.repoIdByPath[cleaned]
	if !isFile && !isDir && !isRepo {
		return apiError(404, "RESOURCE_DOES_NOT_EXIST",
			fmt.Sprintf("Path (%s) doesn't exist.", requestPath))
	}
	if !recursive {
		// A Git folder holds its clone, which the fake doesn't model; the real API answers
		// a non-recursive delete of one with a cloned repository like this.
		if isRepo || (isDir && s.hasChildren(cleaned)) {
			return apiError(400, "DIRECTORY_NOT_EMPTY",
				"Folder ("+requestPath+") is not empty")
		}
		s.purgeTrashedDashboards(cleaned)
		delete(s.files, cleaned)
		delete(s.directories, cleaned)
	} else {
		s.purgeTrashedDashboards(cleaned)
		// Only the path and what lives under it: a sibling sharing the name as a
		// prefix ("dir2" next to "dir") stays.
		s.removePathsUnder(cleaned)
		for repoPath, repoId := range s.repoIdByPath {
			if isAtOrUnder(repoPath, cleaned) {
				delete(s.repoIdByPath, repoPath)
				delete(s.Repos, strconv.FormatInt(repoId, 10))
			}
		}
	}
	return Response{}
}

// isAtOrUnder reports whether p is root or a path below it. A sibling that only shares
// root's name as a prefix ("dir2" next to "dir") is neither.
func isAtOrUnder(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+"/")
}

// removePathsUnder deletes the files and directories at root and below it. The caller
// must hold the lock.
func (s *FakeWorkspace) removePathsUnder(root string) {
	for p := range s.files {
		if isAtOrUnder(p, root) {
			delete(s.files, p)
		}
	}
	for p := range s.directories {
		if isAtOrUnder(p, root) {
			delete(s.directories, p)
		}
	}
}

// hasChildren reports whether any file, directory or Git folder lives under dirPath. Callers
// must hold the lock.
func (s *FakeWorkspace) hasChildren(dirPath string) bool {
	prefix := dirPath + "/"
	for repoPath := range s.repoIdByPath {
		if strings.HasPrefix(repoPath, prefix) {
			return true
		}
	}
	for key := range s.files {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	for key := range s.directories {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// notebookSourceMarker is the text that makes the workspace import a source
// file as a notebook.
const notebookSourceMarker = "Databricks notebook source"

// notebookDetectionLength is how many leading bytes the workspace reads to
// classify a source file (NOTEBOOK_IDENTIFIER_BUFFER_LENGTH in universe).
const notebookDetectionLength = 200

// Source notebook languages by extension. The workspace matches the extension
// case-insensitively, so ".R", the conventional spelling for R sources, counts too.
var sourceNotebookLanguages = map[string]workspace.Language{
	".py":    workspace.LanguagePython,
	".sql":   workspace.LanguageSql,
	".scala": workspace.LanguageScala,
	".r":     workspace.LanguageR,
}

// notebookDetector reports whether body uploaded at filePath is imported as a
// notebook, and in which language.
type notebookDetector func(filePath string, body []byte) (workspace.Language, bool)

// detectLegacyNotebook mirrors the legacy import-file endpoint, which looks for
// the marker on the first line only (NotebookUtils.checkSourceFileNotebook in
// universe). A valid Jupyter notebook is imported as a notebook named without
// its .ipynb extension. Designer and query files (.designer.ipynb,
// .lwquery.ipynb) are other asset types and are not modeled here.
func detectLegacyNotebook(filePath string, body []byte) (workspace.Language, bool) {
	lower := strings.ToLower(filePath)
	if path.Ext(lower) == notebook.ExtensionJupyter && !strings.HasSuffix(lower, notebook.ExtensionDesigner) && !strings.HasSuffix(lower, ".lwquery.ipynb") {
		return detectJupyterNotebook(filePath, body)
	}
	language, ok := sourceNotebookLanguages[strings.ToLower(path.Ext(filePath))]
	firstLine, _, _ := bytes.Cut(notebookDetectionPrefix(body), []byte("\n"))
	return language, ok && bytes.Contains(firstLine, []byte(notebookSourceMarker))
}

// detectJupyterNotebook reports whether body is a valid Jupyter notebook and
// the language the workspace object reports for it. The real import reports
// PYTHON for every Jupyter notebook, whatever its metadata says; the content
// language is jupyterContentLanguage.
func detectJupyterNotebook(filePath string, body []byte) (workspace.Language, bool) {
	isNotebook, _, err := notebook.DetectBytes(filePath, body)
	if err != nil || !isNotebook {
		return "", false
	}
	return workspace.LanguagePython, true
}

// jupyterContentLanguage returns the language the real export uses for a
// Jupyter notebook's content (the SOURCE comment syntax and the JUPYTER
// language metadata): metadata.language_info.name, else the language in its
// Databricks metadata, else Python.
func jupyterContentLanguage(body []byte) workspace.Language {
	var nb struct {
		Metadata struct {
			LanguageInfo struct {
				Name string `json:"name"`
			} `json:"language_info"`
			Databricks struct {
				Language string `json:"language"`
			} `json:"application/vnd.databricks.v1+notebook"`
		} `json:"metadata"`
	}
	if json.Unmarshal(body, &nb) != nil {
		return workspace.LanguagePython
	}
	for _, name := range []string{nb.Metadata.LanguageInfo.Name, nb.Metadata.Databricks.Language} {
		if language := notebook.LanguageFromJupyterName(strings.ToLower(name)); language != "" {
			return language
		}
	}
	return workspace.LanguagePython
}

// detectAutoNotebook mirrors /workspace/import with format=AUTO, which finds the
// marker on any line of the leading bytes.
func detectAutoNotebook(filePath string, body []byte) (workspace.Language, bool) {
	language, ok := sourceNotebookLanguages[strings.ToLower(path.Ext(filePath))]
	return language, ok && bytes.Contains(notebookDetectionPrefix(body), []byte(notebookSourceMarker))
}

func notebookDetectionPrefix(body []byte) []byte {
	return body[:min(len(body), notebookDetectionLength)]
}

// notebookSourceName returns the name a notebook reserves next to it: SQL
// notebook "x" reserves "x.sql", so a file "x.sql" and notebook "x" can't coexist.
func notebookSourceName(notebookPath string, language workspace.Language) string {
	for ext, l := range sourceNotebookLanguages {
		if l == language {
			return notebookPath + ext
		}
	}
	return ""
}

// importConflicts holds an endpoint's responses for an import that would
// replace an object of another type. Overwrite never changes an object's type.
type importConflicts struct {
	// nameTaken is returned when a notebook's source name is taken by a file or directory.
	nameTaken func(requestPath, name string) Response
	// notebookTaken is returned when a file's path is an existing notebook's source name.
	notebookTaken func(filePath string) Response
	// notebookExists is returned when a notebook import without overwrite finds a
	// file or notebook at the notebook's path.
	notebookExists func(requestPath, notebookPath string) Response
}

var workspaceImportConflicts = importConflicts{
	nameTaken:      workspaceImportNameTaken,
	notebookTaken:  workspaceImportNotebookTaken,
	notebookExists: workspaceImportNotebookExists,
}

// workspaceImportNotebookExists is what /workspace/import returns for a notebook
// whose path is taken and overwrite is not set.
func workspaceImportNotebookExists(_, notebookPath string) Response {
	return importAlreadyExists(notebookPath + " already exists. Please pass overwrite=true to overwrite it.")
}

func workspaceImportNameTaken(_, name string) Response {
	return apiError(http.StatusBadRequest, "RESOURCE_ALREADY_EXISTS",
		fmt.Sprintf("Node named '%s' already exists", name))
}

func workspaceImportNotebookTaken(string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]any{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    "Requested node type [FILE] is different from the existing node type [NOTEBOOK]",
			"details": []map[string]any{
				{
					"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
					"reason": "WORKSPACE_OBJECT_TYPE_MISMATCH",
					"domain": "workspace.databricks.com",
				},
			},
		},
	}
}

var importFileConflicts = importConflicts{
	nameTaken:      importFileNameTaken,
	notebookTaken:  importFileNotebookTaken,
	notebookExists: importFileNotebookExists,
}

// importFileNotebookExists is what the legacy endpoint returns for a notebook
// whose path is taken: a 400 with the error code only in the message.
func importFileNotebookExists(requestPath, notebookPath string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"message": fmt.Sprintf("Request failed for POST %s: RESOURCE_ALREADY_EXISTS: %s already exists. Please pass overwrite=true to overwrite it.", requestPath, notebookPath),
		},
	}
}

// importFileNameTaken wraps the notebook import error the way the legacy
// endpoint does: in the message, without an error code.
func importFileNameTaken(requestPath, name string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"message": fmt.Sprintf("Request failed for POST %s: RESOURCE_ALREADY_EXISTS: Node named '%s' already exists", requestPath, name),
		},
	}
}

func importFileNotebookTaken(filePath string) Response {
	return Response{
		StatusCode: http.StatusConflict,
		Body: map[string]string{
			"message": fmt.Sprintf("Creating file failed. An item with path %s already exists", filePath),
		},
	}
}

// WorkspaceFilesImportFile mirrors the legacy import-file endpoint.
func (s *FakeWorkspace) WorkspaceFilesImportFile(filePath string, body []byte, overwrite bool) Response {
	// The endpoint matches this extension case-sensitively.
	if path.Ext(filePath) == ".zip" {
		return s.importFileZip(filePath, body, overwrite)
	}
	return s.importFile(filePath, body, overwrite, detectLegacyNotebook, importFileConflicts)
}

// importFileZip mirrors import-file for a .zip (importZipFile in universe): each
// entry is imported into the archive's parent folder, the archive itself is not
// stored, and directories must have their own entry.
func (s *FakeWorkspace) importFileZip(zipPath string, body []byte, overwrite bool) Response {
	zipPath = filesapi.CleanFilesPath(zipPath)

	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       map[string]string{"message": "Failed to unzip with error: " + err.Error()},
		}
	}

	parent := path.Dir(zipPath)
	for _, entry := range zr.File {
		// macOS archives carry an extra __MACOSX directory.
		if strings.HasPrefix(entry.Name, "__MACOSX") {
			continue
		}
		entryPath := path.Join(parent, entry.Name)
		if entry.FileInfo().IsDir() {
			s.WorkspaceMkdirs(workspace.Mkdirs{Path: entryPath})
			continue
		}
		if strings.HasSuffix(entry.Name, ".zip") {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body:       map[string]string{"message": fmt.Sprintf("Request failed for POST %s: don't support importing nested zip files", zipPath)},
			}
		}
		data, err := readZipEntry(entry)
		if err != nil {
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{"message": err.Error()}}
		}
		if resp := s.importFile(entryPath, data, overwrite, detectLegacyNotebook, importFileConflicts); resp.StatusCode != 0 {
			return resp
		}
	}
	return Response{}
}

// WorkspaceImportAutoFile mirrors /workspace/import with format=AUTO for a
// file that is not an archive or another asset type.
func (s *FakeWorkspace) WorkspaceImportAutoFile(filePath string, body []byte, overwrite bool) Response {
	return s.importFile(filePath, body, overwrite, detectAutoNotebook, workspaceImportConflicts)
}

// WorkspaceImportZipFolder mirrors /workspace/import with format=AUTO for a .zip path
// (ZipImporter in universe): the archive is extracted into a new folder at the path
// without its .zip extension. An existing object at that path is never overwritten.
func (s *FakeWorkspace) WorkspaceImportZipFolder(zipPath string, body []byte, overwrite bool) Response {
	if !strings.HasPrefix(zipPath, "/") {
		zipPath = "/" + zipPath
	}
	targetDir := strings.TrimSuffix(zipPath, ".zip")

	exists := func() bool {
		defer s.LockUnlock()()
		_, isDir := s.directories[targetDir]
		_, isFile := s.files[targetDir]
		return isDir || isFile
	}()
	if exists {
		if overwrite {
			return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
				"Overwrite cannot be used for AUTO format when importing a folder.")
		}
		return importAlreadyExists(targetDir + " already exists. Please pass overwrite=true to overwrite it.")
	}

	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return apiError(http.StatusBadRequest, "BAD_REQUEST",
			"Failed to unzip with error: "+err.Error())
	}

	var entries []*zip.File
	roots := map[string]bool{}
	for _, entry := range zr.File {
		if strings.HasPrefix(entry.Name, "__MACOSX") || entry.Name == "manifest.mf" {
			continue
		}
		entries = append(entries, entry)
		if root, _, _ := strings.Cut(entry.Name, "/"); root != "" {
			roots[root] = true
		}
	}

	// With a single root the archive's top-level directory is renamed to the target
	// directory; with several roots they are all placed inside it.
	baseDir, dirName := path.Split(targetDir)
	rebase := func(name string) string {
		if len(roots) > 1 {
			return dirName + "/" + name
		}
		if _, rest, ok := strings.Cut(name, "/"); ok {
			return dirName + "/" + rest
		}
		return name
	}

	s.WorkspaceMkdirs(workspace.Mkdirs{Path: targetDir})
	for _, entry := range entries {
		entryPath := path.Join(baseDir, rebase(entry.Name))
		if entry.FileInfo().IsDir() {
			s.WorkspaceMkdirs(workspace.Mkdirs{Path: entryPath})
			continue
		}
		data, err := readZipEntry(entry)
		if err != nil {
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{"message": err.Error()}}
		}
		if resp := s.importFile(entryPath, data, false, detectAutoNotebook, workspaceImportConflicts); resp.StatusCode != 0 {
			return resp
		}
	}
	return Response{}
}

func readZipEntry(entry *zip.File) ([]byte, error) {
	rc, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// WorkspaceImportRawFile stores body as a file without notebook detection, as
// /workspace/import does for format=RAW.
func (s *FakeWorkspace) WorkspaceImportRawFile(filePath string, body []byte, overwrite bool) Response {
	return s.importFile(filePath, body, overwrite, nil, workspaceImportConflicts)
}

// importFile stores body at filePath, as a notebook if detect says so. A nil
// detect always stores a file.
func (s *FakeWorkspace) importFile(filePath string, body []byte, overwrite bool, detect notebookDetector, conflicts importConflicts) Response {
	// Keys are stored cleaned, as get-status, list and delete look them up.
	filePath = filesapi.CleanFilesPath(filePath)

	defer s.LockUnlock()()
	return s.importFileLocked(filePath, body, overwrite, detect, conflicts)
}

// importFileLocked is importFile for a caller that holds the lock; filePath is absolute.
func (s *FakeWorkspace) importFileLocked(filePath string, body []byte, overwrite bool, detect notebookDetector, conflicts importConflicts) Response {
	if resp, ok := s.requireParentDirectory(filePath); !ok {
		return resp
	}

	var language workspace.Language
	isNotebook := false
	if detect != nil {
		language, isNotebook = detect(filePath, body)
	}
	// Notebooks are stripped of their extension by the workspace import API.
	notebookPath := strings.TrimSuffix(filePath, path.Ext(filePath))

	// A notebook upload onto a file at its exact source name (x.py for a Python
	// notebook x) gets the storeNotebook name-taken answer, as the real API gives,
	// with or without overwrite. Any other occupied path is a 409.
	if !overwrite && (!isNotebook || filePath != notebookSourceName(notebookPath, language)) {
		if _, exists := s.files[filePath]; exists {
			return Response{
				StatusCode: 409,
				Body:       map[string]string{"message": fmt.Sprintf("File already exists at (%s).", filePath)},
			}
		}
	}

	if isNotebook {
		format := workspace.ExportFormatSource
		if strings.EqualFold(path.Ext(filePath), notebook.ExtensionJupyter) {
			format = workspace.ExportFormatJupyter
		}
		return s.storeNotebook(filePath, notebookPath, body, language, format, overwrite, conflicts)
	}

	if s.isNotebookSourceName(filePath) {
		return conflicts.notebookTaken(filePath)
	}

	// The endpoint does not set language for files, so we omit that
	// here as well.
	// ref: https://docs.databricks.com/api/workspace/workspace/getstatus#language
	s.files[filePath] = FileEntry{
		Info: s.writtenObjectInfo(workspace.ObjectInfo{
			ObjectType: "FILE",
			Path:       filePath,
		}),
		Data:     body,
		Modified: s.nextModifiedLocked(),
	}
	return Response{}
}

// storeNotebook stores a notebook at notebookPath unless a file or directory
// holds its source name, or a file or notebook is at notebookPath and overwrite
// is not set. The caller must hold the lock.
func (s *FakeWorkspace) storeNotebook(requestPath, notebookPath string, body []byte, language workspace.Language, format workspace.ExportFormat, overwrite bool, conflicts importConflicts) Response {
	if _, exists := s.files[notebookPath]; exists && !overwrite {
		return conflicts.notebookExists(requestPath, notebookPath)
	}
	sourceName := notebookSourceName(notebookPath, language)
	_, isFile := s.files[sourceName]
	_, isDir := s.directories[sourceName]
	if isFile || isDir {
		return conflicts.nameTaken(requestPath, path.Base(sourceName))
	}

	s.files[notebookPath] = FileEntry{
		Info: s.writtenObjectInfo(workspace.ObjectInfo{
			ObjectType: "NOTEBOOK",
			Path:       notebookPath,
			Language:   language,
		}),
		Data:         body,
		exportFormat: format,
		Modified:     s.nextModifiedLocked(),
	}
	return Response{}
}

// writtenObjectInfo stamps info, a file or notebook about to be stored at info.Path,
// with a new object id and the timestamps the real API reports: created_at of the
// first write (kept on overwrite) and modified_at of this one. The caller must hold
// the lock.
func (s *FakeWorkspace) writtenObjectInfo(info workspace.ObjectInfo) workspace.ObjectInfo {
	now := s.nowMilli()
	info.ObjectId = s.nextTreenodeID()
	info.CreatedAt = now
	if existing, ok := s.files[info.Path]; ok && existing.Info.CreatedAt != 0 {
		info.CreatedAt = existing.Info.CreatedAt
	}
	info.ModifiedAt = now
	return info
}

// isNotebookSourceName reports whether filePath is the source name of an
// existing notebook. The caller must hold the lock.
func (s *FakeWorkspace) isNotebookSourceName(filePath string) bool {
	ext := path.Ext(filePath)
	if ext == "" {
		return false
	}
	notebookPath := strings.TrimSuffix(filePath, ext)
	entry, ok := s.files[notebookPath]
	return ok && entry.Info.ObjectType == workspace.ObjectTypeNotebook &&
		strings.EqualFold(notebookSourceName(notebookPath, entry.Info.Language), filePath)
}

// requireParentDirectory returns a 404 response when objectPath's parent
// directory does not exist. The real import API does not create missing parents;
// callers get "mkdir -p" semantics only by first calling /workspace/mkdirs (see
// WorkspaceFilesClient.Write, which mkdirs and retries on this 404). ok is false
// when the returned response should be sent to the client. The caller must hold
// the lock.
func (s *FakeWorkspace) requireParentDirectory(objectPath string) (Response, bool) {
	parent := path.Dir(objectPath)
	if parent == "/" {
		return Response{}, true
	}
	if _, exists := s.directories[parent]; !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The parent folder (%s) does not exist.", parent)},
		}, false
	}
	return Response{}, true
}

// WorkspaceImportNotebook stores a notebook imported with the SOURCE or JUPYTER format.
// Unlike AUTO format, these keep the path as-is (no extension stripping) and
// the notebook language is provided explicitly rather than sniffed from a
// "# Databricks notebook source" header.
func (s *FakeWorkspace) WorkspaceImportNotebook(filePath string, body []byte, language workspace.Language, format workspace.ExportFormat, overwrite bool) Response {
	filePath = filesapi.CleanFilesPath(filePath)

	defer s.LockUnlock()()

	if resp, ok := s.requireParentDirectory(filePath); !ok {
		return resp
	}

	return s.storeNotebook(filePath, filePath, body, language, format, overwrite, workspaceImportConflicts)
}

func (s *FakeWorkspace) WorkspaceFilesExportFile(path string) []byte {
	path = filesapi.CleanFilesPath(path)

	defer s.LockUnlock()()

	return s.files[path].Data
}

// FileExists checks if a file exists at the given path.
func (s *FakeWorkspace) FileExists(path string) bool {
	path = filesapi.CleanFilesPath(path)

	defer s.LockUnlock()()

	_, exists := s.files[path]
	return exists
}

// DirectoryExists checks if a directory exists at the given path.
func (s *FakeWorkspace) DirectoryExists(path string) bool {
	path = filesapi.CleanFilesPath(path)

	defer s.LockUnlock()()

	_, exists := s.directories[path]
	return exists
}

// clusterEnv represents a cached Python venv for an existing cluster.
type clusterEnv struct {
	dir           string          // base temp directory containing the venv
	venvDir       string          // path to .venv inside dir
	installedLibs map[string]bool // workspace paths of already-installed wheels
}

// Cleanup removes all cached cluster venvs.
func (s *FakeWorkspace) Cleanup() {
	for _, env := range s.clusterVenvs {
		os.RemoveAll(env.dir)
	}
}

// jsonConvert saves input to a value pointed by output
func jsonConvert(input, output any) error {
	writer := new(bytes.Buffer)
	encoder := json.NewEncoder(writer)
	err := encoder.Encode(input)
	if err != nil {
		return fmt.Errorf("failed to encode: %w", err)
	}

	decoder := json.NewDecoder(writer)
	err = decoder.Decode(output)
	if err != nil {
		return fmt.Errorf("failed to decode: %w", err)
	}

	return nil
}
