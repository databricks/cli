package libraries

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// PlanLocalLibraryPaths returns the local files to upload when applying a saved plan.
// These are the files LocalLibraryPaths returns, plus every other local file that the
// plan's resources reference under the remote upload directory. LocalLibraryPaths
// recomputes the upload set from the local files, while the plan recorded the names
// that existed at "bundle plan" time. The two differ when the files changed in between,
// and for references SwitchToPatchedWheels does not rewrite (such as pipeline
// environment dependencies on a dynamic_version wheel). The upload step empties the
// remote directory first, so a referenced file that is not uploaded is lost. If a file
// the bundle itself uploads for a resource (see planUploadReferences) has no local
// counterpart, it returns an error, before anything is cleaned up or uploaded. With
// skip_artifact_cleanup an earlier deploy may have left the file in the upload
// directory, so a missing file is looked up there first.
func PlanLocalLibraryPaths(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) ([]string, error) {
	paths, err := LocalLibraryPaths(ctx, b)
	if err != nil {
		return nil, err
	}

	// Without an upload path there is nothing to compare with; the upload step
	// reports the same error if anything needs uploading.
	uploadFiler, uploadPath, diags := GetFilerForLibraries(ctx, b)
	if diags.HasError() {
		return paths, nil
	}

	have := make(map[string]bool, len(paths))
	for _, p := range paths {
		have[filepath.Base(p)] = true
	}
	// Artifact cleanup empties the upload directory, so unchanged resources lose their
	// files too unless they are uploaded again. It keeps the directory's files with
	// skip_artifact_cleanup and for a plan that --select made partial (see
	// phases.uploadPlanLibraries).
	skipCleanup := b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.SkipArtifactCleanup)
	keepsFiles := skipCleanup || plan.NotSelected > 0
	required, optional := planUploadReferences(plan, uploadPath, !keepsFiles, newUploadOwners(ctx, b, uploadPath))
	var missing []string
	for _, name := range slices.Concat(required, optional) {
		if !have[name] {
			missing = append(missing, name)
			have[name] = true
		}
	}
	if len(missing) == 0 {
		return paths, nil
	}

	candidates := localUploadCandidates(ctx, b, missing)
	isRequired := make(map[string]bool, len(required))
	for _, name := range required {
		isRequired[name] = true
	}
	var notFound []string
	for _, name := range missing {
		if p, ok := candidates[name]; ok {
			paths = append(paths, p)
			continue
		}
		if isRequired[name] {
			notFound = append(notFound, name)
		}
	}
	if skipCleanup && len(notFound) > 0 {
		var stillMissing []string
		for _, name := range notFound {
			_, err := uploadFiler.Stat(ctx, name)
			if errors.Is(err, fs.ErrNotExist) {
				stillMissing = append(stillMissing, name)
			} else if err != nil {
				return nil, fmt.Errorf("checking %s in %s: %w", name, uploadPath, err)
			}
		}
		notFound = stillMissing
	}
	if len(notFound) > 0 {
		return nil, fmt.Errorf("the plan references %s, which no local file provides; the local files changed since the plan was created or the plan comes from another checkout, run 'bundle plan' again", strings.Join(notFound, ", "))
	}

	slices.Sort(paths)
	return paths, nil
}

// planUploadReferences returns the sorted base names of the files directly under
// uploadPath that the plan's resources reference, split by whether the deploy needs them.
//
// Required are the files the bundle itself uploads for a resource, as owners tells:
//   - in the planned state of a resource the plan creates or updates, a reference
//     anywhere to a file an artifact produced, a value that is exactly the uploaded path
//     of one of the resource's own local libraries at the field (and task) where the
//     configuration declares it, or the wheels a python_wheel_wrapper notebook installs
//     when the resource runs that notebook;
//   - if requireUnchanged is set, the same library and notebook references in the
//     remote state of a resource the plan leaves unchanged (its entry carries no planned
//     state), because artifact cleanup deletes them too.
//
// Optional are all other references, which can name files the bundle does not
// produce: a path the configuration names directly, or the output of a job. Files that
// only the remote side of a change names, such as a library a job run installed on a
// cluster, are left out: plain deploy does not upload them either. Resources the plan
// deletes are skipped.
func planUploadReferences(plan *deployplan.Plan, uploadPath string, requireUnchanged bool, owners uploadOwners) (required, optional []string) {
	requiredNames := make(map[string]bool)
	optionalNames := make(map[string]bool)
	for resourceKey, entry := range plan.Plan {
		if entry == nil || entry.Action == deployplan.Delete {
			continue
		}
		var raw []byte
		fromRemote := false
		if entry.NewState != nil && len(entry.NewState.Value) > 0 {
			raw = entry.NewState.Value
		} else if entry.RemoteState != nil {
			b, err := json.Marshal(entry.RemoteState)
			if err != nil {
				continue
			}
			raw = b
			fromRemote = true
		} else {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		var undeclared map[string]bool
		if fromRemote {
			undeclared = remoteOnlyUploadNames(entry.Changes, uploadPath)
		}
		forEachField(v, "", func(key, s string) {
			// The wheel wrapper moves a task's wheels into a generated notebook, which
			// deploy --plan syncs as "bundle plan" wrote it.
			if strings.HasSuffix(key, "notebook_task.notebook_path") {
				for _, name := range owners.wrapperWheels[s] {
					if !fromRemote || requireUnchanged {
						requiredNames[name] = true
					} else {
						optionalNames[name] = true
					}
				}
			}
			for _, name := range uploadNamesIn(s, uploadPath) {
				ownLibrary := isUploadPathValue(s, uploadPath, name) && owners.isLibraryOf(resourceKey, key, name)
				switch {
				case undeclared[name]:
				case !fromRemote && (ownLibrary || owners.isArtifactOutput(name)):
					requiredNames[name] = true
				case fromRemote && requireUnchanged && ownLibrary:
					requiredNames[name] = true
				default:
					optionalNames[name] = true
				}
			}
		})
	}
	for name := range requiredNames {
		delete(optionalNames, name)
	}
	return slices.Sorted(maps.Keys(requiredNames)), slices.Sorted(maps.Keys(optionalNames))
}

// remoteOnlyUploadNames returns the base names under uploadPath that the remote value of
// a change names but its configured value does not. In the entry of a resource the plan
// leaves unchanged, these are values the backend has and the configuration does not
// declare, whatever the reason the plan records: "unmanaged" (cluster libraries a job
// run installed when the cluster declares none), "remote_addition" (the same with a
// cluster policy, when the cluster declares libraries of its own), or another reason.
func remoteOnlyUploadNames(changes deployplan.Changes, uploadPath string) map[string]bool {
	names := make(map[string]bool)
	for _, change := range changes {
		if change == nil || change.Remote == nil {
			continue
		}
		declared := make(map[string]bool)
		forEachField(jsonValue(change.New), "", func(_, s string) {
			for _, name := range uploadNamesIn(s, uploadPath) {
				declared[name] = true
			}
		})
		forEachField(jsonValue(change.Remote), "", func(_, s string) {
			for _, name := range uploadNamesIn(s, uploadPath) {
				if !declared[name] {
					names[name] = true
				}
			}
		})
	}
	return names
}

// uploadOwners describes the local files the bundle uploads:
//   - libraries: the base name patterns (paths or globs) of each resource's local
//     libraries, per resource ("resources.jobs.my_job") and field location (see
//     locationOf);
//   - artifactFiles: the base names of the files the artifacts produced, including the
//     patched copies of dynamic_version wheels left in the local cache;
//   - wrapperWheels: per remote path of a python_wheel_wrapper notebook, the base names
//     of the wheels in the upload directory that the local copy of the notebook installs.
type uploadOwners struct {
	libraries     map[string]map[string][]string
	artifactFiles map[string]bool
	wrapperWheels map[string][]string
}

func newUploadOwners(ctx context.Context, b *bundle.Bundle, uploadPath string) uploadOwners {
	owners := uploadOwners{
		libraries:     make(map[string]map[string][]string),
		artifactFiles: make(map[string]bool),
		wrapperWheels: make(map[string][]string),
	}
	if libs, err := collectLocalLibraries(b); err == nil {
		for _, source := range slices.Sorted(maps.Keys(libs)) {
			pattern := filepath.Base(source)
			for _, loc := range libs[source] {
				p := loc.configPath.AsSlice()
				if len(p) < 4 {
					continue
				}
				if k, _ := p[0].StringKey(); k != "resources" {
					continue
				}
				group, _ := p[1].StringKey()
				name, _ := p[2].StringKey()
				key := "resources." + group + "." + name
				if owners.libraries[key] == nil {
					owners.libraries[key] = make(map[string][]string)
				}
				field := configLocation(&b.Config, p[3:])
				owners.libraries[key][field] = append(owners.libraries[key][field], pattern)
			}
		}
	}

	cacheDir, _ := b.LocalStateDir(ctx)
	for _, artifactName := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		artifact := b.Config.Artifacts[artifactName]
		if artifact == nil {
			continue
		}
		for _, f := range artifact.Files {
			matches, _ := filepath.Glob(f.Source)
			for _, m := range matches {
				for _, form := range uploadNameForms(filepath.Base(m)) {
					owners.artifactFiles[form] = true
				}
			}
		}
		for _, m := range cachedPatchedWheels(cacheDir, artifactName) {
			for _, form := range uploadNameForms(filepath.Base(m)) {
				owners.artifactFiles[form] = true
			}
		}
	}

	// The wrapper writes its notebooks to the internal directory and points the task at
	// their synced paths (see trampoline.generateNotebookWrapper). File sync uploads them
	// only from under the sync root.
	if cacheDir != "" {
		internalDir := filepath.Join(cacheDir, bundle.InternalDirName)
		rel, err := filepath.Rel(b.SyncRootPath, internalDir)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			remoteDir := path.Join(b.Config.Workspace.FilePath, filepath.ToSlash(rel))
			entries, _ := os.ReadDir(internalDir)
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() || !strings.HasPrefix(name, "notebook_") || !strings.HasSuffix(name, ".py") {
					continue
				}
				content, err := os.ReadFile(filepath.Join(internalDir, name))
				if err != nil {
					continue
				}
				remote := path.Join(remoteDir, strings.TrimSuffix(name, ".py"))
				owners.wrapperWheels[remote] = pipInstallUploads(string(content), uploadPath)
			}
		}
	}
	return owners
}

// pipInstallUploads returns the upload names in the "%pip install" lines of a wrapper
// notebook. Its other lines, such as the task's parameters, are not the bundle's uploads.
func pipInstallUploads(content, uploadPath string) []string {
	var names []string
	for line := range strings.SplitSeq(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "%pip install") {
			names = append(names, uploadNamesIn(line, uploadPath)...)
		}
	}
	return names
}

// cachedPatchedWheels returns the patched wheels in the local cache of the named
// artifact (see patchwheel.CacheDir), for any distribution.
func cachedPatchedWheels(cacheDir, artifactName string) []string {
	if cacheDir == "" {
		return nil
	}
	parent := filepath.Dir(patchwheel.CacheDir(cacheDir, artifactName, ""))
	prefix := filepath.Base(patchwheel.CacheDir(cacheDir, artifactName, ""))
	dirs, _ := os.ReadDir(parent)
	var wheels []string
	for _, d := range dirs {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), prefix) {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(parent, d.Name()))
		for _, f := range files {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".whl") {
				wheels = append(wheels, filepath.Join(parent, d.Name(), f.Name()))
			}
		}
	}
	return wheels
}

func (o uploadOwners) isLibraryOf(resourceKey, location, name string) bool {
	return matchesUploadName(o.libraries[resourceKey][location], name)
}

// isArtifactOutput reports whether name is a file an artifact produced, or the patched
// copy of one ("pkg-1.0+<n>-..." for "pkg-1.0-...").
func (o uploadOwners) isArtifactOutput(name string) bool {
	for _, c := range uploadNameForms(name) {
		if o.artifactFiles[c] {
			return true
		}
	}
	return false
}

// List elements that carry one of these keys are identified by it rather than by their
// position, so that a location in the configuration and in a resource's state agree.
var listElementKeys = []string{"task_key", "environment_key"}

// configLocation returns the location of the configuration value at the last node of
// rel, a path inside a resource, in the form forEachField reports for a resource's
// state (see locationOf).
func configLocation(root *config.Root, rel []*structpath.PathNode) string {
	var parts []string
	for _, node := range rel {
		if k, ok := node.StringKey(); ok {
			parts = append(parts, k)
			continue
		}
		if id := configElementID(root, node); id != "" && len(parts) > 0 {
			parts[len(parts)-1] += "[" + id + "]"
		}
	}
	return strings.Join(parts, ".")
}

// configElementID returns the identifying key of the list element at path (see
// listElementKeys).
func configElementID(root *config.Root, path *structpath.PathNode) string {
	for _, k := range listElementKeys {
		v, err := structaccess.Get(root, structpath.NewDotString(path, k))
		if err != nil {
			continue
		}
		if s, ok := v.(string); ok && s != "" {
			return k + "=" + s
		}
	}
	return ""
}

// elementID returns the identifying key of a list element (see listElementKeys).
func elementID(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	for _, k := range listElementKeys {
		if s, ok := m[k].(string); ok && s != "" {
			return k + "=" + s
		}
	}
	return ""
}

// matchesUploadName reports whether name is a file one of the patterns matches, or the
// patched copy of one ("pkg-1.0+<n>-..." for "pkg-1.0-...").
func matchesUploadName(patterns []string, name string) bool {
	candidates := uploadNameForms(name)
	for _, pattern := range patterns {
		// A literal wheel name matches its patched copy, whose local version replaces
		// any the wheel had ("pkg-1.0+cpu-..." is patched to "pkg-1.0+<n>-...").
		if !strings.ContainsAny(pattern, "*?[") {
			if forms := uploadNameForms(pattern); len(forms) > 1 && slices.Contains(candidates, forms[1]) {
				return true
			}
		}
		for _, c := range candidates {
			if ok, _ := filepath.Match(pattern, c); ok {
				return true
			}
		}
	}
	return false
}

// uploadNameForms returns name and, for a wheel with a local version ("pkg-1.0+<n>-..."),
// its name without one ("pkg-1.0-...").
func uploadNameForms(name string) []string {
	forms := []string{name}
	if parts := strings.SplitN(name, "-", 3); len(parts) == 3 && strings.HasSuffix(name, ".whl") {
		if version, _, ok := strings.Cut(parts[1], "+"); ok {
			forms = append(forms, parts[0]+"-"+version+"-"+parts[2])
		}
	}
	return forms
}

// isUploadPathValue reports whether s is exactly the uploaded path of name, optionally
// followed by pip extras.
func isUploadPathValue(s, uploadPath, name string) bool {
	base, _ := patchwheel.SplitWheelExtras(s)
	return base == uploadPath+"/"+name
}

// uploadNamesIn returns the base names of the files directly under uploadPath that s
// mentions, without pip extras ("[train]", "[a,b]") or anything after the path.
func uploadNamesIn(s, uploadPath string) []string {
	prefix := uploadPath + "/"
	var names []string
	for {
		i := strings.Index(s, prefix)
		if i < 0 {
			return names
		}
		s = s[i+len(prefix):]
		name := s[:uploadNameEnd(s)]
		name, _ = patchwheel.SplitWheelExtras(name)
		if name != "" && !strings.Contains(name, "/") {
			names = append(names, name)
		}
	}
}

// uploadNameEnd returns the length of the path at the start of s: up to a separator,
// keeping a bracketed pip extras list such as "[a,b]" together.
func uploadNameEnd(s string) int {
	inBrackets := false
	for i, r := range s {
		switch {
		case r == '[':
			inBrackets = true
		case r == ']':
			inBrackets = false
		case !inBrackets && strings.ContainsRune(" \t\r\n\"'`,;()", r):
			return i
		}
	}
	return len(s)
}

// hasPatchedName reports whether one of names could be the patched name of the wheel
// file base, which keeps its distribution and version and appends a local version
// ("pkg-1.0-..." becomes "pkg-1.0+<n>-...").
func hasPatchedName(base string, names []string) bool {
	parts := strings.SplitN(base, "-", 3)
	if len(parts) < 3 {
		return false
	}
	// Patching replaces a local version the wheel already has.
	version, _, _ := strings.Cut(parts[1], "+")
	prefix := parts[0] + "-" + version + "+"
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// jsonValue converts v to the generic form encoding/json decodes into.
func jsonValue(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// forEachField calls fn for every string in v with its location: the map keys leading
// to it joined with dots, where a list element that carries a task_key or
// environment_key is marked with it ("tasks[task_key=main].libraries.whl") and other
// list indices are left out.
func forEachField(v any, path string, fn func(path, s string)) {
	switch v := v.(type) {
	case string:
		fn(path, v)
	case []any:
		for _, x := range v {
			p := path
			if id := elementID(x); id != "" {
				p += "[" + id + "]"
			}
			forEachField(x, p, fn)
		}
	case map[string]any:
		for k, x := range v {
			next := path + "." + k
			if path == "" {
				next = k
			}
			forEachField(x, next, fn)
		}
	}
}

// localUploadCandidates maps base names to the local files that could be uploaded:
// every file a library path or glob matches, the patched wheels in the local cache,
// every file an artifact's file glob matches, and the patched copy of each
// dynamic_version wheel whose patched name could be one of names. Unlike
// LocalLibraryPaths it keeps every version, so a plan made before a newer build
// still finds its files.
func localUploadCandidates(ctx context.Context, b *bundle.Bundle, names []string) map[string]string {
	var files []string
	libs, err := collectLocalLibraries(b)
	if err == nil {
		for _, source := range slices.Sorted(maps.Keys(libs)) {
			matches, _ := filepath.Glob(source)
			files = append(files, matches...)
		}
	}

	cacheDir, _ := b.LocalStateDir(ctx)
	for _, artifactName := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		// Patched wheels left by "bundle plan" are exactly what it planned to upload.
		files = append(files, cachedPatchedWheels(cacheDir, artifactName)...)
	}
	for _, artifactName := range slices.Sorted(maps.Keys(b.Config.Artifacts)) {
		artifact := b.Config.Artifacts[artifactName]
		if artifact == nil {
			continue
		}
		dynamic := cacheDir != "" && artifact.Type == "whl" && config.IsExplicitlyEnabled(artifact.DynamicVersion)
		for _, f := range artifact.Files {
			sources, _ := filepath.Glob(f.Source)
			files = append(files, sources...)
			if !dynamic {
				continue
			}
			for _, source := range sources {
				info, err := patchwheel.ParseWheelFilename(filepath.Base(source))
				if err != nil || !hasPatchedName(filepath.Base(source), names) {
					continue
				}
				dir := patchwheel.CacheDir(cacheDir, artifactName, info.Distribution)
				if os.MkdirAll(dir, 0o700) != nil {
					continue
				}
				if patchedPath, _, err := patchwheel.PatchWheel(source, dir); err == nil {
					files = append(files, patchedPath)
				}
			}
		}
	}

	candidates := make(map[string]string, len(files))
	for _, p := range files {
		name := filepath.Base(p)
		if _, ok := candidates[name]; ok {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			candidates[name] = p
		}
	}
	return candidates
}
