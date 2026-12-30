package testserver

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/notebook"
	"github.com/databricks/cli/libs/testserver/filesapi"
	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/marketplace"
	"github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// TestWorkspaceID is the id of the fake workspace.
const TestWorkspaceID = 900800700600

// SnapshotRootUUID is the workspace user UUID the snapshot root is under. The real API uses a
// UUID that is not the deploying identity's user name (an email or a service principal's
// application ID), so snapshot paths never contain the user name.
const SnapshotRootUUID = "3f9d2c1b-7a6e-4b5d-8c4f-0e1a2b3c4d5e"

var TestMetastore = catalog.MetastoreAssignment{
	DefaultCatalogName: "hive_metastore",
	MetastoreId:        "120efa64-9b68-46ba-be38-f319458430d2",
	WorkspaceId:        TestWorkspaceID,
}

// Extensions that format=AUTO maps to workspace asset types /workspace/import
// cannot create, so the real endpoint rejects such uploads. Source of truth is
// workspace-hierarchy/config/AssetConfig.scala in universe.
var autoImportReservedExtensions = []string{
	".dbcluster.json",
	".dbclusterpolicy.json",
	".dbjob.json",
	".dbpipeline.json",
	".deployment.json",
	".geniedoc.json",
	".geniespace.json",
	".lakebase.json",
	".lakebridge.json",
	".lwquery.ipynb",
	".omnigentchildsession.json",
	".omnigentsession.json",
}

// autoImportUnsupported returns the response for a format=AUTO upload of filePath
// whose name the real endpoint maps to an asset type it cannot import.
func autoImportUnsupported(filePath string) (Response, bool) {
	name := strings.ToLower(filePath)
	for _, ext := range autoImportReservedExtensions {
		if strings.HasSuffix(name, ext) {
			return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
				"Requested node type [UNKNOWN] is not supported"), true
		}
	}
	return Response{}, false
}

// workspaceImport serves POST /api/2.0/workspace/import for both its JSON and
// multipart request bodies.
func workspaceImport(w *FakeWorkspace, form ImportForm) Response {
	// Dispatch, validate and store under the same clean spelling.
	form.Path = cleanWorkspacePath(form.Path)
	var resp Response
	switch form.Format {
	case string(workspace.ImportFormatRaw):
		resp = w.WorkspaceImportRawFile(form.Path, form.Content, form.Overwrite)
	case string(workspace.ImportFormatSource):
		// Without a language, the real endpoint reads the content as a zip
		// archive of source notebooks.
		if form.Language == "" {
			return sourceArchiveImport(form.Content)
		}
		resp = w.WorkspaceImportNotebook(form.Path, form.Content, workspace.Language(form.Language), workspace.ExportFormatSource, form.Overwrite)
	case string(workspace.ImportFormatJupyter):
		// The real endpoint reads the language from the notebook metadata.
		language, ok := detectJupyterNotebook(form.Path+notebook.ExtensionJupyter, form.Content)
		if !ok {
			return Response{
				StatusCode: http.StatusInternalServerError,
				Body:       "internal error: The test server only supports importing a valid Jupyter notebook with format=JUPYTER.",
			}
		}
		resp = w.WorkspaceImportNotebook(form.Path, form.Content, language, workspace.ExportFormatJupyter, form.Overwrite)
	case string(workspace.ImportFormatAuto):
		if strings.HasSuffix(strings.ToLower(form.Path), ".zip") {
			return w.WorkspaceImportZipFolder(form.Path, form.Content, form.Overwrite)
		}
		if resp, ok := w.WorkspaceImportOverDashboard(form.Path, form.Content, form.Overwrite); ok {
			return resp
		}
		if unsupported, ok := autoImportUnsupported(form.Path); ok {
			return unsupported
		}
		resp = w.WorkspaceImportAutoFile(form.Path, form.Content, form.Overwrite)
	default:
		return Response{
			Body:       fmt.Sprintf("internal error: The test server only supports AUTO, RAW, SOURCE and JUPYTER formats, got %q.", form.Format),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// Translate any 409 from the shared fake into the 400 + errorCode
	// RESOURCE_ALREADY_EXISTS shape returned by the real /workspace/import
	// endpoint, including the AIP-193 ErrorInfo detail it attaches to path
	// collisions (universe PR #2019174, WP-6031).
	if resp.StatusCode == http.StatusConflict {
		return importAlreadyExists(fmt.Sprintf("Path (%s) already exists.", form.Path))
	}
	return resp
}

// sourceArchiveImport answers a format=SOURCE import without a language. The
// real endpoint rejects content that is not a zip with items (recorded for
// source files); extracting an archive of notebooks is not modeled.
func sourceArchiveImport(content []byte) Response {
	zr, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil || len(zr.File) == 0 {
		return apiError(http.StatusBadRequest, "BAD_REQUEST",
			"The zip archive contains no items.")
	}
	return Response{
		StatusCode: http.StatusInternalServerError,
		Body:       "internal error: The test server does not support importing a zip archive with format=SOURCE.",
	}
}

// importAlreadyExists is the /workspace/import response for a path collision.
func importAlreadyExists(message string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]any{
			"error_code": "RESOURCE_ALREADY_EXISTS",
			"message":    message,
			"details": []map[string]any{
				{
					"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
					"reason": "RESOURCE_ALREADY_EXISTS",
					"domain": "workspace.databricks.com",
				},
			},
		},
	}
}

// ImportForm holds the fields of a multipart /workspace/import request.
type ImportForm struct {
	Path      string
	Content   []byte
	Format    string
	Language  string
	Overwrite bool
}

// ParseImportForm parses the multipart body of a /workspace/import request.
func ParseImportForm(req Request) (ImportForm, error) {
	var form ImportForm
	_, params, err := mime.ParseMediaType(req.Headers.Get("Content-Type"))
	if err != nil {
		return form, err
	}
	mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return form, nil
		}
		if err != nil {
			return form, err
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return form, err
		}
		switch part.FormName() {
		case "path":
			form.Path = string(data)
		case "content":
			form.Content = data
		case "format":
			form.Format = string(data)
		case "language":
			form.Language = string(data)
		case "overwrite":
			form.Overwrite = string(data) == "true"
		}
	}
}

// snapshotStatus is the body the snapshot inspect and break glass APIs answer with.
func snapshotStatus(contentPath string, dirty bool) map[string]any {
	return map[string]any{
		"status": map[string]any{
			"snapshot_content_path": contentPath,
			"dirty":                 dirty,
			"permissions":           []string{"SNAPSHOT_PERMISSION_CAN_BREAK_GLASS"},
		},
	}
}

// snapshotNotFound is how the snapshot inspect and break glass APIs answer for a path that
// holds no snapshot.
func snapshotNotFound(contentPath string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		"Snapshot not found: "+contentPath)
}

func AddDefaultHandlers(server *Server) {
	server.Handle("POST", "/api/2.0/domains", createDomain)
	server.Handle("GET", "/api/2.0/domains", listDomains)
	server.Handle("GET", "/api/2.0/domains/{id}", domainByID)
	server.Handle("DELETE", "/api/2.0/domains/{id}", domainByID)

	registerLakewatchHandlers(server)
	addAgentKitHandlers(server)

	server.Handle("GET", "/api/2.0/policies/clusters/list", func(req Request) any {
		return req.Workspace.ClusterPoliciesList(req)
	})

	server.Handle("GET", "/api/2.0/instance-pools/list", func(req Request) any {
		return req.Workspace.InstancePoolsList(req)
	})
	server.Handle("POST", "/api/2.0/instance-pools/create", func(req Request) any { return req.Workspace.InstancePoolsCreate(req) })
	server.Handle("POST", "/api/2.0/instance-pools/edit", func(req Request) any { return req.Workspace.InstancePoolsEdit(req) })
	server.Handle("POST", "/api/2.0/instance-pools/delete", func(req Request) any { return req.Workspace.InstancePoolsDelete(req) })
	server.Handle("GET", "/api/2.0/instance-pools/get", func(req Request) any {
		return req.Workspace.InstancePoolsGet(req, req.URL.Query().Get("instance_pool_id"))
	})

	server.Handle("POST", "/api/2.0/policies/clusters/create", func(req Request) any { return req.Workspace.ClusterPoliciesCreate(req) })
	server.Handle("POST", "/api/2.0/policies/clusters/edit", func(req Request) any { return req.Workspace.ClusterPoliciesEdit(req) })
	server.Handle("POST", "/api/2.0/policies/clusters/delete", func(req Request) any { return req.Workspace.ClusterPoliciesDelete(req) })
	server.Handle("GET", "/api/2.0/policies/clusters/get", func(req Request) any {
		return req.Workspace.ClusterPoliciesGet(req, req.URL.Query().Get("policy_id"))
	})
	server.Handle("GET", "/api/2.0/policies/clusters/get-compliance", func(req Request) any {
		return req.Workspace.ClusterComplianceGet(req)
	})
	server.Handle("GET", "/api/2.0/policies/clusters/list-compliance", func(req Request) any {
		return req.Workspace.ClusterComplianceList(req)
	})
	server.Handle("POST", "/api/2.0/policies/clusters/enforce-compliance", func(req Request) any {
		return req.Workspace.ClusterComplianceEnforce(req)
	})
	server.Handle("POST", "/api/2.0/policies/clusters:cancelPendingClusterEnforcement", func(req Request) any {
		return req.Workspace.ClusterComplianceCancelPending(req)
	})

	server.Handle("GET", "/api/2.0/policy-families", func(req Request) any { return PolicyFamiliesList(req) })

	server.Handle("GET", "/api/2.1/clusters/list", func(req Request) any {
		return req.Workspace.ClustersList()
	})

	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req Request) any {
		// SCIM /Me answers an assumed-group caller with a 400, as the server does: a group does
		// not fit the user-only response schema. Other SCIM endpoints still serve that caller.
		if isAssumedGroupToken(req.Token) {
			return SCIMGroupCallerResponse()
		}
		return Response{
			Headers: map[string][]string{"X-Databricks-Org-Id": {strconv.Itoa(TestWorkspaceID)}},
			Body:    req.Workspace.MeUser(req.Token),
		}
	})

	server.Handle("GET", "/api/2.0/identity/me", func(req Request) any {
		if isIdentityMeNotEnabledToken(req.Token) {
			return identityMeNotEnabledResponse()
		}
		return req.Workspace.IdentityMe(req.Token)
	})

	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", func(req Request) any {
		if isIdentityMeNotEnabledToken(req.Token) {
			return identityMeNotEnabledResponse()
		}
		return req.Workspace.IdentityMeTransitiveParentGroups(req.Token)
	})

	server.Handle("GET", "/api/2.0/workspace/get-status", func(req Request) any {
		path := req.URL.Query().Get("path")
		returnGitInfo := req.URL.Query().Get("return_git_info") == "true"
		returnExportInfo := req.URL.Query().Get("return_export_info") == "true"
		return req.Workspace.WorkspaceGetStatus(path, returnGitInfo, returnExportInfo)
	})

	server.Handle("GET", "/api/2.0/workspace/list", func(req Request) any {
		path := req.URL.Query().Get("path")
		return req.Workspace.WorkspaceList(path)
	})

	server.Handle("POST", "/api/2.0/workspace/mkdirs", func(req Request) any {
		var request workspace.Mkdirs
		if err := json.Unmarshal(req.Body, &request); err != nil {
			return Response{
				Body:       fmt.Sprintf("internal error: %s", err),
				StatusCode: http.StatusInternalServerError,
			}
		}

		req.Workspace.WorkspaceMkdirs(request)
		return ""
	})

	server.Handle("GET", "/api/2.0/workspace/export", func(req Request) any {
		path := req.URL.Query().Get("path")
		data, errResp := req.Workspace.WorkspaceExport(path, workspace.ExportFormat(req.URL.Query().Get("format")))
		if errResp.StatusCode != 0 {
			return errResp
		}

		// A missing object returns 404, matching the real API; returning the nil
		// body otherwise trips the response normalizer.
		if data == nil {
			return Response{
				StatusCode: 404,
				Body:       map[string]string{"message": fmt.Sprintf("Path (%s) doesn't exist.", path)},
			}
		}

		// The filer reads the raw object body via ?direct_download=true, while
		// the SDK's Workspace.Export (used by `databricks workspace export`)
		// requests JSON and expects the base64-encoded content field.
		if req.URL.Query().Get("direct_download") == "true" {
			return data
		}

		return Response{
			Body: workspace.ExportResponse{
				Content: base64.StdEncoding.EncodeToString(data),
			},
		}
	})

	server.Handle("POST", "/api/2.0/workspace/delete", func(req Request) any {
		var request workspace.Delete
		if err := json.Unmarshal(req.Body, &request); err != nil {
			return Response{
				Body:       fmt.Sprintf("internal error: %s", err),
				StatusCode: 500,
			}
		}
		return req.Workspace.WorkspaceDelete(request.Path, request.Recursive)
	})

	server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req Request) any {
		path := req.Vars["path"]
		overwrite := req.URL.Query().Get("overwrite") == "true"
		return req.Workspace.WorkspaceFilesImportFile(path, req.Body, overwrite)
	})

	server.Handle("POST", "/api/2.0/workspace/import", func(req Request) any {
		// /workspace/import accepts both a JSON body (matching workspace.Import) and a
		// multipart form body. The multipart variant is what databricks-sdk-go's
		// Workspace.Upload uses; the JSON variant is kept for back-compat with anything
		// that still hits Workspace.Import directly.
		mediaType, _, _ := mime.ParseMediaType(req.Headers.Get("Content-Type"))
		if strings.HasPrefix(mediaType, "multipart/") {
			form, err := ParseImportForm(req)
			if err != nil {
				return Response{
					Body:       fmt.Sprintf("internal error: %s", err),
					StatusCode: http.StatusInternalServerError,
				}
			}

			// Require format explicitly: the real endpoint defaults to SOURCE, which
			// would import every upload as a notebook, so a caller that drops the
			// field is a bug rather than a request for the fake's usual behavior.
			if form.Format == "" {
				return Response{
					Body:       "internal error: The test server requires an explicit format for multipart imports.",
					StatusCode: http.StatusInternalServerError,
				}
			}
			return workspaceImport(req.Workspace, form)
		}

		var request workspace.Import
		err := json.Unmarshal(req.Body, &request)
		if err != nil {
			return Response{
				Body:       fmt.Sprintf("internal error: %s", err),
				StatusCode: http.StatusInternalServerError,
			}
		}

		// The /workspace/import endpoint expects the content as base64 encoded string.
		// We need to decode it to get the actual content.
		decoded, err := base64.StdEncoding.DecodeString(request.Content)
		if err != nil {
			return Response{
				Body:       fmt.Sprintf("internal error: %s", err),
				StatusCode: http.StatusInternalServerError,
			}
		}

		// The CLI leaves the format empty for `databricks workspace import --language X`
		// and treats empty as SOURCE (see cmd/workspace/workspace/overrides.go).
		format := string(request.Format)
		if format == "" {
			format = string(workspace.ImportFormatSource)
		}
		return workspaceImport(req.Workspace, ImportForm{
			Path:      request.Path,
			Content:   decoded,
			Format:    format,
			Language:  string(request.Language),
			Overwrite: request.Overwrite,
		})
	})

	server.Handle("GET", "/api/2.0/workspace-files/{path...}", func(req Request) any {
		path := req.Vars["path"]
		return req.Workspace.WorkspaceFilesExportFile(path)
	})

	filesapi.Register(server)

	// Sandbox lifecycle APIs share state across requests and command invocations.
	server.Handle("POST", "/api/2.0/sandboxes", func(req Request) any {
		return req.Workspace.SandboxesCreate(req)
	})
	server.Handle("GET", "/api/2.0/sandboxes", func(req Request) any {
		return req.Workspace.SandboxesList(req)
	})
	server.Handle("GET", "/api/2.0/sandboxes/{sandbox_id}", func(req Request) any {
		return req.Workspace.SandboxesGet(req.Vars["sandbox_id"])
	})
	server.Handle("PATCH", "/api/2.0/sandboxes/{sandbox_id}", func(req Request) any {
		return req.Workspace.SandboxesUpdate(req, req.Vars["sandbox_id"])
	})
	server.Handle("DELETE", "/api/2.0/sandboxes/{sandbox_id}", func(req Request) any {
		return req.Workspace.SandboxesDelete(req.Vars["sandbox_id"])
	})
	server.Handle("POST", "/api/2.0/sandboxes/{sandbox_id}/start", func(req Request) any {
		return req.Workspace.SandboxesSetState(req.Vars["sandbox_id"], sandbox.SandboxStateSandboxStateRunning)
	})
	server.Handle("POST", "/api/2.0/sandboxes/{sandbox_id}/stop", func(req Request) any {
		return req.Workspace.SandboxesSetState(req.Vars["sandbox_id"], sandbox.SandboxStateSandboxStateStopped)
	})

	// Sandbox file APIs:
	sandboxFiles := "/api/2.0/sandbox-files/sandboxes/{sandbox_id}"
	server.Handle("PUT", sandboxFiles+"/content", func(req Request) any {
		return req.Workspace.SandboxFilesUpload(req, req.Vars["sandbox_id"])
	})
	server.Handle("GET", sandboxFiles+"/content", func(req Request) any {
		return req.Workspace.SandboxFilesDownload(req, req.Vars["sandbox_id"])
	})
	server.Handle("GET", sandboxFiles+"/paths:describe", func(req Request) any {
		return req.Workspace.SandboxFilesGetMetadata(req, req.Vars["sandbox_id"])
	})
	server.Handle("GET", sandboxFiles+"/directory-entries", func(req Request) any {
		return req.Workspace.SandboxFilesList(req, req.Vars["sandbox_id"])
	})
	server.Handle("POST", sandboxFiles+"/directories:make", func(req Request) any {
		return req.Workspace.SandboxFilesMkdir(req, req.Vars["sandbox_id"])
	})
	server.Handle("POST", sandboxFiles+"/paths:remove", func(req Request) any {
		return req.Workspace.SandboxFilesDelete(req, req.Vars["sandbox_id"])
	})
	server.Handle("POST", sandboxFiles+"/paths:rename", func(req Request) any {
		return req.Workspace.SandboxFilesRename(req, req.Vars["sandbox_id"])
	})

	// DBFS (dbfs:/ paths):
	server.Handle("GET", "/api/2.0/dbfs/get-status", func(req Request) any {
		return req.Workspace.DbfsGetStatus(req)
	})
	server.Handle("GET", "/api/2.0/dbfs/list", func(req Request) any {
		return req.Workspace.DbfsList(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/mkdirs", func(req Request) any {
		return req.Workspace.DbfsMkdirs(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/create", func(req Request) any {
		return req.Workspace.DbfsCreate(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/add-block", func(req Request) any {
		return req.Workspace.DbfsAddBlock(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/close", func(req Request) any {
		return req.Workspace.DbfsClose(req)
	})
	server.Handle("GET", "/api/2.0/dbfs/read", func(req Request) any {
		return req.Workspace.DbfsRead(req)
	})
	server.Handle("POST", "/api/2.0/dbfs/delete", func(req Request) any {
		return req.Workspace.DbfsDelete(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/current-metastore-assignment", func(req Request) any {
		return TestMetastore
	})

	server.Handle("POST", "/api/2.1/unity-catalog/metastores", func(req Request) any {
		return req.Workspace.MetastoresCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/metastores", func(req Request) any {
		return req.Workspace.MetastoresList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/metastores/{id}", func(req Request) any {
		return MapGetUC(req.Workspace, req.Workspace.Metastores, req.Vars["id"], "Metastore", "METASTORE_DOES_NOT_EXIST")
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/metastores/{id}", func(req Request) any {
		return req.Workspace.MetastoresUpdate(req, req.Vars["id"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/metastores/{id}", func(req Request) any {
		return req.Workspace.MetastoresDelete(req.Vars["id"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/metastores/{metastore_id}/systemschemas", func(req Request) any {
		return req.Workspace.SystemSchemasList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/metastore_summary", func(req Request) any {
		return catalog.GetMetastoreSummaryResponse{
			MetastoreId: TestMetastore.MetastoreId,
			Region:      "us-west-2",
		}
	})

	server.Handle("POST", "/api/2.2/jobs/create", func(req Request) any {
		return req.Workspace.JobsCreate(req)
	})

	// Deployment Metadata Service (DMS) endpoints.
	server.Handle("POST", "/api/2.0/bundle/deployments", func(req Request) any {
		return req.Workspace.CreateDeployment(req)
	})
	server.Handle("GET", "/api/2.0/bundle/deployments/{deployment_id}", func(req Request) any {
		return req.Workspace.GetDeployment(req.Vars["deployment_id"])
	})
	server.Handle("PATCH", "/api/2.0/bundle/deployments/{deployment_id}", func(req Request) any {
		return req.Workspace.UpdateDeployment(req, req.Vars["deployment_id"])
	})
	server.Handle("DELETE", "/api/2.0/bundle/deployments/{deployment_id}", func(req Request) any {
		return req.Workspace.DeleteDeployment(req.Vars["deployment_id"])
	})
	server.Handle("POST", "/api/2.0/bundle/deployments/{deployment_id}/versions", func(req Request) any {
		return req.Workspace.CreateVersion(req, req.Vars["deployment_id"])
	})
	server.Handle("GET", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}", func(req Request) any {
		return req.Workspace.GetVersion(req.Vars["deployment_id"], req.Vars["version_id"])
	})
	server.Handle("POST", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/complete", func(req Request) any {
		return req.Workspace.CompleteVersion(req, req.Vars["deployment_id"], req.Vars["version_id"])
	})
	server.Handle("POST", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/heartbeat", func(req Request) any {
		return req.Workspace.Heartbeat()
	})
	server.Handle("PATCH", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/operations/{resource_key}", func(req Request) any {
		return req.Workspace.UpdateOperation(req, req.Vars["deployment_id"], req.Vars["version_id"], req.Vars["resource_key"])
	})
	server.Handle("GET", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/operations/{resource_key}", func(req Request) any {
		return req.Workspace.GetOperation(req.Vars["deployment_id"], req.Vars["version_id"], req.Vars["resource_key"])
	})
	server.Handle("POST", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/operations:batchUpdate", func(req Request) any {
		return req.Workspace.BatchUpdateOperations(req, req.Vars["deployment_id"], req.Vars["version_id"])
	})
	server.Handle("GET", "/api/2.0/bundle/deployments/{deployment_id}/resources", func(req Request) any {
		return req.Workspace.ListResources(req.Vars["deployment_id"])
	})
	server.Handle("GET", "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/operations", func(req Request) any {
		return req.Workspace.ListOperations(req.Vars["deployment_id"], req.Vars["version_id"])
	})
	server.Handle("GET", "/api/2.0/bundle/enrollments:check", func(req Request) any {
		return dmsCheckEnrollments(req.URL.Query()["features"])
	})

	server.Handle("PUT", "/api/2.0/git-webhooks", func(req Request) any {
		return req.Workspace.GitWebhooksUpsert(req)
	})
	server.Handle("GET", "/api/2.0/git-webhooks/webhook-triggers", func(req Request) any {
		return req.Workspace.GitWebhooksList(req)
	})
	server.Handle("DELETE", "/api/2.0/git-webhooks/trigger", func(req Request) any {
		return req.Workspace.GitWebhooksDelete(req)
	})
	server.Handle("GET", "/api/2.0/git-webhooks/webhook-triggers/{trigger_id}/attempts", func(req Request) any {
		return req.Workspace.GitWebhooksListAttempts(req)
	})
	server.Handle("GET", "/api/2.0/git-webhooks/webhook-triggers/{trigger_id}/attempts/{attempt_id}", func(req Request) any {
		return req.Workspace.GitWebhooksGetAttempt(req.Vars["trigger_id"], req.Vars["attempt_id"])
	})

	server.Handle("POST", "/api/2.2/jobs/delete", func(req Request) any {
		var request jobs.DeleteJob
		if err := json.Unmarshal(req.Body, &request); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("request parsing error: %s", err),
			}
		}
		return req.Workspace.JobsDelete(req, request.JobId)
	})

	server.Handle("POST", "/api/2.2/jobs/reset", func(req Request) any {
		return req.Workspace.JobsReset(req)
	})

	server.Handle("POST", "/api/2.2/jobs/update", func(req Request) any {
		return req.Workspace.JobsUpdate(req)
	})

	server.Handle("GET", "/api/2.0/jobs/get", func(req Request) any {
		return req.Workspace.JobsGet(req)
	})

	server.Handle("GET", "/api/2.2/jobs/get", func(req Request) any {
		return req.Workspace.JobsGet(req)
	})

	server.Handle("GET", "/api/2.2/jobs/list", func(req Request) any {
		return req.Workspace.JobsList(req)
	})

	server.Handle("POST", "/api/2.2/jobs/run-now", func(req Request) any {
		return req.Workspace.JobsRunNow(req)
	})

	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req Request) any {
		return req.Workspace.JobsSubmit(req)
	})

	server.Handle("GET", "/api/2.2/jobs/runs/get", func(req Request) any {
		return req.Workspace.JobsGetRun(req)
	})

	server.Handle("POST", "/api/2.2/jobs/runs/cancel", func(req Request) any {
		return req.Workspace.JobsCancelRun(req)
	})

	server.Handle("POST", "/api/2.2/jobs/runs/cancel-all", func(req Request) any {
		return req.Workspace.JobsCancelAllRuns(req)
	})

	server.Handle("GET", "/api/2.0/policies/jobs/get-compliance", func(req Request) any {
		return req.Workspace.JobsGetPolicyCompliance(req)
	})

	server.Handle("GET", "/api/2.0/policies/jobs/list-compliance", func(req Request) any {
		return req.Workspace.JobsListPolicyCompliance(req)
	})

	server.Handle("POST", "/api/2.0/policies/jobs/enforce-compliance", func(req Request) any {
		return req.Workspace.JobsEnforcePolicyCompliance(req)
	})

	server.Handle("POST", "/api/2.2/jobs/runs/delete", func(req Request) any {
		return req.Workspace.JobsDeleteRun(req)
	})

	server.Handle("GET", "/api/2.2/jobs/runs/get-output", func(req Request) any {
		return req.Workspace.JobsGetRunOutput(req)
	})

	server.Handle("GET", "/api/2.2/jobs/runs/export", func(req Request) any {
		return req.Workspace.JobsExportRun(req)
	})

	server.Handle("GET", "/api/2.2/jobs/runs/list", func(req Request) any {
		return req.Workspace.JobsListRuns(req)
	})

	server.Handle("GET", "/oidc/.well-known/oauth-authorization-server", func(_ Request) any {
		return server.fakeOidc.OidcEndpoints()
	})

	server.Handle("GET", "/oidc/v1/authorize", func(req Request) any {
		return server.fakeOidc.OidcAuthorize(req)
	})

	server.Handle("POST", "/oidc/v1/token", func(req Request) any {
		return server.fakeOidc.OidcToken(req)
	})

	server.Handle("POST", "/oidc/v1/device/auth", func(req Request) any {
		return server.fakeOidc.OidcDeviceAuth(req)
	})

	server.Handle("GET", "/oidc/accounts/{account_id}/.well-known/oauth-authorization-server", func(req Request) any {
		return server.fakeOidc.AccountOidcEndpoints(req.Vars["account_id"])
	})

	server.Handle("GET", "/oidc/accounts/{account_id}/v1/authorize", func(req Request) any {
		return server.fakeOidc.OidcAuthorize(req)
	})

	server.Handle("POST", "/oidc/accounts/{account_id}/v1/token", func(req Request) any {
		return server.fakeOidc.OidcToken(req)
	})

	server.Handle("POST", "/oidc/accounts/{account_id}/v1/device/auth", func(req Request) any {
		return server.fakeOidc.OidcDeviceAuth(req)
	})

	server.Handle("POST", "/telemetry-ext", func(req Request) any {
		var request struct {
			ProtoLogs []string `json:"protoLogs"`
		}
		if err := json.Unmarshal(req.Body, &request); err != nil {
			return Response{
				Body:       fmt.Sprintf("invalid request body: %s", err),
				StatusCode: http.StatusBadRequest,
			}
		}
		// Accept every log in the request, as the real endpoint does.
		return map[string]any{
			"errors":          []string{},
			"numProtoSuccess": len(request.ProtoLogs),
		}
	})

	// Dashboards:
	server.Handle("GET", "/api/2.0/lakeview/dashboards/{dashboard_id}", func(req Request) any {
		return req.Workspace.DashboardGet(req)
	})
	server.Handle("GET", "/api/2.0/lakeview/dashboards", func(req Request) any {
		return req.Workspace.DashboardList(req)
	})
	server.Handle("POST", "/api/2.0/lakeview/dashboards", func(req Request) any {
		return req.Workspace.DashboardCreate(req)
	})
	server.Handle("POST", "/api/2.0/lakeview/dashboards/{dashboard_id}/published", func(req Request) any {
		return req.Workspace.DashboardPublish(req)
	})
	server.Handle("PATCH", "/api/2.0/lakeview/dashboards/{dashboard_id}", func(req Request) any {
		return req.Workspace.DashboardUpdate(req)
	})
	server.Handle("DELETE", "/api/2.0/lakeview/dashboards/{dashboard_id}", func(req Request) any {
		// Calling DELETE on a dashboard does not delete the record immediately. Instead, the dashboard
		// is marked as trashed and moved to the trash.
		return req.Workspace.DashboardTrash(req)
	})
	server.Handle("GET", "/api/2.0/lakeview/dashboards/{dashboard_id}/published", func(req Request) any {
		return req.Workspace.DashboardGetPublished(req)
	})
	server.Handle("GET", "/api/2.0/lakeview/dashboards/{dashboard_id}/published/tokeninfo", func(req Request) any {
		return req.Workspace.DashboardGetPublishedTokenInfo(req)
	})
	server.Handle("DELETE", "/api/2.0/lakeview/dashboards/{dashboard_id}/published", func(req Request) any {
		return req.Workspace.DashboardUnpublish(req)
	})

	// Genie Spaces:
	server.addGenieHandlers()
	server.Handle("GET", "/api/2.0/genie/spaces/{space_id}", func(req Request) any {
		return req.Workspace.GenieSpaceGet(req)
	})
	server.Handle("POST", "/api/2.0/genie/spaces", func(req Request) any {
		return req.Workspace.GenieSpaceCreate(req)
	})
	server.Handle("PATCH", "/api/2.0/genie/spaces/{space_id}", func(req Request) any {
		return req.Workspace.GenieSpaceUpdate(req)
	})
	server.Handle("DELETE", "/api/2.0/genie/spaces/{space_id}", func(req Request) any {
		return req.Workspace.GenieSpaceTrash(req)
	})

	// Genie Agents:
	server.Handle("GET", "/api/2.0/genie/agents/{genie_agent_id}", func(req Request) any {
		return req.Workspace.GenieAgentGet(req)
	})
	server.Handle("POST", "/api/2.0/genie/agents", func(req Request) any {
		return req.Workspace.GenieAgentCreate(req)
	})
	server.Handle("PATCH", "/api/2.0/genie/agents/{genie_agent_id}", func(req Request) any {
		return req.Workspace.GenieAgentUpdate(req)
	})
	server.Handle("DELETE", "/api/2.0/genie/agents/{genie_agent_id}", func(req Request) any {
		return req.Workspace.GenieAgentDelete(req)
	})

	server.Handle("GET", "/api/2.0/serverless-compute", func(req Request) any {
		return req.Workspace.ServerlessComputesList(req)
	})
	server.Handle("POST", "/api/2.0/policies/compute", func(req Request) any {
		return req.Workspace.ComputePolicyCreate(req)
	})
	server.Handle("GET", "/api/2.0/policies/compute", func(req Request) any {
		return req.Workspace.ComputePoliciesList(req)
	})
	server.Handle("GET", "/api/2.0/policies/compute/{id}", func(req Request) any {
		return req.Workspace.ComputePolicy(req)
	})
	server.Handle("DELETE", "/api/2.0/policies/compute/{id}", func(req Request) any {
		return req.Workspace.ComputePolicy(req)
	})

	// ZeroOps Agents:
	server.Handle("GET", "/api/zero-ops/v1/agents/{zero_ops_agent_id}/notificationSubscription", func(req Request) any {
		return req.Workspace.ZeroOpsNotificationSubscription(req)
	})
	server.Handle("PATCH", "/api/zero-ops/v1/agents/{zero_ops_agent_id}/notificationSubscription", func(req Request) any {
		return req.Workspace.ZeroOpsNotificationSubscription(req)
	})
	server.Handle("GET", "/api/zero-ops/v1/agents", func(req Request) any {
		return req.Workspace.ZeroOpsAgentsList(req)
	})
	server.Handle("POST", "/api/zero-ops/v1/agents", func(req Request) any {
		return req.Workspace.ZeroOpsAgentCreate(req)
	})
	server.Handle("GET", "/api/zero-ops/v1/agents/{zero_ops_agent_id}", func(req Request) any {
		return req.Workspace.ZeroOpsAgentGet(req)
	})
	server.Handle("PATCH", "/api/zero-ops/v1/agents/{zero_ops_agent_id}", func(req Request) any {
		return req.Workspace.ZeroOpsAgentUpdate(req)
	})
	server.Handle("DELETE", "/api/zero-ops/v1/agents/{zero_ops_agent_id}", func(req Request) any {
		return req.Workspace.ZeroOpsAgentDelete(req)
	})

	// Pipelines:

	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}", func(req Request) any {
		return req.Workspace.PipelineGet(req.Vars["pipeline_id"])
	})

	server.Handle("GET", "/api/2.0/pipelines", func(req Request) any {
		return req.Workspace.PipelineList(req)
	})

	server.Handle("POST", "/api/2.0/pipelines", func(req Request) any {
		return req.Workspace.PipelineCreate(req)
	})

	server.Handle("PUT", "/api/2.0/pipelines/{pipeline_id}", func(req Request) any {
		return req.Workspace.PipelineUpdate(req, req.Vars["pipeline_id"])
	})

	server.Handle("DELETE", "/api/2.0/pipelines/{pipeline_id}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.Pipelines, req.Vars["pipeline_id"])
	})

	server.Handle("POST", "/api/2.0/pipelines/{pipeline_id}/updates", func(req Request) any {
		return req.Workspace.PipelineStartUpdate(req, req.Vars["pipeline_id"])
	})

	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req Request) any {
		return req.Workspace.PipelineEvents(req, req.Vars["pipeline_id"])
	})

	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req Request) any {
		return req.Workspace.PipelineGetUpdate(req.Vars["pipeline_id"], req.Vars["update_id"])
	})

	server.Handle(
		"GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}/graph/elements",
		func(req Request) any { return req.Workspace.PipelineListGraphElements(req) },
	)

	server.Handle("POST", "/api/2.0/pipelines/{pipeline_id}/stop", func(req Request) any {
		return req.Workspace.PipelineStop(req.Vars["pipeline_id"])
	})

	server.Handle("POST", "/api/2.0/pipelines/{pipeline_id}/environment/apply", func(req Request) any {
		return req.Workspace.PipelineApplyEnvironment(req.Vars["pipeline_id"])
	})

	// Tables:

	server.Handle("GET", "/api/2.1/unity-catalog/tables/{full_name}", func(req Request) any {
		return req.Workspace.TablesGet(req.Vars["full_name"])
	})

	server.Handle("POST", "/api/2.1/unity-catalog/tables", func(req Request) any {
		return req.Workspace.TablesCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/tables", func(req Request) any {
		return req.Workspace.TablesList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/table-summaries", func(req Request) any {
		return req.Workspace.TableSummariesList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/tables/{full_name}/exists", func(req Request) any {
		return req.Workspace.TablesExists(req.Vars["full_name"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/tables/{full_name}", func(req Request) any {
		return req.Workspace.TablesUpdate(req, req.Vars["full_name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/tables/{full_name}", func(req Request) any {
		return req.Workspace.TablesDelete(req.Vars["full_name"])
	})

	// Quality monitors:

	server.Handle("GET", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req Request) any {
		return req.Workspace.QualityMonitorGet(req.Vars["table_name"])
	})

	server.Handle("POST", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req Request) any {
		return req.Workspace.QualityMonitorUpsert(req, req.Vars["table_name"], false)
	})

	server.Handle("PUT", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req Request) any {
		return req.Workspace.QualityMonitorUpsert(req, req.Vars["table_name"], true)
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.Monitors, req.Vars["table_name"])
	})

	// Data Quality Monitors:

	const monitors = "/api/data-quality/v1/monitors"
	const monitor = monitors + "/{object_type}/{object_id}"
	const refreshes = monitor + "/refreshes"
	const refresh = refreshes + "/{refresh_id}"

	server.Handle("POST", monitors, func(req Request) any {
		return req.Workspace.DataQualityMonitorCreate(req)
	})

	server.Handle("GET", monitors, dataQualityMonitorList)

	server.Handle("GET", monitor, func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.DataQualityMonitors, monitorKey(req))
	})

	server.Handle("PATCH", monitor, func(req Request) any {
		return req.Workspace.DataQualityMonitorUpdate(
			req, req.Vars["object_type"], req.Vars["object_id"],
		)
	})

	server.Handle("DELETE", monitor, func(req Request) any {
		return req.Workspace.dataQualityMonitorDelete(monitorKey(req))
	})

	server.Handle("POST", refreshes, func(req Request) any {
		return req.Workspace.dataQualityRefreshCreate(req)
	})

	server.Handle("GET", refreshes, func(req Request) any {
		return req.Workspace.dataQualityRefreshList(req)
	})

	server.Handle("GET", refresh, dataQualityRefresh)
	server.Handle("DELETE", refresh, dataQualityRefreshDelete)
	server.Handle("POST", refresh+"/cancel", dataQualityRefresh)

	const spaces = "/api/2.0/app-spaces"
	server.Handle("POST", spaces, createAppSpace)
	server.Handle("GET", spaces, listAppSpaces)
	server.Handle("GET", spaces+"/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.appSpaces, req.Vars["name"])
	})
	server.Handle("DELETE", spaces+"/{name}", deleteAppSpace)
	server.Handle("GET", spaces+"/{name}/operation", getSpaceOperation)

	const findings = "/api/2.0/apps/{name}/deployments/{deployment_id}/scanFindings"
	server.Handle("GET", findings, appDeploymentFindings)
	server.Handle("GET", findings+"/{finding_id}", appDeploymentFindings)

	const templates = "/api/2.0/apps-settings/templates"
	server.Handle("POST", templates, saveAppTemplate)
	server.Handle("GET", templates, listAppTemplates)
	server.Handle("GET", templates+"/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.appTemplates, req.Vars["name"])
	})
	server.Handle("PUT", templates+"/{name}", saveAppTemplate)
	server.Handle("DELETE", templates+"/{name}", deleteAppTemplate)

	const baseEnvs = "/api/environments/v1/workspace-base-environments"
	server.Handle("POST", baseEnvs, saveBaseEnvironment)
	server.Handle("GET", baseEnvs, listBaseEnvironments)
	server.Handle("GET", baseEnvs+"/{id}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.baseEnvironments,
			environmentPrefix+req.Vars["id"])
	})
	server.Handle("PATCH", baseEnvs+"/{id}", saveBaseEnvironment)
	server.Handle("DELETE", baseEnvs+"/{id}", deleteBaseEnvironment)
	server.Handle("POST", baseEnvs+"/{id}/refresh", refreshBaseEnvironment)
	server.Handle("GET", "/api/environments/v1/operations/{id}", getEnvironmentOperation)
	const defaultEnv = "/api/environments/v1/default-workspace-base-environment"
	server.Handle("GET", defaultEnv, defaultBaseEnvironment)
	server.Handle("PATCH", defaultEnv, defaultBaseEnvironment)

	// Apps:

	server.Handle("POST", "/api/2.0/apps/{name}/deployments", func(req Request) any {
		return req.Workspace.AppsCreateDeployment(req, req.Vars["name"])
	})

	server.Handle("GET", "/api/2.0/apps/{name}/deployments/{deployment_id}", func(req Request) any {
		return req.Workspace.AppsGetDeployment(req, req.Vars["name"], req.Vars["deployment_id"])
	})

	server.Handle("POST", "/api/2.0/apps/{name}/start", func(req Request) any {
		return req.Workspace.AppsStart(req, req.Vars["name"])
	})

	server.Handle("POST", "/api/2.0/apps/{name}/stop", func(req Request) any {
		return req.Workspace.AppsStop(req, req.Vars["name"])
	})

	server.Handle("POST", "/api/2.0/apps/{name}/update", func(req Request) any {
		return req.Workspace.AppsCreateUpdate(req, req.Vars["name"])
	})

	server.Handle("GET", "/api/2.0/apps/{name}/update", func(req Request) any {
		return req.Workspace.AppsGetUpdate(req, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.0/apps/{name}/thumbnail", func(req Request) any {
		return req.Workspace.AppsUpdateThumbnail(req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/apps/{name}/thumbnail", func(req Request) any {
		return req.Workspace.AppsDeleteThumbnail(req.Vars["name"])
	})

	server.Handle("GET", "/api/2.0/apps", func(req Request) any {
		return req.Workspace.AppsList(req)
	})

	server.Handle("GET", "/api/2.0/apps/{name}", func(req Request) any {
		return req.Workspace.AppsGet(req.Vars["name"])
	})

	server.Handle("POST", "/api/2.0/apps", func(req Request) any {
		return req.Workspace.AppsUpsert(req, "")
	})

	server.Handle("PATCH", "/api/2.0/apps/{name}", func(req Request) any {
		return req.Workspace.AppsUpsert(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/apps/{name}", func(req Request) any {
		return req.Workspace.AppsDelete(req.Vars["name"])
	})

	// Schemas: looked up case-insensitively by name, see schemaKey.

	server.Handle("GET", "/api/2.1/unity-catalog/schemas/{full_name}", func(req Request) any {
		return MapGetUC(req.Workspace, req.Workspace.Schemas, schemaKey(req.Vars["full_name"]), "Schema", "SCHEMA_DOES_NOT_EXIST")
	})

	server.Handle("POST", "/api/2.1/unity-catalog/schemas", func(req Request) any {
		return req.Workspace.SchemasCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/schemas", func(req Request) any {
		return req.Workspace.SchemasList(req)
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/schemas/{full_name}", func(req Request) any {
		return req.Workspace.SchemasUpdate(req, schemaKey(req.Vars["full_name"]))
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/schemas/{full_name}", func(req Request) any {
		return req.Workspace.SchemasDelete(req, schemaKey(req.Vars["full_name"]))
	})

	// Grants:

	server.Handle("PATCH", "/api/2.1/unity-catalog/permissions/{securable_type}/{full_name}", func(req Request) any {
		return req.Workspace.GrantsUpdate(req, req.Vars["securable_type"], req.Vars["full_name"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/permissions/{securable_type}/{full_name}", func(req Request) any {
		return req.Workspace.GrantsGet(req, req.Vars["securable_type"], req.Vars["full_name"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/privilege-assignments/{securable_type}/{full_name}", func(req Request) any {
		return req.Workspace.GrantsList(req, req.Vars["securable_type"], req.Vars["full_name"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/effective-privilege-assignments/{securable_type}/{full_name}", func(req Request) any {
		return req.Workspace.GrantsListEffective(req, req.Vars["securable_type"], req.Vars["full_name"])
	})

	// Catalogs:

	server.Handle("GET", "/api/2.1/unity-catalog/catalogs/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.Catalogs, req.Vars["name"])
	})

	server.Handle("POST", "/api/2.1/unity-catalog/catalogs", func(req Request) any {
		return req.Workspace.CatalogsCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/catalogs", func(req Request) any {
		return req.Workspace.CatalogsList(req)
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/catalogs/{name}", func(req Request) any {
		return req.Workspace.CatalogsUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/catalogs/{name}", func(req Request) any {
		return req.Workspace.CatalogsDelete(req, req.Vars["name"])
	})

	// Online Tables:

	server.Handle("POST", "/api/2.0/online-tables", func(req Request) any {
		return req.Workspace.OnlineTablesCreate(req)
	})

	server.Handle("GET", "/api/2.0/online-tables/{name}", func(req Request) any {
		return req.Workspace.OnlineTablesGet(req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/online-tables/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.OnlineTables, req.Vars["name"])
	})

	// External Locations:

	server.Handle("GET", "/api/2.1/unity-catalog/external-locations/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.ExternalLocations, req.Vars["name"])
	})

	server.Handle("POST", "/api/2.1/unity-catalog/external-locations", func(req Request) any {
		return req.Workspace.ExternalLocationsCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/external-locations", func(req Request) any {
		return req.Workspace.ExternalLocationsList(req)
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/external-locations/{name}", func(req Request) any {
		return req.Workspace.ExternalLocationsUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/external-locations/{name}", func(req Request) any {
		return req.Workspace.ExternalLocationsDelete(req.Vars["name"])
	})

	// Connections:

	server.Handle("POST", "/api/2.1/unity-catalog/connections", func(req Request) any {
		return req.Workspace.ConnectionsCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/connections", func(req Request) any {
		return req.Workspace.ConnectionsList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/connections/{name}", func(req Request) any {
		return req.Workspace.ConnectionsGet(req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/connections/{name}", func(req Request) any {
		return req.Workspace.ConnectionsUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/connections/{name}", func(req Request) any {
		return req.Workspace.ConnectionsDelete(req.Vars["name"])
	})

	artifacts := "/api/2.1/unity-catalog/software-artifacts"
	artifact := artifacts + "/{artifact}"
	server.Handle("GET", artifacts, listSoftwareArtifacts)
	server.Handle("GET", artifact, softwareArtifact)
	server.Handle("DELETE", artifact, softwareArtifact)
	server.Handle("GET", artifact+"/versions", softwareArtifactVersions)
	server.Handle("GET", artifact+"/versions/{digest}", softwareArtifactVersions)
	server.Handle("DELETE", artifact+"/versions/{digest}", softwareArtifactVersions)
	server.Handle("POST", artifact+"/versions:resolve", softwareArtifactVersions)

	// Functions:

	server.Handle("POST", "/api/2.1/unity-catalog/functions", func(req Request) any {
		return req.Workspace.FunctionsCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/functions", func(req Request) any {
		return req.Workspace.FunctionsList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/functions/{name}", func(req Request) any {
		return req.Workspace.FunctionsGet(req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/functions/{name}", func(req Request) any {
		return req.Workspace.FunctionsUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/functions/{name}", func(req Request) any {
		return req.Workspace.FunctionsDelete(req.Vars["name"])
	})

	// Storage Credentials:

	server.Handle("GET", "/api/2.1/unity-catalog/storage-credentials", func(req Request) any {
		return catalog.ListStorageCredentialsResponse{
			StorageCredentials: []catalog.StorageCredentialInfo{
				{
					Name:        "some-test-credential",
					Id:          "1234",
					MetastoreId: "abcd",
				},
			},
		}
	})

	const uc = "/api/2.1/unity-catalog"
	const policies = uc + "/policies"
	const policyScope = policies + "/{type}/{name}"
	server.Handle("POST", policies, createPolicy)
	server.Handle("GET", policyScope, listPolicies)
	server.Handle("GET", policyScope+"/{policy}", policyByName)
	server.Handle("DELETE", policyScope+"/{policy}", policyByName)

	const tagPolicies = "/api/2.1/tag-policies"
	server.Handle("POST", tagPolicies, createTagPolicy)
	server.Handle("GET", tagPolicies, listTagPolicies)
	server.Handle("GET", tagPolicies+"/{key}", tagPolicyByKey)
	server.Handle("DELETE", tagPolicies+"/{key}", tagPolicyByKey)

	const entityTags = uc + "/entity-tag-assignments"
	const workspaceTags = "/api/2.0/entity-tag-assignments"
	const tagsPath = "/{type}/{entity}/tags"
	server.Handle("POST", entityTags, createEntityTag)
	server.Handle("GET", entityTags+tagsPath, listEntityTags)
	server.Handle("GET", entityTags+tagsPath+"/{key}", entityTagByKey)
	server.Handle("DELETE", entityTags+tagsPath+"/{key}", entityTagByKey)
	server.Handle("POST", workspaceTags, createWorkspaceTag)
	server.Handle("GET", workspaceTags+tagsPath, listWorkspaceTags)
	server.Handle("GET", workspaceTags+tagsPath+"/{key}", workspaceTagByKey)
	server.Handle("DELETE", workspaceTags+tagsPath+"/{key}", workspaceTagByKey)

	server.Handle("PATCH", "/api/3.0/rfa/destinations", updateAccessDestinations)
	server.Handle("GET", "/api/3.0/rfa/destinations/{type}/{name}", getAccessDestinations)
	server.Handle("POST", "/api/3.0/rfa/requests", batchCreateAccessRequests)

	// Registered Models:
	server.Handle("GET", uc+"/models", listRegisteredModels)

	server.Handle("GET", "/api/2.1/unity-catalog/models/{full_name}", func(req Request) any {
		return req.Workspace.RegisteredModelsGet(req, req.Vars["full_name"])
	})

	server.Handle("POST", "/api/2.1/unity-catalog/models", func(req Request) any {
		return req.Workspace.RegisteredModelsCreate(req)
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/models/{full_name}", func(req Request) any {
		return req.Workspace.RegisteredModelsUpdate(req, req.Vars["full_name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/models/{full_name}", func(req Request) any {
		return req.Workspace.RegisteredModelsDelete(req.Vars["full_name"])
	})

	server.Handle("PUT", "/api/2.1/unity-catalog/models/{full_name}/aliases/{alias}", func(req Request) any {
		return req.Workspace.RegisteredModelsSetAlias(req, req.Vars["full_name"], req.Vars["alias"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/models/{full_name}/aliases/{alias}", func(req Request) any {
		return req.Workspace.RegisteredModelsDeleteAlias(req.Vars["full_name"], req.Vars["alias"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/models/{full_name}/versions", func(req Request) any {
		return req.Workspace.ModelVersionsList(req, req.Vars["full_name"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/models/{full_name}/versions/{version}", func(req Request) any {
		return req.Workspace.ModelVersionsGet(req, req.Vars["full_name"], req.Vars["version"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/models/{full_name}/versions/{version}", func(req Request) any {
		return req.Workspace.ModelVersionsUpdate(req, req.Vars["full_name"], req.Vars["version"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/models/{full_name}/versions/{version}", func(req Request) any {
		return req.Workspace.ModelVersionsDelete(req.Vars["full_name"], req.Vars["version"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/models/{full_name}/aliases/{alias}", func(req Request) any {
		return req.Workspace.ModelVersionsGetByAlias(req, req.Vars["full_name"], req.Vars["alias"])
	})

	// Model versions of Unity Catalog models are registered through the MLflow registry API.
	server.Handle("POST", "/api/2.0/mlflow/unity-catalog/model-versions/create", func(req Request) any {
		return req.Workspace.RegisteredModelsCreateVersion(req)
	})

	// Model Services (AI Gateway):

	server.Handle("POST", "/api/2.1/unity-catalog/model-services", func(req Request) any {
		return req.Workspace.ModelServicesCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/model-services", func(req Request) any {
		return req.Workspace.ModelServicesList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/model-services/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.ModelServices, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/model-services/{name}", func(req Request) any {
		return req.Workspace.ModelServicesUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/model-services/{name}", func(req Request) any {
		return deleteUCService(req, req.Workspace.ModelServices, "model_service")
	})

	server.Handle("POST", "/api/2.1/unity-catalog/mcp-services", func(req Request) any {
		return req.Workspace.McpServicesCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/mcp-services", func(req Request) any {
		return req.Workspace.McpServicesList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/mcp-services/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.McpServices, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/mcp-services/{name}", func(req Request) any {
		return req.Workspace.McpServicesUpdate(req, req.Vars["name"])
	})

	server.Handle("GET", "/api/2.1/unity-catalog/mcp-services/{name}/user-credentials", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.McpUserCredentials, req.Vars["name"])
	})

	server.Handle("POST", "/api/2.1/unity-catalog/mcp-services/{name}/user-credentials", func(req Request) any {
		return req.Workspace.McpUserCredentialCreate(req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/mcp-services/{name}/user-credentials", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.McpUserCredentials, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/mcp-services/{name}", func(req Request) any {
		return deleteUCService(req, req.Workspace.McpServices, "mcp_service")
	})

	server.Handle("POST", "/ai-gateway/mcp-services/{name}", func(req Request) any {
		return req.Workspace.McpEndpoint(req, req.Vars["name"])
	})

	const classification = "/api/data-classification/v1/catalogs/{catalog}"
	server.Handle("POST", classification+"/config", func(req Request) any {
		return req.Workspace.CatalogConfigsCreate(req, req.Vars["catalog"])
	})
	server.Handle("GET", classification+"/config", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.CatalogConfigs, req.Vars["catalog"])
	})
	server.Handle("DELETE", classification+"/config", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.CatalogConfigs, req.Vars["catalog"])
	})
	server.Handle("POST", classification+"/rescan", func(req Request) any {
		return req.Workspace.RescanCatalog(req.Vars["catalog"])
	})

	const stores = "/api/2.0/feature-store/online-stores"
	server.Handle("POST", stores, func(req Request) any {
		return req.Workspace.OnlineStoresCreate(req)
	})
	server.Handle("GET", stores, func(req Request) any {
		return req.Workspace.OnlineStoresList(req)
	})
	server.Handle("GET", stores+"/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.OnlineStores, req.Vars["name"])
	})
	server.Handle("DELETE", stores+"/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.OnlineStores, req.Vars["name"])
	})
	const publish = "/api/2.0/feature-store/tables/{source}/publish"
	server.Handle("POST", publish, func(req Request) any {
		return req.Workspace.PublishTable(req, req.Vars["source"])
	})
	const onlineTable = "/api/2.0/feature-store/online-tables/{name}"
	server.Handle("DELETE", onlineTable, func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.PublishedTables, req.Vars["name"])
	})

	const kafkaConfigs = "/api/2.0/feature-engineering/features/kafka-configs"
	server.Handle("POST", kafkaConfigs, func(req Request) any {
		return req.Workspace.KafkaConfigsCreate(req)
	})
	server.Handle("GET", kafkaConfigs, func(req Request) any {
		return req.Workspace.KafkaConfigsList(req)
	})
	server.Handle("GET", kafkaConfigs+"/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.KafkaConfigs, req.Vars["name"])
	})
	server.Handle("DELETE", kafkaConfigs+"/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.KafkaConfigs, req.Vars["name"])
	})

	const streams = "/api/2.0/feature-engineering/streams"
	server.Handle("POST", streams, func(req Request) any {
		return req.Workspace.StreamsCreate(req)
	})
	server.Handle("GET", streams, func(req Request) any {
		return req.Workspace.StreamsList(req)
	})
	server.Handle("GET", streams+"/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.Streams, req.Vars["name"])
	})
	server.Handle("DELETE", streams+"/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.Streams, req.Vars["name"])
	})

	const materialized = "/api/2.0/feature-engineering/materialized-features"
	server.Handle("POST", materialized, func(req Request) any {
		return req.Workspace.MaterializedFeaturesCreate(req)
	})
	server.Handle("GET", materialized, func(req Request) any {
		return req.Workspace.MaterializedFeaturesList(req)
	})
	server.Handle("GET", materialized+"/{id}", func(req Request) any {
		return req.Workspace.MaterializedFeaturesGet(req.Vars["id"])
	})
	server.Handle("DELETE", materialized+"/{id}", func(req Request) any {
		return req.Workspace.MaterializedFeaturesDelete(req.Vars["id"])
	})

	// Feature Engineering features:
	server.Handle("POST", "/api/2.0/feature-engineering/features", func(req Request) any {
		return req.Workspace.FeaturesCreate(req)
	})
	server.Handle("GET", "/api/2.0/feature-engineering/features", func(req Request) any {
		return req.Workspace.FeaturesList(req)
	})
	server.Handle("GET", "/api/2.0/feature-engineering/features/{full_name}", func(req Request) any {
		// Features are stored lowercased, and the cloud GET matches the name case-insensitively.
		return MapGet(req.Workspace, req.Workspace.Features, strings.ToLower(req.Vars["full_name"]))
	})
	server.Handle("PATCH", "/api/2.0/feature-engineering/features/{full_name}", func(req Request) any {
		return req.Workspace.FeaturesUpdate(req, req.Vars["full_name"])
	})
	server.Handle("DELETE", "/api/2.0/feature-engineering/features/{full_name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.Features, req.Vars["full_name"])
	})

	// Feature Engineering materialization sets:
	server.Handle("POST", "/api/2.0/feature-engineering/materialization-sets", func(req Request) any {
		return req.Workspace.MaterializationSetsCreate(req)
	})
	server.Handle("GET", "/api/2.0/feature-engineering/operations/{operation_id}", func(req Request) any {
		return req.Workspace.OperationsGet(req.Vars["operation_id"])
	})
	server.Handle("GET", "/api/2.0/feature-engineering/materialization-sets/{materialization_set_id}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.MaterializationSets, req.Vars["materialization_set_id"])
	})
	server.Handle("PATCH", "/api/2.0/feature-engineering/materialization-sets/{materialization_set_id}", func(req Request) any {
		return req.Workspace.MaterializationSetsUpdate(req, req.Vars["materialization_set_id"])
	})
	server.Handle("DELETE", "/api/2.0/feature-engineering/materialization-sets/{materialization_set_id}", func(req Request) any {
		return req.Workspace.MaterializationSetsDelete(req.Vars["materialization_set_id"])
	})

	// Feature Engineering feature specs:
	server.Handle("POST", "/api/2.0/feature-engineering/feature-specs", func(req Request) any {
		return req.Workspace.FeatureSpecsCreate(req)
	})
	server.Handle("GET", "/api/2.0/feature-engineering/feature-specs/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.FeatureSpecs, req.Vars["name"])
	})
	server.Handle("DELETE", "/api/2.0/feature-engineering/feature-specs/{name}", func(req Request) any {
		return req.Workspace.FeatureSpecsDelete(req.Vars["name"])
	})

	// Model Provider Services (AI Gateway):

	server.Handle("POST", "/api/2.1/unity-catalog/model-provider-services", func(req Request) any {
		return req.Workspace.ModelProviderServicesCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/model-provider-services",
		func(req Request) any {
			return req.Workspace.ModelProviderServicesList(req)
		})

	server.Handle("GET", "/api/2.1/unity-catalog/model-provider-services/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.ModelProviderServices, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/model-provider-services/{name}", func(req Request) any {
		return req.Workspace.ModelProviderServicesUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/model-provider-services/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.ModelProviderServices, req.Vars["name"])
	})

	const skills = "/api/2.1/unity-catalog/skills"
	server.Handle("POST", skills, func(req Request) any {
		return req.Workspace.SkillsCreate(req)
	})

	server.Handle("GET", skills, func(req Request) any {
		return req.Workspace.SkillsList(req)
	})

	server.Handle("GET", skills+"/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.Skills, skillKey(req.Vars["name"]))
	})

	server.Handle("POST", skills+"/{name}/finalize", func(req Request) any {
		return req.Workspace.SkillsFinalize(skillKey(req.Vars["name"]))
	})

	// Volumes: looked up case-insensitively, see volumeKey.

	server.Handle("GET", "/api/2.1/unity-catalog/volumes/{full_name}", func(req Request) any {
		return MapGetUC(req.Workspace, req.Workspace.Volumes, volumeKey(req.Vars["full_name"]), "Volume", "RESOURCE_DOES_NOT_EXIST")
	})

	server.Handle("POST", "/api/2.1/unity-catalog/volumes", func(req Request) any {
		return req.Workspace.VolumesCreate(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/volumes", func(req Request) any {
		return req.Workspace.VolumesList(req)
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/volumes/{full_name}", func(req Request) any {
		return req.Workspace.VolumesUpdate(req, volumeKey(req.Vars["full_name"]))
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/volumes/{full_name}", func(req Request) any {
		return req.Workspace.VolumesDelete(volumeKey(req.Vars["full_name"]))
	})

	const gitCredentialsPath = "/api/2.0/git-credentials"
	server.Handle("POST", gitCredentialsPath, writeGitCredential)
	server.Handle("PATCH", gitCredentialsPath+"/{id}", writeGitCredential)
	server.Handle("GET", gitCredentialsPath, readOrDeleteGitCredential)
	server.Handle("GET", gitCredentialsPath+"/{id}", readOrDeleteGitCredential)
	server.Handle("DELETE", gitCredentialsPath+"/{id}", readOrDeleteGitCredential)

	// Repos:

	server.Handle("POST", "/api/2.0/repos", func(req Request) any {
		return req.Workspace.ReposCreate(req)
	})

	server.Handle("GET", "/api/2.0/repos/{repo_id}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.Repos, req.Vars["repo_id"])
	})

	server.Handle("PATCH", "/api/2.0/repos/{repo_id}", func(req Request) any {
		return req.Workspace.ReposUpdate(req)
	})

	server.Handle("DELETE", "/api/2.0/repos/{repo_id}", func(req Request) any {
		return req.Workspace.ReposDelete(req)
	})

	server.Handle("GET", "/api/2.0/repos/snapshots/rootpath", func(req Request) any {
		return map[string]any{
			"path": "/Workspace/Users/" + SnapshotRootUUID + "/.snapshots/",
		}
	})

	server.Handle("POST", "/api/2.0/snapshots", func(req Request) any {
		contentType := req.Headers.Get("Content-Type")
		mediaType, params, err := mime.ParseMediaType(contentType)
		if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
			return Response{StatusCode: http.StatusBadRequest}
		}

		mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
		var relativePath string
		var acl, canManage []map[string]any
		for {
			p, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return Response{StatusCode: http.StatusInternalServerError}
			}
			data, err := io.ReadAll(p)
			if err != nil {
				return Response{StatusCode: http.StatusInternalServerError}
			}
			switch p.FormName() {
			case "relative_path":
				relativePath = string(data)
			case "access_control_list":
				_ = json.Unmarshal(data, &acl)
			case "can_manage_principals":
				_ = json.Unmarshal(data, &canManage)
			}
		}

		// The server stores content under a fixed "snapshot" subfolder of the caller's
		// relative_path. The real API uses the workspace user UUID (not email) in the path,
		// see SnapshotRootUUID.
		contentPath := fmt.Sprintf("/Workspace/Users/%s/.snapshots/%s/snapshot", SnapshotRootUUID, relativePath)
		// Snapshots are immutable, so a relative_path can be created only once. The real API
		// answers with a 400 that carries the code in the message and sets no error_code.
		if _, exists := req.Workspace.SnapshotInfo(contentPath); exists {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body: map[string]string{
					"message": "RESOURCE_ALREADY_EXISTS: relative_path already exists",
				},
			}
		}
		req.Workspace.WorkspaceMkdirs(workspace.Mkdirs{Path: contentPath})
		req.Workspace.RecordSnapshot(contentPath, relativePath, acl, canManage)
		return map[string]any{
			"name":     "workspaces/snapshotOperations/" + relativePath,
			"done":     true,
			"snapshot": map[string]any{"path": contentPath},
		}
	})

	// Returns the create-request fields (ACL, can_manage_principals) stored for the snapshot
	// at the given relative_path. Intended for acceptance test assertions.
	server.Handle("GET", "/api/2.0/snapshots/info", func(req Request) any {
		relPath := req.URL.Query().Get("relative_path")
		// Build the content path the same way the create handler does.
		contentPath := fmt.Sprintf("/Workspace/Users/%s/.snapshots/%s/snapshot", SnapshotRootUUID, relPath)
		rec, ok := req.Workspace.SnapshotInfo(contentPath)
		if !ok {
			return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
				"Snapshot not found: "+relPath)
		}
		return rec
	})

	// Reports whether a snapshot's content was modified out of band.
	server.Handle("GET", "/api/2.0/snapshots:inspect", func(req Request) any {
		contentPath := req.URL.Query().Get("snapshot_content_path")
		dirty, ok := req.Workspace.SnapshotDirty(contentPath)
		// A path that holds no snapshot is not inspectable, so the API reports NOT_FOUND
		// rather than calling it clean.
		if !ok {
			return snapshotNotFound(contentPath)
		}
		return snapshotStatus(contentPath, dirty)
	})

	// Breaks the glass on a snapshot: grants write access to its content and marks it dirty.
	server.Handle("POST", "/api/2.0/snapshots:breakGlass", func(req Request) any {
		var request struct {
			SnapshotContentPath string `json:"snapshot_content_path"`
		}
		if err := json.Unmarshal(req.Body, &request); err != nil {
			return Response{
				Body:       fmt.Sprintf("internal error: %s", err),
				StatusCode: http.StatusInternalServerError,
			}
		}
		if !req.Workspace.BreakGlassSnapshot(request.SnapshotContentPath) {
			return snapshotNotFound(request.SnapshotContentPath)
		}
		return snapshotStatus(request.SnapshotContentPath, true)
	})

	// SQL Warehouses:

	server.Handle("GET", "/api/2.0/sql/warehouses/{warehouse_id}", func(req Request) any {
		return req.Workspace.SqlWarehousesGet(req, req.Vars["warehouse_id"])
	})

	server.Handle("GET", "/api/2.0/sql/warehouses", func(req Request) any {
		return req.Workspace.SqlWarehousesList(req)
	})

	server.Handle("POST", "/api/2.0/sql/warehouses", func(req Request) any {
		return req.Workspace.SqlWarehousesUpsert(req, "")
	})

	server.Handle("POST", "/api/2.0/sql/warehouses/{warehouse_id}/edit", func(req Request) any {
		return req.Workspace.SqlWarehousesUpsert(req, req.Vars["warehouse_id"])
	})

	server.Handle("POST", "/api/2.0/sql/warehouses/{warehouse_id}/start", func(req Request) any {
		return req.Workspace.SqlWarehousesStart(req, req.Vars["warehouse_id"])
	})

	server.Handle("POST", "/api/2.0/sql/warehouses/{warehouse_id}/stop", func(req Request) any {
		return req.Workspace.SqlWarehousesStop(req, req.Vars["warehouse_id"])
	})

	server.Handle("DELETE", "/api/2.0/sql/warehouses/{warehouse_id}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.SqlWarehouses, req.Vars["warehouse_id"])
	})

	server.Handle("POST", "/api/warehouses/v1/default-warehouse-overrides", func(req Request) any {
		return req.Workspace.DefaultWarehouseOverridesCreate(req)
	})

	server.Handle("GET", "/api/warehouses/v1/default-warehouse-overrides", func(req Request) any {
		return req.Workspace.DefaultWarehouseOverridesList(req)
	})

	server.Handle("POST", "/api/networking/v1/accounts/{account_id}/endpoints", func(req Request) any {
		return req.Workspace.NetworkingEndpointsCreate(req, req.Vars["account_id"])
	})

	server.Handle("GET", "/api/networking/v1/accounts/{account_id}/endpoints", func(req Request) any {
		return req.Workspace.NetworkingEndpointsList(req, req.Vars["account_id"])
	})

	server.Handle("POST", "/api/2.0/accounts/{account_id}/federationPolicies", func(req Request) any {
		return req.Workspace.AccountFederationPoliciesCreate(req, req.Vars["account_id"])
	})

	server.Handle("GET", "/api/2.0/accounts/{account_id}/federationPolicies", func(req Request) any {
		return req.Workspace.AccountFederationPoliciesList(req, req.Vars["account_id"])
	})

	server.Handle("POST", "/api/disaster-recovery/v1/accounts/{account_id}/failover-groups", func(req Request) any {
		return req.Workspace.FailoverGroupsCreate(req, req.Vars["account_id"])
	})

	server.Handle("GET", "/api/disaster-recovery/v1/accounts/{account_id}/failover-groups", func(req Request) any {
		return req.Workspace.FailoverGroupsList(req, req.Vars["account_id"])
	})

	server.Handle("POST", "/api/disaster-recovery/v1/accounts/{account_id}/"+
		"failover-groups/{group_id}/refreshAssetReplicationConfig", func(req Request) any {
		return req.Workspace.RefreshAssetReplicationConfig(req)
	})

	server.Handle("POST", "/api/disaster-recovery/v1/accounts/{account_id}/stable-urls", func(req Request) any {
		return req.Workspace.StableUrlsCreate(req, req.Vars["account_id"])
	})

	server.Handle("GET", "/api/disaster-recovery/v1/accounts/{account_id}/stable-urls", func(req Request) any {
		return req.Workspace.StableUrlsList(req, req.Vars["account_id"])
	})

	server.Handle("POST", "/api/2.0/accounts/{account_id}/log-delivery", func(req Request) any {
		return req.Workspace.LogDeliveryCreate(req, req.Vars["account_id"])
	})

	server.Handle("GET", "/api/2.0/accounts/{account_id}/log-delivery", func(req Request) any {
		return req.Workspace.LogDeliveryList(req, req.Vars["account_id"])
	})

	// Marketplace providers:
	server.Handle("POST", "/api/2.0/marketplace-provider/provider", func(req Request) any {
		return req.Workspace.MarketplaceProviderCreate(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/providers", func(req Request) any {
		return req.Workspace.MarketplaceProviderList(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/providers/{id}", func(req Request) any {
		return req.Workspace.MarketplaceProviderGet(req.Vars["id"])
	})
	server.Handle("PUT", "/api/2.0/marketplace-provider/providers/{id}", func(req Request) any {
		return req.Workspace.MarketplaceProviderUpdate(req, req.Vars["id"])
	})
	server.Handle("DELETE", "/api/2.0/marketplace-provider/providers/{id}", func(req Request) any {
		return req.Workspace.MarketplaceProviderDelete(req.Vars["id"])
	})

	// Marketplace provider files:
	server.Handle("POST", "/api/2.0/marketplace-provider/files", func(req Request) any {
		return req.Workspace.MarketplaceFileCreate(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/files", func(req Request) any {
		return req.Workspace.MarketplaceFileList(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/files/{file_id}", func(req Request) any {
		return req.Workspace.MarketplaceFileGet(req.Vars["file_id"])
	})
	server.Handle("DELETE", "/api/2.0/marketplace-provider/files/{file_id}", func(req Request) any {
		return req.Workspace.MarketplaceFileDelete(req.Vars["file_id"])
	})

	// Marketplace provider analytics dashboards:
	server.Handle("POST", "/api/2.0/marketplace-provider/analytics_dashboard", func(req Request) any {
		return req.Workspace.MarketplaceAnalyticsDashboardCreate()
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/analytics_dashboard", func(req Request) any {
		return req.Workspace.MarketplaceAnalyticsDashboardGet()
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/analytics_dashboard/latest", func(req Request) any {
		return marketplace.GetLatestVersionProviderAnalyticsDashboardResponse{Version: marketplaceAnalyticsDashboardTemplateVersion}
	})
	server.Handle("PUT", "/api/2.0/marketplace-provider/analytics_dashboard/{id}", func(req Request) any {
		return req.Workspace.MarketplaceAnalyticsDashboardUpdate(req.Vars["id"])
	})

	// Marketplace personalization requests, which consumers create (see the consumer routes
	// below) and providers answer:
	server.Handle("GET", "/api/2.0/marketplace-provider/personalization-requests", func(req Request) any {
		return req.Workspace.MarketplacePersonalizationRequestList(req)
	})
	server.Handle("PUT", "/api/2.0/marketplace-provider/listings/{listing_id}/personalization-requests/{request_id}/request-status", func(req Request) any {
		return req.Workspace.MarketplacePersonalizationRequestUpdate(req, req.Vars["listing_id"], req.Vars["request_id"])
	})

	// Marketplace exchanges:
	server.Handle("POST", "/api/2.0/marketplace-exchange/exchanges", func(req Request) any {
		return req.Workspace.MarketplaceExchangeCreate(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-exchange/exchanges", func(req Request) any {
		return req.Workspace.MarketplaceExchangeList(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-exchange/exchanges/{id}", func(req Request) any {
		return req.Workspace.MarketplaceExchangeGet(req.Vars["id"])
	})
	server.Handle("PUT", "/api/2.0/marketplace-exchange/exchanges/{id}", func(req Request) any {
		return req.Workspace.MarketplaceExchangeUpdate(req, req.Vars["id"])
	})
	server.Handle("DELETE", "/api/2.0/marketplace-exchange/exchanges/{id}", func(req Request) any {
		return req.Workspace.MarketplaceExchangeDelete(req.Vars["id"])
	})
	server.Handle("POST", "/api/2.0/marketplace-exchange/filters", func(req Request) any {
		return req.Workspace.MarketplaceExchangeFilterCreate(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-exchange/filters", func(req Request) any {
		return req.Workspace.MarketplaceExchangeFilterList(req)
	})
	server.Handle("PUT", "/api/2.0/marketplace-exchange/filters/{id}", func(req Request) any {
		return req.Workspace.MarketplaceExchangeFilterUpdate(req, req.Vars["id"])
	})
	server.Handle("DELETE", "/api/2.0/marketplace-exchange/filters/{id}", func(req Request) any {
		return req.Workspace.MarketplaceExchangeFilterDelete(req.Vars["id"])
	})
	server.Handle("POST", "/api/2.0/marketplace-exchange/exchanges-for-listing", func(req Request) any {
		return req.Workspace.MarketplaceExchangeListingAdd(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-exchange/exchanges-for-listing", func(req Request) any {
		return req.Workspace.MarketplaceExchangesForListing(req)
	})
	server.Handle("DELETE", "/api/2.0/marketplace-exchange/exchanges-for-listing/{id}", func(req Request) any {
		return req.Workspace.MarketplaceExchangeListingDelete(req.Vars["id"])
	})
	server.Handle("GET", "/api/2.0/marketplace-exchange/listings-for-exchange", func(req Request) any {
		return req.Workspace.MarketplaceListingsForExchange(req)
	})

	// Marketplace, as a consumer sees it.
	const marketplaceConsumer = "/api/2.1/marketplace-consumer"
	server.Handle("GET", marketplaceConsumer+"/providers", func(req Request) any {
		return MarketplaceProvidersList(req)
	})
	server.Handle("GET", marketplaceConsumer+"/providers:batchGet", func(req Request) any {
		return MarketplaceProvidersBatchGet(req)
	})
	server.Handle("GET", marketplaceConsumer+"/providers/{id}", func(req Request) any {
		return MarketplaceProvidersGet(req.Vars["id"])
	})
	server.Handle("GET", marketplaceConsumer+"/listings/{listing_id}/fulfillments", func(req Request) any {
		return req.Workspace.MarketplaceFulfillmentsList(req, req.Vars["listing_id"])
	})
	server.Handle("GET", marketplaceConsumer+"/listings/{listing_id}/content", func(req Request) any {
		return req.Workspace.MarketplaceListingContentGet(req, req.Vars["listing_id"])
	})
	server.Handle("POST", marketplaceConsumer+"/listings/{listing_id}/installations", func(req Request) any {
		return req.Workspace.MarketplaceInstallationsCreate(req, req.Vars["listing_id"])
	})
	server.Handle("GET", marketplaceConsumer+"/listings/{listing_id}/installations", func(req Request) any {
		return req.Workspace.MarketplaceListingInstallationsList(req, req.Vars["listing_id"])
	})
	server.Handle("PUT", marketplaceConsumer+"/listings/{listing_id}/installations/{installation_id}", func(req Request) any {
		return req.Workspace.MarketplaceInstallationsUpdate(req, req.Vars["listing_id"], req.Vars["installation_id"])
	})
	server.Handle("DELETE", marketplaceConsumer+"/listings/{listing_id}/installations/{installation_id}", func(req Request) any {
		return req.Workspace.MarketplaceInstallationsDelete(req.Vars["listing_id"], req.Vars["installation_id"])
	})
	server.Handle("GET", marketplaceConsumer+"/installations", func(req Request) any {
		return req.Workspace.MarketplaceInstallationsList(req)
	})
	server.Handle("POST", marketplaceConsumer+"/listings/{listing_id}/personalization-requests", func(req Request) any {
		return req.Workspace.MarketplacePersonalizationRequestsCreate(req, req.Vars["listing_id"])
	})
	server.Handle("GET", marketplaceConsumer+"/listings/{listing_id}/personalization-requests", func(req Request) any {
		return req.Workspace.MarketplacePersonalizationRequestsGet(req, req.Vars["listing_id"])
	})
	server.Handle("GET", marketplaceConsumer+"/personalization-requests", func(req Request) any {
		return req.Workspace.MarketplacePersonalizationRequestsList(req)
	})
	server.Handle("GET", marketplaceConsumer+"/listings", func(req Request) any {
		return req.Workspace.MarketplaceConsumerListingList(req)
	})
	server.Handle("GET", marketplaceConsumer+"/listings:batchGet", func(req Request) any {
		return req.Workspace.MarketplaceConsumerListingBatchGet(req)
	})
	server.Handle("GET", marketplaceConsumer+"/listings/{id}", func(req Request) any {
		return req.Workspace.MarketplaceConsumerListingGet(req.Vars["id"])
	})
	server.Handle("GET", marketplaceConsumer+"/search-listings", func(req Request) any {
		return req.Workspace.MarketplaceConsumerListingSearch(req)
	})

	// Marketplace listings, as their provider sees them:
	server.Handle("POST", "/api/2.0/marketplace-provider/listing", func(req Request) any {
		return req.Workspace.MarketplaceProviderListingCreate(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/listings", func(req Request) any {
		return req.Workspace.MarketplaceProviderListingList(req)
	})
	server.Handle("GET", "/api/2.0/marketplace-provider/listings/{id}", func(req Request) any {
		return req.Workspace.MarketplaceProviderListingGet(req.Vars["id"])
	})
	server.Handle("PUT", "/api/2.0/marketplace-provider/listings/{id}", func(req Request) any {
		return req.Workspace.MarketplaceProviderListingUpdate(req, req.Vars["id"])
	})
	server.Handle("DELETE", "/api/2.0/marketplace-provider/listings/{id}", func(req Request) any {
		return req.Workspace.MarketplaceProviderListingDelete(req.Vars["id"])
	})

	addKnowledgeHandlers(server)
	addKnowledgeAssistantHandlers(server)
	addSupervisorAgentHandlers(server)

	// Agent Bricks custom LLMs:
	server.Handle("POST", "/api/2.0/custom-llms", func(req Request) any {
		return req.Workspace.CustomLlmCreate(req)
	})
	server.Handle("GET", "/api/2.0/custom-llms/{id}", func(req Request) any {
		return req.Workspace.CustomLlmGet(req.Vars["id"])
	})
	server.Handle("PATCH", "/api/2.0/custom-llms/{id}", func(req Request) any {
		return req.Workspace.CustomLlmUpdate(req, req.Vars["id"])
	})
	server.Handle("DELETE", "/api/2.0/custom-llms/{id}", func(req Request) any {
		return req.Workspace.CustomLlmDelete(req.Vars["id"])
	})
	server.Handle("POST", "/api/2.0/custom-llms/{id}/optimize", func(req Request) any {
		return req.Workspace.CustomLlmStartOptimize(req.Vars["id"])
	})
	server.Handle("POST", "/api/2.0/custom-llms/{id}/optimize/cancel", func(req Request) any {
		return req.Workspace.CustomLlmCancelOptimize(req.Vars["id"])
	})

	// AI Functions:
	server.Handle("POST", "/api/2.0/ai-functions/ai-classify", func(req Request) any { return AiClassify(req) })
	server.Handle("POST", "/api/2.0/ai-functions/ai-decide", func(req Request) any { return AiDecide(req) })
	server.Handle("POST", "/api/2.0/ai-functions/ai-extract", func(req Request) any { return AiExtract(req) })
	server.Handle("POST", "/api/2.0/ai-functions/ai-parse-document", func(req Request) any {
		return req.Workspace.AiParseDocument(req)
	})
	server.Handle("POST", "/api/2.0/ai-functions/batches", func(req Request) any {
		return req.Workspace.AiBatchCreate(req)
	})
	server.Handle("GET", "/api/2.0/ai-functions/batches", func(req Request) any {
		return req.Workspace.AiBatchList(req)
	})
	server.Handle("GET", "/api/2.0/ai-functions/batches/{name}", func(req Request) any {
		return req.Workspace.AiBatchGet(req.Vars["name"])
	})
	server.Handle("POST", "/api/2.0/ai-functions/batches/{name}/cancel", func(req Request) any {
		return req.Workspace.AiBatchCancel(req.Vars["name"])
	})

	const rooms = "/api/2.0/clean-rooms"
	const room = rooms + "/{clean_room}"
	server.Handle("POST", rooms, func(req Request) any {
		return req.Workspace.CleanRoomCreate(req)
	})
	server.Handle("GET", rooms, func(req Request) any {
		return req.Workspace.CleanRoomsList(req)
	})
	server.Handle("GET", room, func(req Request) any {
		return req.Workspace.CleanRoomGet(req.Vars["clean_room"])
	})
	server.Handle("PATCH", room, func(req Request) any {
		return req.Workspace.CleanRoomUpdate(req, req.Vars["clean_room"])
	})
	server.Handle("DELETE", room, func(req Request) any {
		return req.Workspace.CleanRoomDelete(req.Vars["clean_room"])
	})
	server.Handle("POST", room+"/output-catalogs", func(req Request) any {
		return req.Workspace.CleanRoomOutputCatalogCreate(req, req.Vars["clean_room"])
	})

	const rules = room + "/auto-approval-rules"
	server.Handle("POST", rules, func(req Request) any {
		return req.Workspace.CleanRoomRuleCreate(req, req.Vars["clean_room"])
	})
	server.Handle("GET", rules, func(req Request) any {
		return req.Workspace.CleanRoomRulesList(req, req.Vars["clean_room"])
	})
	server.Handle("GET", rules+"/{rule_id}", func(req Request) any {
		return req.Workspace.CleanRoomRule(req)
	})
	server.Handle("DELETE", rules+"/{rule_id}", func(req Request) any {
		return req.Workspace.CleanRoomRule(req)
	})

	const asset = room + "/assets/{asset_type}/{name}"
	server.Handle("GET", room+"/assets", func(req Request) any {
		return req.Workspace.CleanRoomAssetsList(req, req.Vars["clean_room"])
	})
	server.Handle("GET", asset, func(req Request) any {
		return req.Workspace.CleanRoomAsset(req)
	})
	server.Handle("DELETE", asset, func(req Request) any {
		return req.Workspace.CleanRoomAsset(req)
	})
	server.Handle("POST", asset+"/reviews", func(req Request) any {
		return req.Workspace.CleanRoomAssetReview(req)
	})

	// Clean room assets, their revisions and task runs:
	server.Handle("POST", "/api/2.0/clean-rooms/{clean_room}/assets", func(req Request) any {
		return req.Workspace.CleanRoomAssetCreate(req, req.Vars["clean_room"])
	})
	server.Handle("PATCH", "/api/2.0/clean-rooms/{clean_room}/assets/{asset_type}/{name}", func(req Request) any {
		return req.Workspace.CleanRoomAssetUpdate(req, req.Vars["clean_room"], req.Vars["asset_type"], req.Vars["name"])
	})
	server.Handle("GET", "/api/2.0/clean-rooms/{clean_room}/assets/{asset_type}/{name}/revisions", func(req Request) any {
		return req.Workspace.CleanRoomAssetRevisionsList(req, req.Vars["clean_room"], req.Vars["asset_type"], req.Vars["name"])
	})
	server.Handle("GET", "/api/2.0/clean-rooms/{clean_room}/assets/{asset_type}/{name}/revisions/{etag}", func(req Request) any {
		return req.Workspace.CleanRoomAssetRevisionGet(req.Vars["clean_room"], req.Vars["asset_type"], req.Vars["name"], req.Vars["etag"])
	})
	server.Handle("GET", "/api/2.0/clean-rooms/{clean_room}/runs", func(req Request) any {
		return req.Workspace.CleanRoomNotebookTaskRunsList(req, req.Vars["clean_room"])
	})
	server.Handle("GET", "/api/2.0/clean-rooms/{clean_room}/task-runs", func(req Request) any {
		return req.Workspace.CleanRoomTaskRunsList(req, req.Vars["clean_room"])
	})

	// Compute migrations:
	server.Handle("POST", "/api/compute-migrations/v1/migrations", func(req Request) any {
		return req.Workspace.ComputeMigrationCreate(req)
	})
	server.Handle("GET", "/api/compute-migrations/v1/migrations", func(req Request) any {
		return req.Workspace.ComputeMigrationList(req)
	})
	server.Handle("GET", "/api/compute-migrations/v1/migrations/{migration_id}", func(req Request) any {
		return req.Workspace.ComputeMigrationGet(req.Vars["migration_id"])
	})
	server.Handle("DELETE", "/api/compute-migrations/v1/migrations/{migration_id}", func(req Request) any {
		return req.Workspace.ComputeMigrationDelete(req, req.Vars["migration_id"])
	})
	for _, action := range []string{"approveTranslation", "rejectTranslation", "approveExecution", "rejectExecution", "cancel"} {
		server.Handle("POST", "/api/compute-migrations/v1/migrations/{migration_id}/"+action, func(req Request) any {
			return req.Workspace.ComputeMigrationAct(req, req.Vars["migration_id"], action)
		})
	}

	// SQL Statement Execution lifecycle. Tests program these by registering
	// matchers via Server.HandleSQL / HandleSQLPattern (see statements.go).
	// They live here, not in New, so they act as overridable defaults: a test
	// that needs raw control over a SQL endpoint (malformed body, transport
	// error, custom status) can register its own handler for the same pattern
	// before calling AddDefaultHandlers, or stub it via test.toml in acceptance.
	server.Handle("POST", "/api/2.0/sql/statements", server.sqlExecuteStatement)
	// The API also accepts a trailing slash, which acceptance scripts send.
	server.Handle("POST", "/api/2.0/sql/statements/", server.sqlExecuteStatement)
	server.Handle("GET", "/api/2.0/sql/statements/{statement_id}", server.sqlGetStatement)
	server.Handle("GET", "/api/2.0/sql/statements/{statement_id}/result/chunks/{chunk_index}", server.sqlGetStatementResultChunk)
	server.Handle("POST", "/api/2.0/sql/statements/{statement_id}/cancel", server.sqlCancelStatement)
	server.Handle("POST", "/api/2.0/sql/warehouses/{warehouse_id}/statements", server.sqlExecuteStatementOnWarehouse)
	server.Handle("GET", "/api/2.0/sql/warehouses/{warehouse_id}/statements/{statement_id}", server.sqlOnStatementWarehouse(server.sqlGetStatement))
	server.Handle("GET", "/api/2.0/sql/warehouses/{warehouse_id}/statements/{statement_id}/result/chunks/{chunk_index}", server.sqlOnStatementWarehouse(server.sqlGetStatementResultChunk))
	server.Handle("POST", "/api/2.0/sql/warehouses/{warehouse_id}/statements/{statement_id}/cancel", server.sqlOnStatementWarehouse(server.sqlCancelStatement))

	// A literal integer selects itself, in a column named after it, as a warehouse does.
	selectLiteral := regexp.MustCompile(`(?i)^SELECT\s+(\d+)$`)
	server.sqlHandler.HandleFallbackPattern(selectLiteral, func(req testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{req.Match[1]}, Rows: [][]string{{req.Match[1]}}}
	})

	// The fake keeps no tables or functions, so the statements acceptance scripts
	// run to set them up succeed without effect.
	fixtureStatement := regexp.MustCompile(`(?i)^(CREATE\s+(TABLE|FUNCTION)|INSERT\s+INTO)\s`)
	server.sqlHandler.HandleFallbackPattern(fixtureStatement, func(testsql.Request) testsql.Result {
		return testsql.Result{}
	})

	server.Handle("GET", "/api/2.0/preview/sql/data_sources", func(req Request) any {
		return req.Workspace.SqlDataSourcesList(req)
	})

	server.Handle("POST", "/api/2.0/sql/queries", createQuery)
	server.Handle("GET", "/api/2.0/sql/queries/{id}", queryByID)
	server.Handle("DELETE", "/api/2.0/sql/queries/{id}", queryByID)
	server.Handle("POST", "/api/2.0/sql/visualizations", createVisualization)
	server.Handle("GET", "/api/2.0/sql/queries/{id}/visualizations", listVisualizations)
	server.Handle("POST", "/api/2.0/sql/alerts", createSQLAlert)
	server.Handle("GET", "/api/2.0/sql/alerts", listSQLAlerts)
	server.Handle("GET", "/api/2.0/sql/alerts/{id}", sqlAlertByID)
	server.Handle("DELETE", "/api/2.0/sql/alerts/{id}", sqlAlertByID)

	// Alerts v2:
	server.Handle("GET", "/api/2.0/alerts/{id}", func(req Request) any {
		return req.Workspace.AlertsGet(req.Vars["id"])
	})

	server.Handle("GET", "/api/2.0/alerts", listAlertsV2)

	server.Handle("POST", "/api/2.0/alerts", func(req Request) any {
		return req.Workspace.AlertsUpsert(req, "")
	})

	server.Handle("PATCH", "/api/2.0/alerts/{id}", func(req Request) any {
		return req.Workspace.AlertsUpsert(req, req.Vars["id"])
	})

	server.Handle("DELETE", "/api/2.0/alerts/{id}", func(req Request) any {
		purge := req.URL.Query().Get("purge") == "true"
		return req.Workspace.AlertsDelete(req.Vars["id"], purge)
	})

	const secrets = "/api/2.0/accounts/servicePrincipals/{principal}/credentials/secrets"
	server.Handle("POST", secrets, createPrincipalSecret)
	server.Handle("GET", secrets, listPrincipalSecrets)
	server.Handle("DELETE", secrets+"/{id}", deletePrincipalSecret)

	// Secret Scopes:
	server.Handle("POST", "/api/2.0/secrets/scopes/create", func(req Request) any {
		return req.Workspace.SecretsCreateScope(req)
	})

	server.Handle("GET", "/api/2.0/secrets/scopes/list", func(req Request) any {
		return req.Workspace.SecretsListScopes(req)
	})

	server.Handle("POST", "/api/2.0/secrets/scopes/delete", func(req Request) any {
		return req.Workspace.SecretsDeleteScope(req)
	})

	// Secrets:
	server.Handle("POST", "/api/2.0/secrets/put", func(req Request) any {
		return req.Workspace.SecretsPut(req)
	})

	server.Handle("POST", "/api/2.0/secrets/delete", func(req Request) any {
		return req.Workspace.SecretsDelete(req)
	})

	server.Handle("GET", "/api/2.0/secrets/get", func(req Request) any {
		return req.Workspace.SecretsGet(req)
	})

	server.Handle("GET", "/api/2.0/secrets/list", func(req Request) any {
		return req.Workspace.SecretsList(req)
	})

	// SSH tunnel server behind the driver proxy: /metadata returns the remote login
	// user, /logs is a best-effort error tail, /ssh hijacks the connection for a
	// websocket (so it's raw, not a JSON response).
	server.Handle("GET", "/driver-proxy-api/o/{workspace_id}/{cluster_id}/{port}/metadata", func(req Request) any {
		defer req.Workspace.LockUnlock()()
		if req.Vars["cluster_id"] == sshTunnelClusterID && req.Workspace.portForwardingToServerlessDisabled() {
			return Response{StatusCode: 403, Body: sshTunnelFeatureDisabledBody}
		}
		return Response{Body: sshTunnelRemoteUser()}
	})

	server.Handle("GET", "/driver-proxy-api/o/{workspace_id}/{cluster_id}/{port}/logs", func(req Request) any {
		return Response{Body: ""}
	})

	// /capabilities reports which optional parts of the tunnel protocol the server speaks.
	// This fake drives sshd directly over the websocket rather than running the CLI's own
	// proxy server, so it has none of the session bookkeeping a resume needs and says so.
	// The resume protocol itself is covered by the proxy package's tests, which run the
	// real server implementation.
	server.Handle("GET", "/driver-proxy-api/o/{workspace_id}/{cluster_id}/{port}/capabilities", func(req Request) any {
		return Response{Body: map[string]bool{"resume": false}}
	})

	server.HandleRaw("GET", "/driver-proxy-api/o/{workspace_id}/{cluster_id}/{port}/ssh", server.sshTunnelHandler)

	server.Handle("GET", "/api/2.1/settings/{name}", func(req Request) any {
		return req.Workspace.WorkspaceSettingGet(req)
	})

	server.Handle("PATCH", "/api/2.1/settings/{name}", func(req Request) any {
		return req.Workspace.WorkspaceSettingPatch(req)
	})

	server.Handle("GET", "/api/2.1/settings-metadata", func(req Request) any {
		return req.Workspace.WorkspaceSettingsMetadataList(req)
	})

	server.Handle("POST", "/api/2.0/token/create", func(req Request) any {
		return createToken(req, false)
	})
	server.Handle("POST", "/api/2.0/token/delete", deleteToken)
	server.Handle("PATCH", "/api/2.0/token/{id}", func(req Request) any {
		return updateToken(req, false)
	})

	const managedTokenPath = "/api/2.0/token-management/tokens/{id}"
	server.Handle("POST", "/api/2.0/token-management/on-behalf-of/tokens",
		func(req Request) any {
			return createToken(req, true)
		})
	server.Handle("GET", managedTokenPath, getManagedToken)
	server.Handle("DELETE", managedTokenPath, deleteToken)
	server.Handle("PATCH", managedTokenPath, func(req Request) any {
		return updateToken(req, true)
	})

	const ipAccessListsPath = "/api/2.0/ip-access-lists"
	server.Handle("POST", ipAccessListsPath, writeIPAccessList)
	server.Handle("GET", ipAccessListsPath+"/{id}", getIPAccessList)
	server.Handle("PUT", ipAccessListsPath+"/{id}", writeIPAccessList)
	server.Handle("PATCH", ipAccessListsPath+"/{id}", writeIPAccessList)
	server.Handle("DELETE", ipAccessListsPath+"/{id}", deleteIPAccessList)

	server.Handle("POST", "/api/2.0/credentials-manager/exchange-tokens/token", func(req Request) any {
		return req.Workspace.CredentialsManagerExchangeToken(req)
	})

	// Notification destinations:
	server.Handle("POST", "/api/2.0/notification-destinations", func(req Request) any {
		return req.Workspace.NotificationDestinationCreate(req)
	})
	server.Handle("GET", "/api/2.0/notification-destinations", func(req Request) any {
		return req.Workspace.NotificationDestinationList(req)
	})
	server.Handle("GET", "/api/2.0/notification-destinations/{id}", func(req Request) any {
		return req.Workspace.NotificationDestinationGet(req)
	})
	server.Handle("PATCH", "/api/2.0/notification-destinations/{id}", func(req Request) any {
		return req.Workspace.NotificationDestinationUpdate(req)
	})
	server.Handle("DELETE", "/api/2.0/notification-destinations/{id}", func(req Request) any {
		return req.Workspace.NotificationDestinationDelete(req)
	})

	const lineage = "/api/2.0/lineage-tracking/"
	server.Handle("POST", lineage+"external-metadata", func(req Request) any {
		return req.Workspace.externalMetadataCreate(req)
	})
	server.Handle("GET", lineage+"external-metadata", func(req Request) any {
		return req.Workspace.externalMetadataList(req)
	})
	server.Handle("GET", lineage+"external-metadata/{name}", func(req Request) any {
		return req.Workspace.externalMetadataGet(req)
	})
	server.Handle("DELETE", lineage+"external-metadata/{name}", func(req Request) any {
		return req.Workspace.externalMetadataDelete(req)
	})
	server.Handle("POST", lineage+"external-lineage", func(req Request) any {
		return req.Workspace.externalLineageCreate(req)
	})
	server.Handle("GET", lineage+"external-lineage", func(req Request) any {
		return req.Workspace.externalLineageList(req)
	})
	server.Handle("DELETE", lineage+"external-lineage", func(req Request) any {
		return req.Workspace.externalLineageDelete(req)
	})

	const providers = "/api/2.1/unity-catalog/providers"
	server.Handle("POST", providers, func(req Request) any {
		return req.Workspace.providerCreate(req)
	})
	server.Handle("GET", providers, func(req Request) any {
		return req.Workspace.providerList(req)
	})
	server.Handle("GET", providers+"/{name}", func(req Request) any {
		return req.Workspace.providerGet(req)
	})
	server.Handle("PATCH", providers+"/{name}", func(req Request) any {
		return req.Workspace.providerUpdate(req)
	})
	server.Handle("DELETE", providers+"/{name}", func(req Request) any {
		return req.Workspace.providerDelete(req)
	})
	server.Handle("GET", providers+"/{name}/shares", func(req Request) any {
		return req.Workspace.providerListShares(req)
	})

	const providerShare = "/api/2.1/data-sharing/providers/{provider}/shares/{name}"
	server.Handle("GET", providerShare, func(req Request) any {
		return req.Workspace.providerShareAssets(req)
	})
	server.Handle("GET", providerShare+"/asset-global-distribution-statuses",
		func(req Request) any {
			return req.Workspace.providerShareStatuses(req)
		})

	const shares = "/api/2.1/unity-catalog/shares"
	server.Handle("POST", shares, func(req Request) any {
		return req.Workspace.shareCreate(req)
	})
	server.Handle("GET", shares, func(req Request) any {
		return req.Workspace.shareList(req)
	})
	server.Handle("GET", shares+"/{name}", func(req Request) any {
		return req.Workspace.shareGet(req)
	})
	server.Handle("PATCH", shares+"/{name}", func(req Request) any {
		return req.Workspace.shareUpdate(req)
	})
	server.Handle("DELETE", shares+"/{name}", func(req Request) any {
		return req.Workspace.shareDelete(req)
	})
	server.Handle("GET", shares+"/{name}/permissions", func(req Request) any {
		return req.Workspace.sharePermissions(req)
	})
	server.Handle("PATCH", shares+"/{name}/permissions", func(req Request) any {
		return req.Workspace.shareUpdatePermissions(req)
	})
	server.Handle("POST", shares+"/{name}/refresh-global-distribution",
		func(req Request) any {
			return req.Workspace.shareRefresh(req)
		})

	const distribution = "/api/2.1/data-sharing/shares/{name}"
	server.Handle("GET", distribution+"/asset-global-distribution-statuses",
		func(req Request) any {
			return req.Workspace.shareStatuses(req)
		})
	server.Handle("GET", distribution+"/global-distribution-regions", func(req Request) any {
		return req.Workspace.shareRegions(req)
	})

	// Delta Sharing recipients, their activation links and their federation policies:
	const recipients = "/api/2.1/unity-catalog/recipients"
	server.Handle("POST", recipients, func(req Request) any {
		return req.Workspace.RecipientCreate(req)
	})
	server.Handle("GET", recipients, func(req Request) any {
		return req.Workspace.recipientList(req)
	})
	server.Handle("GET", recipients+"/{name}", func(req Request) any {
		return req.Workspace.recipientGet(req)
	})
	server.Handle("PATCH", recipients+"/{name}", func(req Request) any {
		return req.Workspace.recipientUpdate(req)
	})
	server.Handle("DELETE", recipients+"/{name}", func(req Request) any {
		return req.Workspace.recipientDelete(req)
	})
	server.Handle("POST", recipients+"/{name}/rotate-token", func(req Request) any {
		return req.Workspace.recipientRotateToken(req)
	})
	server.Handle("GET", recipients+"/{name}/share-permissions", func(req Request) any {
		return req.Workspace.recipientSharePermissions(req)
	})
	// A whole activation link spans several path segments, which the handlers answer as
	// the backend does.
	server.Handle("GET", "/api/2.1/unity-catalog/public/data_sharing_activation_info/{activation_url...}", func(req Request) any {
		return server.RecipientActivationUrlInfo(req)
	})
	server.Handle("GET", "/api/2.1/unity-catalog/public/data_sharing_activation/{activation_url...}", func(req Request) any {
		return server.RecipientRetrieveToken(req)
	})
	server.Handle("POST", "/api/2.0/data-sharing/recipients/{recipient_name}/federation-policies", func(req Request) any {
		return req.Workspace.RecipientFederationPolicyCreate(req)
	})
	server.Handle("GET", "/api/2.0/data-sharing/recipients/{recipient_name}/federation-policies", func(req Request) any {
		return req.Workspace.RecipientFederationPolicyList(req)
	})
	server.Handle("GET", "/api/2.0/data-sharing/recipients/{recipient_name}/federation-policies/{name}", func(req Request) any {
		return req.Workspace.RecipientFederationPolicyGet(req)
	})
	server.Handle("DELETE", "/api/2.0/data-sharing/recipients/{recipient_name}/federation-policies/{name}", func(req Request) any {
		return req.Workspace.RecipientFederationPolicyDelete(req)
	})

	// Resource quotas:
	server.Handle("GET", "/api/2.1/unity-catalog/resource-quotas/all-resource-quotas", func(req Request) any {
		return req.Workspace.ResourceQuotaList(req)
	})
	server.Handle("GET", "/api/2.1/unity-catalog/resource-quotas/{parent_securable_type}/{parent_full_name}/{quota_name}", func(req Request) any {
		return req.Workspace.ResourceQuotaGet(req)
	})

	// Secrets ACLs:
	server.Handle("GET", "/api/2.0/secrets/acls/get", func(req Request) any {
		return req.Workspace.SecretsAclsGet(req)
	})

	server.Handle("GET", "/api/2.0/secrets/acls/list", func(req Request) any {
		return req.Workspace.SecretsListAcls(req)
	})

	server.Handle("POST", "/api/2.0/secrets/acls/put", func(req Request) any {
		return req.Workspace.SecretsAclsPut(req)
	})

	server.Handle("POST", "/api/2.0/secrets/acls/delete", func(req Request) any {
		return req.Workspace.SecretsAclsDelete(req)
	})

	// Unity Catalog base endpoint (used for UC availability check):
	server.Handle("GET", "/api/2.1/unity-catalog", func(req Request) any {
		return map[string]any{
			"metastore_id": TestMetastore.MetastoreId,
		}
	})

	// Unity Catalog Secrets:
	server.Handle("POST", "/api/2.1/unity-catalog/secrets", func(req Request) any {
		return req.Workspace.SecretsUcCreateSecret(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/secrets", func(req Request) any {
		return req.Workspace.secretsUcList(req)
	})

	server.Handle("GET", "/api/2.1/unity-catalog/secrets/{full_name}", func(req Request) any {
		return req.Workspace.SecretsUcGetSecret(req)
	})

	server.Handle("PATCH", "/api/2.1/unity-catalog/secrets/{full_name}", func(req Request) any {
		return req.Workspace.SecretsUcUpdateSecret(req)
	})

	server.Handle("DELETE", "/api/2.1/unity-catalog/secrets/{full_name}", func(req Request) any {
		return req.Workspace.SecretsUcDeleteSecret(req)
	})

	// SCIM users, groups and service principals:
	for _, resourceType := range slices.Sorted(maps.Keys(scimResourceTypes)) {
		path := "/api/2.0/preview/scim/v2/" + resourceType
		server.Handle("POST", path, func(req Request) any {
			return req.Workspace.SCIMCreate(resourceType, req)
		})
		server.Handle("GET", path, func(req Request) any {
			return req.Workspace.SCIMList(resourceType, req)
		})
		server.Handle("GET", path+"/{id}", func(req Request) any {
			return req.Workspace.SCIMGet(resourceType, req)
		})
		server.Handle("PUT", path+"/{id}", func(req Request) any {
			return req.Workspace.SCIMReplace(resourceType, req)
		})
		server.Handle("PATCH", path+"/{id}", func(req Request) any {
			return req.Workspace.SCIMPatch(resourceType, req)
		})
		server.Handle("DELETE", path+"/{id}", func(req Request) any {
			return req.Workspace.SCIMDelete(resourceType, req)
		})
	}

	// Access control:
	server.Handle("GET", "/api/2.0/access-control/check-policy-v2", func(req Request) any {
		return req.Workspace.CheckPolicy(req)
	})

	server.Handle("POST", "/api/2.0/access-control/restricted-sharing-groups", func(req Request) any {
		return req.Workspace.RestrictedSharingGroupCreate(req)
	})

	server.Handle("GET", "/api/2.0/access-control/restricted-sharing-groups", func(req Request) any {
		return req.Workspace.RestrictedSharingGroupList(req)
	})

	server.Handle("GET", "/api/2.0/access-control/restricted-sharing-groups/{id}", func(req Request) any {
		return req.Workspace.RestrictedSharingGroupGet(req)
	})

	server.Handle("DELETE", "/api/2.0/access-control/restricted-sharing-groups/{id}", func(req Request) any {
		return req.Workspace.RestrictedSharingGroupDelete(req)
	})

	server.Handle("POST", "/api/2.0/permissionmigration", func(req Request) any {
		return req.Workspace.MigratePermissions(req)
	})

	server.Handle("GET", "/api/2.0/accounts/{account_id}/oauth2/published-apps", func(req Request) any {
		return listPublishedOAuthApps(req)
	})

	// Account groups, which share the SCIM groups of the workspace, since the fake ignores
	// the account ID in their paths:
	server.Handle("POST", "/api/2.0/accounts/{account_id}/scim/v2/Groups", func(req Request) any {
		return req.Workspace.SCIMCreate("Groups", req)
	})

	server.Handle("GET", "/api/2.0/accounts/{account_id}/scim/v2/Groups", func(req Request) any {
		return req.Workspace.SCIMList("Groups", req)
	})

	server.Handle("GET", "/api/2.0/accounts/{account_id}/scim/v2/Groups/{id}", func(req Request) any {
		return req.Workspace.SCIMGet("Groups", req)
	})

	// Custom OAuth app integrations:
	server.Handle("POST", "/api/2.0/accounts/{account_id}/oauth2/custom-app-integrations", func(req Request) any {
		return req.Workspace.CustomAppIntegrationsCreate(req)
	})

	server.Handle("GET", "/api/2.0/accounts/{account_id}/oauth2/custom-app-integrations", func(req Request) any {
		return req.Workspace.CustomAppIntegrationsList(req)
	})

	// Database Instances:

	server.Handle("POST", "/api/2.0/database/instances", func(req Request) any {
		return req.Workspace.DatabaseInstanceCreate(req)
	})

	server.Handle("GET", "/api/2.0/database/instances", databaseInstanceList)
	server.Handle("GET", "/api/2.0/database/instances/", databaseInstanceList)

	server.Handle("GET", "/api/2.0/database/instances:findByUid", func(req Request) any {
		return req.Workspace.databaseInstanceByUID(req.URL.Query().Get("uid"))
	})

	server.Handle("POST", "/api/2.0/database/credentials", func(req Request) any {
		return req.Workspace.generateDatabaseCredential(req)
	})

	server.Handle("GET", "/api/2.0/database/instances/{name}", func(req Request) any {
		return DatabaseInstanceMapGet(req.Workspace, req.Workspace.DatabaseInstances, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.0/database/instances/{name}", func(req Request) any {
		return req.Workspace.DatabaseInstanceUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/database/instances/{name}", func(req Request) any {
		return DatabaseInstanceMapDelete(req)
	})

	const instance = "/api/2.0/database/instances/{instance_name}"
	const roles = instance + "/roles"

	server.Handle("POST", roles, func(req Request) any {
		return req.Workspace.databaseRoleCreate(req)
	})

	server.Handle("GET", roles, func(req Request) any {
		return req.Workspace.databaseRoleList(req)
	})

	server.Handle("GET", roles+"/{name}", func(req Request) any {
		return req.Workspace.databaseRoleGet(req)
	})

	server.Handle("DELETE", roles+"/{name}", func(req Request) any {
		return req.Workspace.databaseRoleDelete(req)
	})

	server.Handle("POST", "/api/2.0/database/tables", func(req Request) any {
		return req.Workspace.databaseTableCreate(req)
	})

	server.Handle("GET", "/api/2.0/database/tables/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.DatabaseTables, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/database/tables/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.DatabaseTables, req.Vars["name"])
	})

	// Database Catalogs:

	server.Handle("GET", instance+"/catalogs", databaseCatalogList)

	server.Handle("POST", "/api/2.0/database/catalogs", func(req Request) any {
		return req.Workspace.DatabaseCatalogCreate(req)
	})

	server.Handle("GET", "/api/2.0/database/catalogs/{name}", func(req Request) any {
		return req.Workspace.DatabaseCatalogGet(req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.0/database/catalogs/{name}", func(req Request) any {
		return req.Workspace.DatabaseCatalogUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/database/catalogs/{name}", func(req Request) any {
		return req.Workspace.DatabaseCatalogDelete(req.Vars["name"])
	})

	// Synced Database Tables:

	server.Handle("GET", instance+"/synced_tables", func(req Request) any {
		return req.Workspace.syncedDatabaseTableList(req)
	})

	server.Handle("POST", "/api/2.0/database/synced_tables", func(req Request) any {
		return req.Workspace.SyncedDatabaseTableCreate(req)
	})

	server.Handle("PATCH", "/api/2.0/database/synced_tables/{name}", func(req Request) any {
		return req.Workspace.SyncedDatabaseTableUpdate(req, req.Vars["name"])
	})

	server.Handle("GET", "/api/2.0/database/synced_tables/{name}", func(req Request) any {
		return MapGet(req.Workspace, req.Workspace.SyncedDatabaseTables, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/database/synced_tables/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.SyncedDatabaseTables, req.Vars["name"])
	})

	// Clusters:
	server.Handle("POST", "/api/2.1/clusters/resize", func(req Request) any {
		return req.Workspace.ClustersResize(req)
	})

	server.Handle("POST", "/api/2.1/clusters/edit", func(req Request) any {
		return req.Workspace.ClustersEdit(req)
	})

	server.Handle("GET", "/api/2.1/clusters/get", func(req Request) any {
		clusterId := req.URL.Query().Get("cluster_id")
		return req.Workspace.ClustersGet(req, clusterId)
	})

	server.Handle("POST", "/api/2.1/clusters/create", func(req Request) any {
		return req.Workspace.ClustersCreate(req)
	})

	server.Handle("POST", "/api/2.1/clusters/delete", func(req Request) any {
		return req.Workspace.ClustersDelete(req)
	})

	server.Handle("POST", "/api/2.1/clusters/start", func(req Request) any {
		return req.Workspace.ClustersStart(req)
	})

	server.Handle("POST", "/api/2.1/clusters/permanent-delete", func(req Request) any {
		return req.Workspace.ClustersPermanentDelete(req)
	})

	// Cluster libraries:
	server.Handle("POST", "/api/2.0/libraries/install", func(req Request) any {
		return req.Workspace.LibrariesInstall(req)
	})

	server.Handle("POST", "/api/2.0/libraries/uninstall", func(req Request) any {
		return req.Workspace.LibrariesUninstall(req)
	})

	server.Handle("GET", "/api/2.0/libraries/cluster-status", func(req Request) any {
		return req.Workspace.LibrariesClusterStatus(req, req.URL.Query().Get("cluster_id"))
	})

	addExperimentHandlers(server)
	addMLflowRunHandlers(server)
	addLoggedModelHandlers(server)
	addIssueHandlers(server)

	addModelRegistryHandlers(server)

	// Serving Endpoints:
	const servingEndpoints = "/api/2.0/serving-endpoints"
	const servedModel = servingEndpoints + "/{name}/served-models/{model}"
	server.Handle("GET", servingEndpoints, listServingEndpoints)
	server.Handle("GET", servedModel+"/build-logs", servingEndpointLogs)
	server.Handle("GET", servedModel+"/logs", servingEndpointLogs)
	server.Handle("PUT", servingEndpoints+"/{name}/rate-limits",
		putServingEndpointRateLimits)

	server.Handle("GET", "/api/2.0/serving-endpoints/{name}", func(req Request) any {
		return req.Workspace.ServingEndpointGet(req.Vars["name"])
	})

	server.Handle("POST", "/api/2.0/serving-endpoints", func(req Request) any {
		return req.Workspace.ServingEndpointCreate(req)
	})

	server.Handle("PUT", "/api/2.0/serving-endpoints/{name}/config", func(req Request) any {
		return req.Workspace.ServingEndpointUpdate(req, req.Vars["name"])
	})

	server.Handle("DELETE", "/api/2.0/serving-endpoints/{name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.ServingEndpoints, req.Vars["name"])
	})

	server.Handle("PUT", "/api/2.0/serving-endpoints/{name}/ai-gateway", func(req Request) any {
		return req.Workspace.ServingEndpointPutAiGateway(req, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.0/serving-endpoints/{name}/notifications", func(req Request) any {
		return req.Workspace.ServingEndpointUpdateNotifications(req, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.0/serving-endpoints/{name}/tags", func(req Request) any {
		return req.Workspace.ServingEndpointPatchTags(req, req.Vars["name"])
	})

	server.Handle("PATCH", "/api/2.0/serving-endpoints/{name}/telemetry-config", func(req Request) any {
		return req.Workspace.ServingEndpointPatchTelemetryConfig(req, req.Vars["name"])
	})

	search := aiSearchRoot + "workspaces/{workspace}/endpoints"
	indexes := search + "/{endpoint}/indexes"
	server.Handle("POST", search, createSearchEndpoint)
	server.Handle("GET", search, listSearchEndpoints)
	server.Handle("GET", search+"/{endpoint}", searchEndpoint)
	server.Handle("DELETE", search+"/{endpoint}", searchEndpoint)
	server.Handle("POST", indexes, searchIndexes)
	server.Handle("GET", indexes, searchIndexes)
	server.Handle("GET", indexes+"/{index}", searchIndex)
	server.Handle("DELETE", indexes+"/{index}", searchIndex)
	server.Handle("POST", indexes+"/{index}", searchIndex)

	// Vector Search Endpoints:

	server.Handle("POST", "/api/2.0/vector-search/endpoints", func(req Request) any {
		return req.Workspace.VectorSearchEndpointCreate(req)
	})

	server.Handle("GET", "/api/2.0/vector-search/endpoints", func(req Request) any {
		return MapList(req.Workspace, req.Workspace.VectorSearchEndpoints, "endpoints")
	})

	server.Handle("GET", "/api/2.0/vector-search/endpoints/{endpoint_name}", func(req Request) any {
		return MapGetSettled(req.Workspace, req.Workspace.VectorSearchEndpoints, req.Vars["endpoint_name"], func(e vectorsearch.EndpointInfo) vectorsearch.EndpointInfo {
			if e.EndpointStatus != nil && e.EndpointStatus.State == vectorsearch.EndpointStatusStateProvisioning {
				e.EndpointStatus = &vectorsearch.EndpointStatus{State: vectorsearch.EndpointStatusStateOnline}
			}
			return e
		})
	})

	server.Handle("PATCH", "/api/2.0/vector-search/endpoints/{endpoint_name}", func(req Request) any {
		return req.Workspace.VectorSearchEndpointUpdate(req, req.Vars["endpoint_name"])
	})

	server.Handle("DELETE", "/api/2.0/vector-search/endpoints/{endpoint_name}", func(req Request) any {
		return MapDelete(req.Workspace, req.Workspace.VectorSearchEndpoints, req.Vars["endpoint_name"])
	})

	server.Handle("PATCH", "/api/2.0/vector-search/endpoints/{endpoint_name}/budget-policy", func(req Request) any {
		return req.Workspace.VectorSearchEndpointUpdateBudgetPolicy(req, req.Vars["endpoint_name"])
	})

	const endpoint = "/api/2.0/vector-search/endpoints/{endpoint_name}"
	server.Handle("POST", endpoint+"/start", func(req Request) any {
		return req.Workspace.setEndpointState(
			req.Vars["endpoint_name"], vectorsearch.EndpointStatusStateOnline,
		)
	})

	server.Handle("POST", endpoint+"/stop", func(req Request) any {
		return req.Workspace.setEndpointState(
			req.Vars["endpoint_name"], vectorsearch.EndpointStatusStateStopped,
		)
	})

	server.Handle("PATCH", endpoint+"/tags", func(req Request) any {
		return req.Workspace.updateEndpointTags(req, req.Vars["endpoint_name"])
	})

	// Vector Search Indexes:

	server.Handle("POST", "/api/2.0/vector-search/indexes", func(req Request) any {
		return req.Workspace.VectorSearchIndexCreate(req)
	})

	server.Handle("GET", "/api/2.0/vector-search/indexes", func(req Request) any {
		return req.Workspace.vectorSearchIndexesList(req)
	})

	server.Handle("GET", "/api/2.0/vector-search/indexes/{index_name}", func(req Request) any {
		return MapGetSettled(req.Workspace, req.Workspace.VectorSearchIndexes, req.Vars["index_name"], func(i fakeVectorSearchIndex) fakeVectorSearchIndex {
			if i.Status != nil && !i.Status.Ready && i.Status.DetailedState == "" {
				i.Status = &vectorsearch.VectorIndexStatus{Ready: true}
			}
			return i
		})
	})

	server.Handle("DELETE", "/api/2.0/vector-search/indexes/{index_name}", func(req Request) any {
		return req.Workspace.VectorSearchIndexDelete(req.Vars["index_name"])
	})

	const index = "/api/2.0/vector-search/indexes/{index_name}"
	server.Handle("POST", index+"/upsert-data",
		vectorIndexAction((*fakeVectorSearchIndex).upsert))
	server.Handle("DELETE", index+"/delete-data",
		vectorIndexAction((*fakeVectorSearchIndex).deleteData))
	server.Handle("POST", index+"/scan", vectorIndexAction((*fakeVectorSearchIndex).scan))
	server.Handle("POST", index+"/query",
		vectorIndexAction((*fakeVectorSearchIndex).query))
	server.Handle("POST", index+"/query-next-page",
		vectorIndexAction((*fakeVectorSearchIndex).queryNextPage))
	server.Handle("POST", index+"/sync", vectorIndexAction((*fakeVectorSearchIndex).sync))

	// Generic permissions endpoints
	server.Handle("GET", "/api/2.0/permissions/{object_type}/{object_id}", func(req Request) any {
		return req.Workspace.GetPermissions(req)
	})

	server.Handle("GET", "/api/2.0/permissions/{prefix}/{object_type}/{object_id}", func(req Request) any {
		return req.Workspace.GetPermissions(req)
	})

	server.Handle("PUT", "/api/2.0/permissions/{object_type}/{object_id}", func(req Request) any {
		return req.Workspace.SetPermissions(req)
	})

	server.Handle("PUT", "/api/2.0/permissions/{prefix}/{object_type}/{object_id}", func(req Request) any {
		return req.Workspace.SetPermissions(req)
	})

	server.Handle("PATCH", "/api/2.0/permissions/{object_type}/{object_id}", func(req Request) any {
		return req.Workspace.UpdatePermissions(req)
	})

	server.Handle("PATCH", "/api/2.0/permissions/{prefix}/{object_type}/{object_id}", func(req Request) any {
		return req.Workspace.UpdatePermissions(req)
	})

	server.Handle("GET", "/api/2.0/permissions/{object_type}/{object_id}/permissionLevels", func(req Request) any {
		return req.Workspace.GetPermissionLevels(req)
	})

	server.Handle("GET", "/api/2.0/permissions/{prefix}/{object_type}/{object_id}/permissionLevels", func(req Request) any {
		return req.Workspace.GetPermissionLevels(req)
	})

	const (
		migrations  = postgresPrefix + "migrations"
		migration   = migrations + "/{migration_id}"
		assessments = migration + "/assessments"
		project     = postgresPrefix + "projects/{project_id}"
		snapshots   = project + "/snapshots"
		branch      = project + "/branches/{branch_id}"
		configs     = branch + "/databases/{database_id}/cdf-configs"
		config      = configs + "/{config_id}"
		statuses    = config + "/cdf-statuses"
	)
	server.Handle("POST", migrations, createPostgresMigration)
	server.Handle("GET", migrations, listPostgresMigrations)
	server.Handle("GET", migration, func(req Request) any {
		return postgresGet(req, req.Workspace.PostgresMigrations, "migration")
	})
	server.Handle("POST", migration+"/assess", assessPostgresMigration)
	server.Handle("GET", assessments, listPostgresAssessments)
	server.Handle("GET", assessments+"/{assessment_id}", func(req Request) any {
		return postgresGet(req, req.Workspace.PostgresAssessments, "assessment")
	})
	server.Handle("GET", migration+"/operations/{operation_id}", func(req Request) any {
		return req.Workspace.PostgresOperationGet(postgresName(req))
	})

	server.Handle("POST", snapshots, createPostgresSnapshot)
	server.Handle("GET", snapshots, listPostgresSnapshots)
	server.Handle("GET", snapshots+"/{snapshot_id}", func(req Request) any {
		return postgresGet(req, req.Workspace.PostgresSnapshots, "snapshot")
	})

	server.Handle("POST", configs, createPostgresCdfConfig)
	server.Handle("GET", configs, listPostgresCdfConfigs)
	server.Handle("GET", config, func(req Request) any {
		return postgresGet(req, req.Workspace.PostgresCdfConfigs, "CDF config")
	})
	server.Handle("GET", statuses, listPostgresCdfStatuses)
	server.Handle("GET", statuses+"/{table}", getPostgresCdfStatus)
	server.Handle("POST", branch+"/roles/{role_id}/password", revealPostgresRolePassword)

	// Postgres Operations (must be before specific resource routes):
	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/endpoints/" + req.Vars["endpoint_id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"] + "/data-api/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/snapshot-schedule/operations/{operation_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/snapshot-schedule/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	// Postgres Projects:
	server.Handle("POST", "/api/2.0/postgres/projects", func(req Request) any {
		projectID := req.URL.Query().Get("project_id")
		return req.Workspace.PostgresProjectCreate(req, projectID)
	})

	server.Handle("GET", "/api/2.0/postgres/projects", func(req Request) any {
		return req.Workspace.PostgresProjectList(req)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"]
		return req.Workspace.PostgresProjectGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"]
		return req.Workspace.PostgresProjectUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"]
		return req.Workspace.PostgresProjectDelete(name)
	})

	// Postgres Branches:
	server.Handle("POST", "/api/2.0/postgres/projects/{project_id}/branches", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"]
		branchID := req.URL.Query().Get("branch_id")
		replaceExisting := req.URL.Query().Get("replace_existing") == "true"
		return req.Workspace.PostgresBranchCreate(req, parent, branchID, replaceExisting)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"]
		return req.Workspace.PostgresBranchList(req, parent)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresBranchGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresBranchUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresBranchDelete(name)
	})

	// Postgres Snapshot Schedules (a per-branch singleton; no create/delete):
	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/snapshot-schedule", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/snapshot-schedule"
		return req.Workspace.PostgresSnapshotScheduleGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/snapshot-schedule", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/snapshot-schedule"
		return req.Workspace.PostgresSnapshotScheduleUpdate(req, name)
	})

	// Postgres Endpoints:
	server.Handle("POST", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/endpoints", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		endpointID := req.URL.Query().Get("endpoint_id")
		replaceExisting := req.URL.Query().Get("replace_existing") == "true"
		return req.Workspace.PostgresEndpointCreate(req, parent, endpointID, replaceExisting)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/endpoints", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresEndpointList(req, parent)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/endpoints/" + req.Vars["endpoint_id"]
		return req.Workspace.PostgresEndpointGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/endpoints/" + req.Vars["endpoint_id"]
		return req.Workspace.PostgresEndpointUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/endpoints/" + req.Vars["endpoint_id"]
		return req.Workspace.PostgresEndpointDelete(name)
	})

	// Postgres Catalogs:
	server.Handle("POST", "/api/2.0/postgres/catalogs", func(req Request) any {
		catalogID := req.URL.Query().Get("catalog_id")
		return req.Workspace.PostgresCatalogCreate(req, catalogID)
	})

	server.Handle("GET", "/api/2.0/postgres/catalogs/{id}", func(req Request) any {
		return req.Workspace.PostgresCatalogGet("catalogs/" + req.Vars["id"])
	})

	server.Handle("DELETE", "/api/2.0/postgres/catalogs/{id}", func(req Request) any {
		return req.Workspace.PostgresCatalogDelete("catalogs/" + req.Vars["id"])
	})

	// Operations for catalogs are nested under the resource. Matches the real
	// API and what the SDK polls based on the operation.Name we return.
	server.Handle("GET", "/api/2.0/postgres/catalogs/{id}/operations/{operation_id}", func(req Request) any {
		name := "catalogs/" + req.Vars["id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	// Postgres Databases:
	server.Handle("POST", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		databaseID := req.URL.Query().Get("database_id")
		replaceExisting := req.URL.Query().Get("replace_existing") == "true"
		return req.Workspace.PostgresDatabaseCreate(req, parent, databaseID, replaceExisting)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresDatabaseList(req, parent)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"]
		return req.Workspace.PostgresDatabaseGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"]
		return req.Workspace.PostgresDatabaseUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"]
		return req.Workspace.PostgresDatabaseDelete(name)
	})

	// Postgres Data API (a per-database singleton):
	server.Handle("POST", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"]
		return req.Workspace.PostgresDataApiCreate(req, parent)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"] + "/data-api"
		return req.Workspace.PostgresDataApiGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"] + "/data-api"
		return req.Workspace.PostgresDataApiUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/databases/" + req.Vars["database_id"] + "/data-api"
		return req.Workspace.PostgresDataApiDelete(name)
	})

	// Postgres Roles:
	server.Handle("POST", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		roleID := req.URL.Query().Get("role_id")
		replaceExisting := req.URL.Query().Get("replace_existing") == "true"
		return req.Workspace.PostgresRoleCreate(req, parent, roleID, replaceExisting)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresRoleList(req, parent)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"]
		return req.Workspace.PostgresRoleGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"]
		return req.Workspace.PostgresRoleUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"]
		return req.Workspace.PostgresRoleDelete(name)
	})

	// Postgres Synced Tables:
	server.Handle("POST", "/api/2.0/postgres/synced_tables", func(req Request) any {
		syncedTableID := req.URL.Query().Get("synced_table_id")
		return req.Workspace.PostgresSyncedTableCreate(req, syncedTableID)
	})

	server.Handle("GET", "/api/2.0/postgres/synced_tables/{id}", func(req Request) any {
		return req.Workspace.PostgresSyncedTableGet("synced_tables/" + req.Vars["id"])
	})

	server.Handle("DELETE", "/api/2.0/postgres/synced_tables/{id}", func(req Request) any {
		return req.Workspace.PostgresSyncedTableDelete("synced_tables/" + req.Vars["id"])
	})

	server.Handle("GET", "/api/2.0/postgres/synced_tables/{id}/operations/{operation_id}", func(req Request) any {
		name := "synced_tables/" + req.Vars["id"] + "/operations/" + req.Vars["operation_id"]
		return req.Workspace.PostgresOperationGet(name)
	})

	server.Handle("GET", "/api/2.0/postgres/operations/{operation_id}", func(req Request) any {
		return req.Workspace.PostgresOperationGet("operations/" + req.Vars["operation_id"])
	})

	// Postgres Roles:
	server.Handle("POST", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		roleID := req.URL.Query().Get("role_id")
		replaceExisting := req.URL.Query().Get("replace_existing") == "true"
		return req.Workspace.PostgresRoleCreate(req, parent, roleID, replaceExisting)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles", func(req Request) any {
		parent := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"]
		return req.Workspace.PostgresRoleList(req, parent)
	})

	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"]
		return req.Workspace.PostgresRoleGet(name)
	})

	server.Handle("PATCH", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"]
		return req.Workspace.PostgresRoleUpdate(req, name)
	})

	server.Handle("DELETE", "/api/2.0/postgres/projects/{project_id}/branches/{branch_id}/roles/{role_id}", func(req Request) any {
		name := "projects/" + req.Vars["project_id"] + "/branches/" + req.Vars["branch_id"] + "/roles/" + req.Vars["role_id"]
		return req.Workspace.PostgresRoleDelete(name)
	})

	// Catch-all handler for invalid postgres resource names.
	// This handles cases like GET /api/2.0/postgres/1234 where "1234" is not a valid resource name.
	server.Handle("GET", "/api/2.0/postgres/{name}", func(req Request) any {
		return apiError(404, "NOT_FOUND", "resource not found")
	})

	// The stubs a test registers come first, so a conflict with them panics here.
	server.prepare()
}

// identityMeNotEnabledResponse is the answer of a workspace whose account does not enable
// identity/me: HTTP 501 with NOT_IMPLEMENTED, as the service returns it.
func identityMeNotEnabledResponse() Response {
	return Response{StatusCode: http.StatusNotImplemented, Body: map[string]any{"error_code": "NOT_IMPLEMENTED", "message": "Me API is not enabled."}}
}

// SCIMGroupCallerResponse is SCIM /Me rejecting an assumed-group caller. The message rides in
// scimType and the detail is the schema-generic bad-request text, as the server's SCIM error
// encoder writes them; the SDK joins both into the error message.
func SCIMGroupCallerResponse() Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"schemas":  "urn:ietf:params:scim:api:messages:2.0:Error",
			"scimType": "scim/Me is not supported when the caller is a group identity",
			"detail":   "Request is unparsable, syntactically incorrect, or violates schema.",
			"status":   "400",
		},
	}
}
