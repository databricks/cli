package protos

type DummyCliEnum string

const (
	DummyCliEnumUnspecified DummyCliEnum = "DUMMY_CLI_ENUM_UNSPECIFIED"
	DummyCliEnumValue1      DummyCliEnum = "VALUE1"
	DummyCliEnumValue2      DummyCliEnum = "VALUE2"
	DummyCliEnumValue3      DummyCliEnum = "VALUE3"
)

type BundleMode string

const (
	BundleModeUnspecified BundleMode = "TYPE_UNSPECIFIED"
	BundleModeDevelopment BundleMode = "DEVELOPMENT"
	BundleModeProduction  BundleMode = "PRODUCTION"
)

type BundleDeployArtifactPathType string

const (
	BundleDeployArtifactPathTypeUnspecified BundleDeployArtifactPathType = "TYPE_UNSPECIFIED"
	BundleDeployArtifactPathTypeWorkspace   BundleDeployArtifactPathType = "WORKSPACE_FILE_SYSTEM"
	BundleDeployArtifactPathTypeVolume      BundleDeployArtifactPathType = "UC_VOLUME"
)

type PydabsConfigSection string

const (
	PydabsConfigSectionUnspecified        PydabsConfigSection = "TYPE_UNSPECIFIED"
	PydabsConfigSectionPython             PydabsConfigSection = "PYTHON"
	PydabsConfigSectionExperimentalPython PydabsConfigSection = "EXPERIMENTAL_PYTHON"
	PydabsConfigSectionBoth               PydabsConfigSection = "BOTH"
)

// GitTrackedFileCountBucket is a coarse bucket for the number of entries in a
// git index.
type GitTrackedFileCountBucket string

const (
	GitTrackedFileCountBucketUnspecified GitTrackedFileCountBucket = "TYPE_UNSPECIFIED"
	GitTrackedFileCountUnder1K           GitTrackedFileCountBucket = "FILES_UNDER_1K"
	GitTrackedFileCount1KTo5K            GitTrackedFileCountBucket = "FILES_1K_TO_5K"
	GitTrackedFileCount5KTo10K           GitTrackedFileCountBucket = "FILES_5K_TO_10K"
	GitTrackedFileCount10KTo20K          GitTrackedFileCountBucket = "FILES_10K_TO_20K"
	GitTrackedFileCount20KTo50K          GitTrackedFileCountBucket = "FILES_20K_TO_50K"
	GitTrackedFileCount50KTo100K         GitTrackedFileCountBucket = "FILES_50K_TO_100K"
	GitTrackedFileCount100KTo500K        GitTrackedFileCountBucket = "FILES_100K_TO_500K"
	GitTrackedFileCount500KTo1M          GitTrackedFileCountBucket = "FILES_500K_TO_1M"
	GitTrackedFileCountOver1M            GitTrackedFileCountBucket = "FILES_OVER_1M"
)

// GitPackSizeBucket is a coarse bucket for the git object store size: pack files plus loose objects.
type GitPackSizeBucket string

const (
	GitPackSizeBucketUnspecified GitPackSizeBucket = "TYPE_UNSPECIFIED"
	GitPackSizeUnder10MB         GitPackSizeBucket = "PACK_UNDER_10_MB"
	GitPackSize10MBTo100MB       GitPackSizeBucket = "PACK_10_MB_TO_100_MB"
	GitPackSize100MBTo500MB      GitPackSizeBucket = "PACK_100_MB_TO_500_MB"
	GitPackSize500MBTo1GB        GitPackSizeBucket = "PACK_500_MB_TO_1_GB"
	GitPackSize1GBTo2GB          GitPackSizeBucket = "PACK_1_GB_TO_2_GB"
	GitPackSize2GBTo5GB          GitPackSizeBucket = "PACK_2_GB_TO_5_GB"
	GitPackSize5GBTo20GB         GitPackSizeBucket = "PACK_5_GB_TO_20_GB"
	GitPackSizeOver20GB          GitPackSizeBucket = "PACK_OVER_20_GB"
)

// DeploymentHistoryCheck is the outcome of deciding whether a deploy records deployment history.
type DeploymentHistoryCheck string

const (
	DeploymentHistoryCheckUnspecified        DeploymentHistoryCheck = "TYPE_UNSPECIFIED"
	DeploymentHistoryCheckEnrolled           DeploymentHistoryCheck = "ENROLLED"
	DeploymentHistoryCheckNotEnrolled        DeploymentHistoryCheck = "NOT_ENROLLED"
	DeploymentHistoryCheckNotInPreview       DeploymentHistoryCheck = "NOT_IN_PREVIEW"
	DeploymentHistoryCheckDMSNotAvailable    DeploymentHistoryCheck = "DMS_NOT_AVAILABLE"
	DeploymentHistoryCheckError              DeploymentHistoryCheck = "ERROR"
	DeploymentHistoryCheckTimeout            DeploymentHistoryCheck = "TIMEOUT"
	DeploymentHistoryCheckSkippedExplicitOn  DeploymentHistoryCheck = "SKIPPED_EXPLICIT_ON"
	DeploymentHistoryCheckSkippedExplicitOff DeploymentHistoryCheck = "SKIPPED_EXPLICIT_OFF"
	DeploymentHistoryCheckNotApplicable      DeploymentHistoryCheck = "NOT_APPLICABLE"
)

// DeploymentHistoryOperation is the deployment history service call that failed.
type DeploymentHistoryOperation string

const (
	DeploymentHistoryOperationUnspecified      DeploymentHistoryOperation = "TYPE_UNSPECIFIED"
	DeploymentHistoryOperationCheckEnrollments DeploymentHistoryOperation = "CHECK_ENROLLMENTS"
	DeploymentHistoryOperationGetDeployment    DeploymentHistoryOperation = "GET_DEPLOYMENT"
	DeploymentHistoryOperationCreateDeployment DeploymentHistoryOperation = "CREATE_DEPLOYMENT"
	DeploymentHistoryOperationUpdateDeployment DeploymentHistoryOperation = "UPDATE_DEPLOYMENT"
	DeploymentHistoryOperationCreateVersion    DeploymentHistoryOperation = "CREATE_VERSION"
	DeploymentHistoryOperationRecordOperation  DeploymentHistoryOperation = "RECORD_OPERATION"
	DeploymentHistoryOperationCompleteVersion  DeploymentHistoryOperation = "COMPLETE_VERSION"
)

// DeploymentHistoryErrorCode is the API error code of a failed deployment history call, or the
// client-side class of the failure when the call got no API error.
type DeploymentHistoryErrorCode string

const (
	DeploymentHistoryErrorCodeUnspecified DeploymentHistoryErrorCode = "TYPE_UNSPECIFIED"
	DeploymentHistoryErrorCodeOtherAPI    DeploymentHistoryErrorCode = "OTHER_API_ERROR"
	DeploymentHistoryErrorCodeTimeout     DeploymentHistoryErrorCode = "CLIENT_TIMEOUT"
	DeploymentHistoryErrorCodeCanceled    DeploymentHistoryErrorCode = "CLIENT_CANCELED"
	DeploymentHistoryErrorCodeTransport   DeploymentHistoryErrorCode = "TRANSPORT_ERROR"
	DeploymentHistoryErrorCodeClient      DeploymentHistoryErrorCode = "CLIENT_ERROR"
)

// DeploymentHistoryAPIErrorCodes are the API error codes DeploymentHistoryErrorCode names. Any
// other code is sent as OTHER_API_ERROR.
var DeploymentHistoryAPIErrorCodes = []DeploymentHistoryErrorCode{
	"BAD_REQUEST",
	"INVALID_PARAMETER_VALUE",
	"INVALID_STATE",
	"MALFORMED_REQUEST",
	"UNAUTHENTICATED",
	"PERMISSION_DENIED",
	"NOT_FOUND",
	"RESOURCE_DOES_NOT_EXIST",
	"ALREADY_EXISTS",
	"RESOURCE_ALREADY_EXISTS",
	"RESOURCE_CONFLICT",
	"ABORTED",
	"RESOURCE_EXHAUSTED",
	"RESOURCE_LIMIT_EXCEEDED",
	"REQUEST_LIMIT_EXCEEDED",
	"CANCELLED",
	"INTERNAL_ERROR",
	"NOT_IMPLEMENTED",
	"TEMPORARILY_UNAVAILABLE",
	"DEADLINE_EXCEEDED",
	"DATA_LOSS",
	"UNKNOWN",
}
