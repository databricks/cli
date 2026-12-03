package sdkgoparity

import (
	"context"

	accessmanagementv1 "github.com/databricks/sdk-go/accessmanagement/v1"
	agentkitv1 "github.com/databricks/sdk-go/agentkit/v1"
	aifunctionsv1 "github.com/databricks/sdk-go/aifunctions/v1"
	aigatewayv1 "github.com/databricks/sdk-go/aigateway/v1"
	aisearchv1 "github.com/databricks/sdk-go/aisearch/v1"
	alertsv1 "github.com/databricks/sdk-go/alerts/v1"
	alertsv2 "github.com/databricks/sdk-go/alerts/v2"
	appsv1 "github.com/databricks/sdk-go/apps/v1"
	authenticationv1 "github.com/databricks/sdk-go/authentication/v1"
	budgetpolicyv1 "github.com/databricks/sdk-go/budgetpolicy/v1"
	budgetsv1 "github.com/databricks/sdk-go/budgets/v1"
	cleanroomsv1 "github.com/databricks/sdk-go/cleanrooms/v1"
	clusterlibrariesv2 "github.com/databricks/sdk-go/clusterlibraries/v2"
	clusterpoliciesv2 "github.com/databricks/sdk-go/clusterpolicies/v2"
	clustersv2 "github.com/databricks/sdk-go/clusters/v2"
	commandexecutionv2 "github.com/databricks/sdk-go/commandexecution/v2"
	computemigrationsv1 "github.com/databricks/sdk-go/computemigrations/v1"
	customllmsv1 "github.com/databricks/sdk-go/customllms/v1"
	databasev1 "github.com/databricks/sdk-go/database/v1"
	dataclassificationv1 "github.com/databricks/sdk-go/dataclassification/v1"
	dataqualityv1 "github.com/databricks/sdk-go/dataquality/v1"
	disasterrecoveryv1 "github.com/databricks/sdk-go/disasterrecovery/v1"
	domainsv1 "github.com/databricks/sdk-go/domains/v1"
	environmentsv1 "github.com/databricks/sdk-go/environments/v1"
	experimentsv1 "github.com/databricks/sdk-go/experiments/v1"
	featuresv1 "github.com/databricks/sdk-go/features/v1"
	featurestorev1 "github.com/databricks/sdk-go/featurestore/v1"
	filesv2 "github.com/databricks/sdk-go/files/v2"
	forecastingv1 "github.com/databricks/sdk-go/forecasting/v1"
	geniev1 "github.com/databricks/sdk-go/genie/v1"
	genieagentsv1 "github.com/databricks/sdk-go/genieagents/v1"
	geniemigratev1 "github.com/databricks/sdk-go/geniemigrate/v1"
	gitcredentialsv1 "github.com/databricks/sdk-go/gitcredentials/v1"
	globalinitscriptsv2 "github.com/databricks/sdk-go/globalinitscripts/v2"
	instancepoolsv2 "github.com/databricks/sdk-go/instancepools/v2"
	instanceprofilesv2 "github.com/databricks/sdk-go/instanceprofiles/v2"
	jobsv2 "github.com/databricks/sdk-go/jobs/v2"
	keyconfigurationsv1 "github.com/databricks/sdk-go/keyconfigurations/v1"
	knowledgeassistantsv1 "github.com/databricks/sdk-go/knowledgeassistants/v1"
	lakeviewv1 "github.com/databricks/sdk-go/lakeview/v1"
	lakewatchv1 "github.com/databricks/sdk-go/lakewatch/v1"
	logdeliveryv1 "github.com/databricks/sdk-go/logdelivery/v1"
	marketplacesv1 "github.com/databricks/sdk-go/marketplaces/v1"
	modelregistryv1 "github.com/databricks/sdk-go/modelregistry/v1"
	modelservingv1 "github.com/databricks/sdk-go/modelserving/v1"
	modelservingqueryv1 "github.com/databricks/sdk-go/modelservingquery/v1"
	networkingv1 "github.com/databricks/sdk-go/networking/v1"
	notificationdestinationsv1 "github.com/databricks/sdk-go/notificationdestinations/v1"
	oauthv1 "github.com/databricks/sdk-go/oauth/v1"
	"github.com/databricks/sdk-go/options/client"
	pipelinesv2 "github.com/databricks/sdk-go/pipelines/v2"
	policyfamiliesv2 "github.com/databricks/sdk-go/policyfamilies/v2"
	postgresv1 "github.com/databricks/sdk-go/postgres/v1"
	queriesv1 "github.com/databricks/sdk-go/queries/v1"
	queryhistoryv1 "github.com/databricks/sdk-go/queryhistory/v1"
	reposv1 "github.com/databricks/sdk-go/repos/v1"
	sandboxv1 "github.com/databricks/sdk-go/sandbox/v1"
	scimv1 "github.com/databricks/sdk-go/scim/v1"
	secretsv1 "github.com/databricks/sdk-go/secrets/v1"
	settingsv2 "github.com/databricks/sdk-go/settings/v2"
	sharingv1 "github.com/databricks/sdk-go/sharing/v1"
	softwareartifactsv1 "github.com/databricks/sdk-go/softwareartifacts/v1"
	statementexecutionv1 "github.com/databricks/sdk-go/statementexecution/v1"
	statementexecutionv2 "github.com/databricks/sdk-go/statementexecution/v2"
	storageconfigurationsv1 "github.com/databricks/sdk-go/storageconfigurations/v1"
	supervisoragentsv1 "github.com/databricks/sdk-go/supervisoragents/v1"
	tagassignmentsv1 "github.com/databricks/sdk-go/tagassignments/v1"
	tagpoliciesv1 "github.com/databricks/sdk-go/tagpolicies/v1"
	tokenmanagementv1 "github.com/databricks/sdk-go/tokenmanagement/v1"
	tokensv1 "github.com/databricks/sdk-go/tokens/v1"
	ucabacpoliciesv1 "github.com/databricks/sdk-go/uc/abacpolicies/v1"
	ucartifactallowlistsv1 "github.com/databricks/sdk-go/uc/artifactallowlists/v1"
	uccatalogsv1 "github.com/databricks/sdk-go/uc/catalogs/v1"
	ucconnectionsv1 "github.com/databricks/sdk-go/uc/connections/v1"
	uccredentialsv1 "github.com/databricks/sdk-go/uc/credentials/v1"
	ucentitytagassignmentsv1 "github.com/databricks/sdk-go/uc/entitytagassignments/v1"
	ucexternallineagev1 "github.com/databricks/sdk-go/uc/externallineage/v1"
	ucexternallocationsv1 "github.com/databricks/sdk-go/uc/externallocations/v1"
	ucexternalmetadatav1 "github.com/databricks/sdk-go/uc/externalmetadata/v1"
	ucfunctionsv1 "github.com/databricks/sdk-go/uc/functions/v1"
	ucgrantsv1 "github.com/databricks/sdk-go/uc/grants/v1"
	ucmetastoresv1 "github.com/databricks/sdk-go/uc/metastores/v1"
	uconlinetablesv1 "github.com/databricks/sdk-go/uc/onlinetables/v1"
	ucregisteredmodelsv1 "github.com/databricks/sdk-go/uc/registeredmodels/v1"
	ucresourcequotasv1 "github.com/databricks/sdk-go/uc/resourcequotas/v1"
	ucrfav1 "github.com/databricks/sdk-go/uc/rfa/v1"
	ucschemasv1 "github.com/databricks/sdk-go/uc/schemas/v1"
	ucsecretsv1 "github.com/databricks/sdk-go/uc/secrets/v1"
	ucsystemschemasv1 "github.com/databricks/sdk-go/uc/systemschemas/v1"
	uctablesv1 "github.com/databricks/sdk-go/uc/tables/v1"
	ucvolumesv1 "github.com/databricks/sdk-go/uc/volumes/v1"
	ucworkspacebindingsv1 "github.com/databricks/sdk-go/uc/workspacebindings/v1"
	usagedashboardsv1 "github.com/databricks/sdk-go/usagedashboards/v1"
	vectorsearchv1 "github.com/databricks/sdk-go/vectorsearch/v1"
	warehousesv1 "github.com/databricks/sdk-go/warehouses/v1"
	workspacefilesv1 "github.com/databricks/sdk-go/workspacefiles/v1"
	workspacesv1 "github.com/databricks/sdk-go/workspaces/v1"
)

// sdkGoClients builds the client of each sdk-go package that a paired method is in, keyed
// by its import path. Go can't call a function by name, so the constructors are listed here.
var sdkGoClients = map[string]func(context.Context, ...client.Option) (any, error){
	"github.com/databricks/sdk-go/accessmanagement/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return accessmanagementv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/agentkit/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return agentkitv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/aifunctions/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return aifunctionsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/aigateway/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return aigatewayv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/aisearch/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return aisearchv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/alerts/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return alertsv1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/alerts/v2": func(ctx context.Context, opts ...client.Option) (any, error) { return alertsv2.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/apps/v1":   func(ctx context.Context, opts ...client.Option) (any, error) { return appsv1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/authentication/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return authenticationv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/budgetpolicy/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return budgetpolicyv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/budgets/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return budgetsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/cleanrooms/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return cleanroomsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/clusterlibraries/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return clusterlibrariesv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/clusterpolicies/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return clusterpoliciesv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/clusters/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return clustersv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/commandexecution/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return commandexecutionv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/computemigrations/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return computemigrationsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/customllms/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return customllmsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/database/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return databasev1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/dataclassification/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return dataclassificationv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/dataquality/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return dataqualityv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/disasterrecovery/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return disasterrecoveryv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/domains/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return domainsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/environments/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return environmentsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/experiments/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return experimentsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/features/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return featuresv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/featurestore/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return featurestorev1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/files/v2": func(ctx context.Context, opts ...client.Option) (any, error) { return filesv2.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/forecasting/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return forecastingv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/genie/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return geniev1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/genieagents/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return genieagentsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/geniemigrate/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return geniemigratev1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/gitcredentials/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return gitcredentialsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/globalinitscripts/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return globalinitscriptsv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/instancepools/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return instancepoolsv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/instanceprofiles/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return instanceprofilesv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/jobs/v2": func(ctx context.Context, opts ...client.Option) (any, error) { return jobsv2.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/keyconfigurations/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return keyconfigurationsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/knowledgeassistants/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return knowledgeassistantsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/lakeview/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return lakeviewv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/lakewatch/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return lakewatchv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/logdelivery/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return logdeliveryv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/marketplaces/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return marketplacesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/modelregistry/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return modelregistryv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/modelserving/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return modelservingv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/modelservingquery/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return modelservingqueryv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/networking/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return networkingv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/notificationdestinations/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return notificationdestinationsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/oauth/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return oauthv1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/pipelines/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return pipelinesv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/policyfamilies/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return policyfamiliesv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/postgres/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return postgresv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/queries/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return queriesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/queryhistory/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return queryhistoryv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/repos/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return reposv1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/sandbox/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return sandboxv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/scim/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return scimv1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/secrets/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return secretsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/settings/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return settingsv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/sharing/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return sharingv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/softwareartifacts/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return softwareartifactsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/statementexecution/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return statementexecutionv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/statementexecution/v2": func(ctx context.Context, opts ...client.Option) (any, error) {
		return statementexecutionv2.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/storageconfigurations/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return storageconfigurationsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/supervisoragents/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return supervisoragentsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/tagassignments/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return tagassignmentsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/tagpolicies/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return tagpoliciesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/tokenmanagement/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return tokenmanagementv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/tokens/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return tokensv1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/uc/abacpolicies/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucabacpoliciesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/artifactallowlists/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucartifactallowlistsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/catalogs/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return uccatalogsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/connections/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucconnectionsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/credentials/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return uccredentialsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/entitytagassignments/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucentitytagassignmentsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/externallineage/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucexternallineagev1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/externallocations/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucexternallocationsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/externalmetadata/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucexternalmetadatav1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/functions/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucfunctionsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/grants/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucgrantsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/metastores/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucmetastoresv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/onlinetables/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return uconlinetablesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/registeredmodels/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucregisteredmodelsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/resourcequotas/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucresourcequotasv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/rfa/v1": func(ctx context.Context, opts ...client.Option) (any, error) { return ucrfav1.NewClient(ctx, opts...) },
	"github.com/databricks/sdk-go/uc/schemas/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucschemasv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/secrets/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucsecretsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/systemschemas/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucsystemschemasv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/tables/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return uctablesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/volumes/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucvolumesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/uc/workspacebindings/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return ucworkspacebindingsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/usagedashboards/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return usagedashboardsv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/vectorsearch/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return vectorsearchv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/warehouses/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return warehousesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/workspacefiles/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return workspacefilesv1.NewClient(ctx, opts...)
	},
	"github.com/databricks/sdk-go/workspaces/v1": func(ctx context.Context, opts ...client.Option) (any, error) {
		return workspacesv1.NewClient(ctx, opts...)
	},
}
