package testserver

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/apps"
)

// The fake uses a single informational rule for print statements. Snapshot the
// findings at deploy time so later workspace edits cannot change a deployment.
func (s *FakeWorkspace) recordAppFindings(app string, deployment *apps.AppDeployment) {
	if deployment.SourceCodePath == "" {
		return
	}
	parent := "apps/" + app + "/deployments/" + deployment.DeploymentId
	prefix := cleanWorkspacePath(deployment.SourceCodePath) + "/"
	var findings []apps.AppDeploymentScanFinding
	for _, file := range listChildren(s.files, prefix) {
		if !strings.HasSuffix(file.Info.Path, ".py") {
			continue
		}
		relative := strings.TrimPrefix(file.Info.Path, prefix)
		for i, line := range strings.Split(string(file.Data), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "print(") {
				continue
			}
			key := fmt.Sprintf("print:%s:%d", relative, i+1)
			id := base64.RawURLEncoding.EncodeToString([]byte(key))
			findings = append(findings, apps.AppDeploymentScanFinding{
				Name:      parent + "/scanFindings/" + id,
				FindingId: id,
				FilePath:  relative,
				Line:      i + 1,
				Category:  apps.ScanFindingCategoryScanFindingCategoryCodeAnalysis,
				Severity:  apps.ScanFindingSeverityScanFindingSeverityInfo,
				RuleId:    "print",
				Message:   "Use a logger for application output.",
			})
		}
	}
	if len(findings) > 0 {
		deployment.ScanStatus = apps.AppDeploymentScanStatusAppDeploymentScanStatusFindings
	}
	s.deploymentFindings[parent] = findings
}

func appDeploymentFindings(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	app, id := req.Vars["name"], req.Vars["deployment_id"]
	parent := "apps/" + app + "/deployments/" + id
	findings, ok := s.deploymentFindings[parent]
	if !ok {
		// An app's initial deployment has no source files to scan.
		active := s.Apps[app].ActiveDeployment
		if active == nil || active.DeploymentId != id {
			return resourceNotFound[apps.AppDeployment](parent)
		}
	}
	if findingID := req.Vars["finding_id"]; findingID != "" {
		for _, finding := range findings {
			if finding.FindingId == findingID {
				return finding
			}
		}
		return resourceNotFound[apps.AppDeploymentScanFinding](findingID)
	}
	page, next, err := pageByOffset(req, findings, "page_size")
	if err != nil {
		return *err
	}
	return apps.ListAppDeploymentScanFindingsResponse{
		AppDeploymentScanFindings: page, NextPageToken: next,
	}
}
