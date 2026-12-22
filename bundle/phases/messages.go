package phases

// Messages for bundle deploy.
const (
	adoptGrantsMessage = `
This deployment will adopt the following existing grants. Principals and privileges absent from the configuration will be revoked:`

	deleteOrRecreateSchemaMessage = `
This action will result in the deletion or recreation of the following UC schemas. Any underlying data may be lost:`

	deleteOrRecreatePipelineMessage = `
This action will result in the deletion or recreation of the following Lakeflow Spark Declarative Pipelines along with the
Streaming Tables (STs) and Materialized Views (MVs) managed by them. Recreating the pipelines will
restore the defined STs and MVs through full refresh. Note that recreation is necessary when pipeline
properties such as the 'catalog' or 'storage' are changed:`

	deleteOrRecreateVolumeMessage = `
This action will result in the deletion or recreation of the following volumes.
For managed volumes, the files stored in the volume are also deleted from your
cloud tenant within 30 days. For external volumes, the metadata about the volume
is removed from the catalog, but the underlying files are not deleted:`

	deleteOrRecreateDashboardMessage = `
This action will result in the deletion or recreation of the following dashboards.
This will result in changed IDs and permanent URLs of the dashboards that will be recreated:`

	deleteOrRecreateDatabaseInstanceMessage = `
This action will result in the deletion or recreation of the following Lakebase database instances.
All data stored in them will be permanently lost:`

	deleteOrRecreateSyncedDatabaseTableMessage = `
This action will result in the deletion or recreation of the following synced database tables.
The synced data in the destination database will be lost (the source table is preserved):`

	deleteOrRecreatePostgresProjectMessage = `
This action will result in the deletion or recreation of the following Lakebase projects along with
all their branches, databases, and endpoints. All data stored in them will be permanently lost:`

	deleteOrRecreatePostgresBranchMessage = `
This action will result in the deletion or recreation of the following Lakebase branches.
All data stored in them will be permanently lost:`

	deleteOrRecreatePostgresDatabaseMessage = `
This action will result in the deletion or recreation of the following Lakebase databases.
All data stored in them will be permanently lost:`

	deleteOrRecreateVectorSearchIndexMessage = `
This action will result in the deletion or recreation of the following Vector Search indexes.
Recreating a Delta Sync index re-runs the full embedding pipeline; recreating a Direct Access
index drops all upserted vectors. Both can be expensive to rebuild:`

	deleteOrRecreateGenieSpaceMessage = `
This action will result in the deletion or recreation of the following Genie spaces.
The conversation history attached to a deleted space is permanently lost:`

	deleteOrRecreateGenieAgentMessage = `
This action will result in the deletion or recreation of the following Genie agents.
The conversation history attached to a deleted agent is permanently lost:`

	deleteOrRecreateZeroOpsAgentMessage = `
This action will result in the deletion or recreation of the following ZeroOps agents.
A deleted agent and the insights it has produced are permanently lost:`
	deleteOrRecreateServicePrincipalMessage = `
This action will result in the deletion or recreation of the following service principals.
A service principal removed from the workspace stops authenticating, and every job, pipeline or
other resource that runs as it fails. A recreated service principal also loses the group
memberships, roles and entitlements given to it outside the bundle, and gets a new application ID:`

	deleteOrRecreateMaterializationSetMessage = `
This action will result in the deletion or recreation of the following materialization sets.
Every materialized feature in a recreated set is dropped and recomputed from scratch, including
the members whose configuration did not change:`

	deleteOrRecreateFeatureMessage = `
This action will result in the deletion or recreation of the following Feature Views.
A Feature View that has materialized features in a materialization set cannot be deleted or
recreated. Remove its materialized features from the set in a separate deploy first, then delete
or recreate the Feature View. Deleting or recreating a Feature View that a FeatureSpec serves is
not blocked, and leaves the FeatureSpec stale:`

	deleteOrRecreateFeatureSpecMessage = `
This action will result in the deletion or recreation of the following FeatureSpecs.
Feature Serving endpoints and training code that use a deleted FeatureSpec can no longer
load it, and a recreated one loses the grants the bundle does not declare:`
)

// DataLossWarning is the warning shown when a non-interactive command is about
// to delete data-bearing resources.
const DataLossWarning = "Deleting data assets such as schemas, pipelines, or volumes may cause permanent data loss and should be carefully reviewed."

// TerraformStateRemovedMessage is the error text shown when a command that does not
// migrate on its own (bind, unbind) finds an existing Terraform state. The Terraform
// deployment engine was removed in v1.20.0; "bundle deploy" migrates the state to the
// direct engine or the Terraform engine must be used by running an older CLI version.
const TerraformStateRemovedMessage = `this deployment's state uses the Terraform engine, which has been removed in Databricks CLI v1.20.0

Run "databricks bundle deploy" to migrate the state to the direct engine, or install Databricks CLI v1.19.x`

// Messages for bundle destroy.
const (
	deleteSchemaMessage = `This action will result in the deletion of the following UC schemas. Any underlying data may be lost:`

	deletePipelineWithCascadeMessage = `This action will result in the deletion of the following Lakeflow Spark Declarative Pipelines along with the
Streaming Tables (STs) and Materialized Views (MVs) managed by them. Set 'cascade_on_destroy: false' on a pipeline to retain datasets on pipeline deletion:`

	deletePipelineNoCascadeMessage = `This action will result in the deletion of the following Lakeflow Spark Declarative Pipelines.
The Streaming Tables (STs) and Materialized Views (MVs) managed by them are retained, as 'cascade_on_destroy' is set to false:`

	deleteVolumeMessage = `This action will result in the deletion of the following volumes.
For managed volumes, the files stored in the volume are also deleted from your
cloud tenant within 30 days. For external volumes, the metadata about the volume
is removed from the catalog, but the underlying files are not deleted:`

	deleteDatabaseInstanceMessage = `This action will result in the deletion of the following Lakebase database instances.
All data stored in them will be permanently lost:`

	deleteSyncedDatabaseTableMessage = `This action will result in the deletion of the following synced database tables.
The synced data in the destination database will be lost (the source table is preserved):`

	deletePostgresProjectMessage = `This action will result in the deletion of the following Lakebase projects along with
all their branches, databases, and endpoints. All data stored in them will be permanently lost:`

	deletePostgresBranchMessage = `This action will result in the deletion of the following Lakebase branches.
All data stored in them will be permanently lost:`

	deletePostgresDatabaseMessage = `This action will result in the deletion of the following Lakebase databases.
All data stored in them will be permanently lost:`

	deleteVectorSearchIndexMessage = `This action will result in the deletion of the following Vector Search indexes.
For Delta Sync indexes, the source Delta Table is preserved but the embedding pipeline is removed.
For Direct Access indexes, all upserted vectors are permanently lost:`

	deleteGenieSpaceMessage = `This action will result in the deletion of the following Genie spaces.
The conversation history attached to them is permanently lost:`

	deleteServicePrincipalMessage = `This action will result in the deletion of the following service principals, which are removed from the workspace, stop authenticating, and fail every job or other resource that runs as them:`

	deleteGenieAgentMessage = `This action will result in the deletion of the following Genie agents.
The conversation history attached to them is permanently lost:`

	deleteZeroOpsAgentMessage = `This action will result in the deletion of the following ZeroOps agents.
The agents and the insights they have produced are permanently lost:`

	deleteFeatureMessage = `This action will result in the deletion of the following Feature Views.
Deleting a Feature View that a FeatureSpec serves is not blocked, and leaves the FeatureSpec stale:`

	deleteFeatureSpecMessage = `This action will result in the deletion of the following FeatureSpecs.
Feature Serving endpoints and training code that use them can no longer load them:`
)
