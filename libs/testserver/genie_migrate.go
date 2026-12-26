package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/geniemigrate"
)

type migrationProject struct {
	geniemigrate.Project
	files      map[string]geniemigrate.ProjectFile
	operations map[string]*conversionOperation
}

type conversionOperation struct {
	run    geniemigrate.ConversionRun
	polled bool
}

func addGenieMigrateHandlers(server *Server) {
	const projects = "/api/2.0/migrations/projects"
	const project = projects + "/{project}"
	const files = project + "/files"
	server.Handle("POST", projects, createMigrationProject)
	server.Handle("GET", projects, listMigrationProjects)
	server.Handle("GET", project, withProject((*migrationProject).get))
	server.Handle("DELETE", project, withProject((*migrationProject).delete))
	server.Handle("POST", files+":add", withProject((*migrationProject).addFiles))
	server.Handle("GET", files, withProject((*migrationProject).listFiles))
	server.Handle("GET", files+"/{file}", withProject((*migrationProject).getFile))
	server.Handle("POST", files+":remove", withProject((*migrationProject).removeFiles))
	server.Handle("POST", files+":convert", withProject((*migrationProject).convert))
	server.Handle("GET", project+"/operations/{operation}",
		withProject((*migrationProject).getOperation))
	server.Handle("POST", files+":review", withProject((*migrationProject).review))
	server.Handle("POST", files+":unreview", withProject((*migrationProject).unreview))
}

func withProject(handle func(*migrationProject, Request) Response) HandlerFunc {
	return func(req Request) any {
		s := req.Workspace
		defer s.LockUnlock()()
		name := "projects/" + req.Vars["project"]
		project, ok := s.MigrationProjects[name]
		if !ok {
			return resourceNotFound[geniemigrate.Project](name)
		}
		return handle(project, req)
	}
}

func createMigrationProject(req Request) any {
	var p geniemigrate.Project
	if err := json.Unmarshal(req.Body, &p); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	config := p.ProjectConfig
	dest := config.DestinationLocation
	if strings.TrimSpace(p.DisplayName) == "" || config.SourceDialect == "" ||
		config.TargetFramework == "" || dest == nil || dest.Workspace == nil ||
		(dest.Workspace.Path == "" && dest.Workspace.ObjectId == 0) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Incomplete migration project")
	}
	s := req.Workspace
	defer s.LockUnlock()()
	p.Name = fmt.Sprintf("projects/%d", s.nextID())
	p.CreateTime = nowTime(s)
	p.UpdateTime = p.CreateTime
	p.ChangesLocked = false
	s.MigrationProjects[p.Name] = &migrationProject{
		Project:    p,
		files:      map[string]geniemigrate.ProjectFile{},
		operations: map[string]*conversionOperation{},
	}
	return p
}

func listMigrationProjects(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	query := req.URL.Query()
	filter := query.Get("filter")
	var folder string
	if filter != "" {
		key, value, _ := strings.Cut(filter, "=")
		path, err := strconv.Unquote(strings.TrimSpace(value))
		if strings.TrimSpace(key) != "folder" || err != nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Expected a folder filter")
		}
		folder = path
	}
	var projects []map[string]any
	for _, name := range slices.Sorted(maps.Keys(s.MigrationProjects)) {
		p := s.MigrationProjects[name]
		if filter != "" && p.Folder != folder {
			continue
		}
		// List omits project_config, which the SDK's Project always marshals.
		projects = append(projects, map[string]any{
			"name":         name,
			"display_name": p.DisplayName,
			"folder":       p.Folder,
			"create_time":  p.CreateTime,
			"update_time":  p.UpdateTime,
		})
	}
	size, _ := strconv.Atoi(query.Get("page_size"))
	if size <= 0 {
		size = 100
	}
	page, token, invalid := pageAtOffset(req, projects, min(size, 500))
	if invalid != nil {
		return *invalid
	}
	return map[string]any{"projects": page, "next_page_token": token}
}

func (p *migrationProject) get(Request) Response {
	return Response{Body: p.Project}
}

func (p *migrationProject) delete(req Request) Response {
	delete(req.Workspace.MigrationProjects, p.Name)
	return Response{}
}

func (p *migrationProject) addFiles(req Request) Response {
	var add geniemigrate.AddProjectFilesRequest
	if err := json.Unmarshal(req.Body, &add); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	if len(add.Sources) == 0 || len(add.Sources) > 500 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Expected 1 to 500 sources")
	}
	var files []geniemigrate.ProjectFile
	seen := map[string]bool{}
	for _, src := range add.Sources {
		if src.Workspace == nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Expected a workspace file")
		}
		loc := *src.Workspace
		if loc.ObjectId != 0 {
			loc.Path = ""
			for path, entry := range req.Workspace.files {
				if entry.Info.ObjectId == loc.ObjectId {
					loc.Path = path
					break
				}
			}
		}
		entry, ok := req.Workspace.files[loc.Path]
		if !ok {
			return apiError(404, "NOT_FOUND", "Source file not found: "+loc.Path)
		}
		if seen[loc.Path] {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Duplicate source: "+loc.Path)
		}
		seen[loc.Path] = true
		loc.ObjectId = entry.Info.ObjectId
		file := geniemigrate.ProjectFile{
			Source:      &geniemigrate.Location{Workspace: &loc},
			DerivedFrom: src.DerivedFrom,
		}
		for _, existing := range p.files {
			if existing.Source.Workspace.ObjectId == loc.ObjectId {
				file.Name = existing.Name
				file.DerivedFrom = existing.DerivedFrom
				break
			}
		}
		if file.Name == "" {
			file.Name = fmt.Sprintf("%s/files/%d", p.Name, req.Workspace.nextID())
		}
		files = append(files, file)
	}
	for _, file := range files {
		if _, exists := p.files[file.Name]; !exists {
			p.files[file.Name] = file
		}
	}
	return Response{Body: geniemigrate.AddProjectFilesResponse{Files: files}}
}

func (p *migrationProject) getFile(req Request) Response {
	name := p.Name + "/files/" + req.Vars["file"]
	file, ok := p.files[name]
	if !ok {
		return resourceNotFound[geniemigrate.ProjectFile](name)
	}
	return Response{Body: file}
}

func (p *migrationProject) listFiles(req Request) Response {
	files := listChildren(p.files, p.Name+"/files/")
	size, _ := strconv.Atoi(req.URL.Query().Get("page_size"))
	if size <= 0 {
		size = 500
	}
	page, token, invalid := pageAtOffset(req, files, size)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: geniemigrate.ListProjectFilesResponse{
		ProjectFiles: page, NextPageToken: token,
	}}
}

// Resolve the entire batch before changing any file.
func (p *migrationProject) selectedFiles(
	names []string, limit int,
) ([]geniemigrate.ProjectFile, *Response) {
	if len(names) == 0 || len(names) > limit {
		resp := apiError(400, "INVALID_PARAMETER_VALUE",
			fmt.Sprintf("Expected 1 to %d files", limit))
		return nil, &resp
	}
	var files []geniemigrate.ProjectFile
	seen := map[string]bool{}
	for _, name := range names {
		file, ok := p.files[name]
		if !ok {
			resp := resourceNotFound[geniemigrate.ProjectFile](name)
			return nil, &resp
		}
		if seen[name] {
			resp := apiError(400, "INVALID_PARAMETER_VALUE", "Duplicate file: "+name)
			return nil, &resp
		}
		seen[name] = true
		files = append(files, file)
	}
	return files, nil
}

func (p *migrationProject) removeFiles(req Request) Response {
	var remove geniemigrate.RemoveProjectFilesRequest
	if err := json.Unmarshal(req.Body, &remove); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	files, invalid := p.selectedFiles(remove.Names, 10)
	if invalid != nil {
		return *invalid
	}
	for i, file := range files {
		delete(p.files, file.Name)
		files[i].Status = ""
	}
	return Response{Body: geniemigrate.RemoveProjectFilesResponse{Files: files}}
}

func (p *migrationProject) convert(req Request) Response {
	var convert geniemigrate.ConvertProjectFilesRequest
	if err := json.Unmarshal(req.Body, &convert); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	files, invalid := p.selectedFiles(convert.Names, 500)
	if invalid != nil {
		return *invalid
	}
	run := geniemigrate.ConversionRun{
		Project:        p.Name,
		SkillSelection: convert.SkillSelection,
		State:          geniemigrate.ConversionRunStateConversionRunStateActive,
	}
	for _, file := range files {
		if file.Status == "FILE_STATUS_REVIEWED" || file.Status == "FILE_STATUS_IN_PROGRESS" {
			return apiError(400, "INVALID_STATE", "Cannot convert "+file.Name)
		}
		run.Files = append(run.Files, geniemigrate.ConversionRunFile{
			Name: file.Name, Status: "FILE_STATUS_IN_PROGRESS",
		})
	}
	for _, file := range files {
		file.Status = "FILE_STATUS_IN_PROGRESS"
		p.files[file.Name] = file
	}
	// Only the source dialect and target framework stay locked after conversion.
	p.ChangesLocked = true
	p.UpdateTime = nowTime(req.Workspace)
	name := fmt.Sprintf("%s/operations/%d", p.Name, len(p.operations)+1)
	p.operations[name] = &conversionOperation{run: run}
	return Response{Body: geniemigrate.Operation{Name: name}}
}

func (p *migrationProject) getOperation(req Request) Response {
	name := p.Name + "/operations/" + req.Vars["operation"]
	op, ok := p.operations[name]
	if !ok {
		return resourceNotFound[geniemigrate.Operation](name)
	}
	// The first poll exposes the running operation to --no-wait. The next
	// poll finishes it, keeping the run's results independent of later reviews.
	if op.polled && op.run.State == "CONVERSION_RUN_STATE_ACTIVE" {
		op.run.State = "CONVERSION_RUN_STATE_COMPLETED"
		// The server may still be encoding the previous poll's metadata.
		op.run.Files = slices.Clone(op.run.Files)
		for i, f := range op.run.Files {
			op.run.Files[i].Status = "FILE_STATUS_SUCCESS"
			if file, ok := p.files[f.Name]; ok {
				file.Status = "FILE_STATUS_SUCCESS"
				p.files[f.Name] = file
			}
		}
	}
	op.polled = true
	done := op.run.State == "CONVERSION_RUN_STATE_COMPLETED"
	result := map[string]any{"name": name, "done": done, "metadata": op.run}
	if done {
		result["response"] = geniemigrate.ConvertProjectFilesResponse{Run: &op.run}
	}
	return Response{Body: result}
}

func (p *migrationProject) review(req Request) Response {
	return p.setReviewStatus(req, "FILE_STATUS_SUCCESS", "FILE_STATUS_REVIEWED")
}

func (p *migrationProject) unreview(req Request) Response {
	return p.setReviewStatus(req, "FILE_STATUS_REVIEWED", "FILE_STATUS_SUCCESS")
}

func (p *migrationProject) setReviewStatus(
	req Request, from, to geniemigrate.FileStatus,
) Response {
	var review geniemigrate.ReviewProjectFilesRequest
	if err := json.Unmarshal(req.Body, &review); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	files, invalid := p.selectedFiles(review.Names, 100)
	if invalid != nil {
		return *invalid
	}
	for _, file := range files {
		if file.Status != from {
			return apiError(400, "INVALID_STATE", "Unexpected status for "+file.Name)
		}
	}
	for i := range files {
		files[i].Status = to
		p.files[files[i].Name] = files[i]
	}
	return Response{Body: geniemigrate.ReviewProjectFilesResponse{ProjectFiles: files}}
}
