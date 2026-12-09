package aircmd

import (
	"archive/tar"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

// maxRecipeWorkloadBytes caps the workload.yaml read from the archive; a larger
// file is not parsed, and the recipe is copied on its own.
const maxRecipeWorkloadBytes = 1 << 20

// recipeSupportPaths returns the archive paths outside the recipe directory that
// the recipe's code_source packages: a root_path above the recipe, such as "..",
// and the include_paths below it. `air run` of the downloaded recipe needs them
// next to it. A workload.yaml that does not parse or validate, or whose root_path
// cannot be mapped into the cookbook (environment variables, ~ or an absolute
// path), adds nothing, and the recipe directory is copied on its own.
func (a *cookbookArchive) recipeSupportPaths(recipe, dir string) (map[string]bool, error) {
	content, err := a.readFile(dir + "/" + recipeWorkloadFile)
	if err != nil {
		return nil, err
	}
	if len(content) > maxRecipeWorkloadBytes {
		return nil, nil
	}
	snapshot := recipeSnapshotSource(content)
	if snapshot == nil {
		return nil, nil
	}

	rootPath := snapshot.RootPath
	if strings.ContainsAny(rootPath, `$\`) || strings.HasPrefix(rootPath, "~") || path.IsAbs(rootPath) || filepath.IsAbs(rootPath) {
		return nil, nil
	}
	// As in resolveRootPath, "project_root/" means the workload.yaml directory.
	rootPath = strings.TrimPrefix(rootPath, "project_root/")
	root := path.Join(dir, rootPath)
	if root == ".." || strings.HasPrefix(root, "../") {
		return nil, fmt.Errorf("recipe %q uses a code_source root_path outside the AI Runtime Cookbook", recipe)
	}
	if isInRecipe(root, dir) {
		return nil, nil
	}

	selected := []string{root}
	if snapshot.IncludePaths != nil {
		selected = nil
		for _, p := range snapshot.IncludePaths {
			// git evaluates a pattern, which a prefix match cannot, so a pattern
			// selects the whole root.
			if isPathspecPattern(p) {
				selected = []string{root}
				break
			}
			selected = append(selected, path.Join(root, strings.TrimSpace(p)))
		}
	}

	support := map[string]bool{}
	for _, e := range a.entries {
		if isInRecipe(e.path, dir) || !isSelected(e.path, selected) {
			continue
		}
		if !isSafeCookbookPath(e.path) || (e.typeflag != tar.TypeReg && e.typeflag != tar.TypeDir) {
			return nil, fmt.Errorf("recipe %q contains unsupported links or special files", recipe)
		}
		support[e.path] = true
	}
	return support, nil
}

// recipeSnapshotSource returns the code_source of a workload.yaml, or nil when
// it has none or it does not parse or validate; `air run` reports those itself.
func recipeSnapshotSource(content []byte) *snapshotSourceConfig {
	var workload struct {
		CodeSource *codeSourceConfig `yaml:"code_source"`
	}
	if err := yaml.Unmarshal(content, &workload); err != nil || workload.CodeSource == nil {
		return nil
	}
	// validate rejects include_paths that are absolute or contain "..", and
	// moves a legacy nested snapshot block into Snapshot.
	if err := workload.CodeSource.validate(); err != nil {
		return nil
	}
	return workload.CodeSource.Snapshot
}

// isSelected compares the path as stored, as isInRecipe does, so an entry such
// as root/../x is selected and rejected rather than skipped. A selected "." is
// the cookbook's top directory and selects every entry.
func isSelected(entryPath string, selected []string) bool {
	for _, s := range selected {
		if s == "." || isInRecipe(entryPath, s) {
			return true
		}
	}
	return false
}

// readFile returns the content of the regular file at p in the archive, read
// up to one byte past maxRecipeWorkloadBytes, so a caller can tell a larger
// file apart.
func (a *cookbookArchive) readFile(p string) ([]byte, error) {
	var content []byte
	err := walkCookbookArchive(a.data, func(entry cookbookEntry, r io.Reader) error {
		if entry.path != p || entry.typeflag != tar.TypeReg {
			return nil
		}
		var err error
		content, err = io.ReadAll(io.LimitReader(r, maxRecipeWorkloadBytes+1))
		return err
	})
	return content, err
}

// checkSupportDestinations checks the support paths against what root already
// holds, so another recipe of the same group can share them. It returns the
// files that already exist with the archive's content, which are not written
// again. A file that exists with other content, or an existing entry of
// another kind, is an error.
func checkSupportDestinations(root *os.Root, recipe string, archive *cookbookArchive, support map[string]bool) (map[string]bool, error) {
	unchanged := map[string]bool{}
	if len(support) == 0 {
		return unchanged, nil
	}
	err := walkCookbookArchive(archive.data, func(entry cookbookEntry, content io.Reader) error {
		if !support[entry.path] {
			return nil
		}
		if err := checkDestinationParents(root, recipe, entry.path); err != nil {
			return err
		}
		info, err := root.Lstat(filepath.FromSlash(entry.path))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return recipeWriteError(recipe, err)
		}
		exists := fmt.Errorf("recipe destination already exists: %s", entry.path)
		if entry.typeflag == tar.TypeDir {
			if !info.IsDir() {
				return exists
			}
			return nil
		}
		if !info.Mode().IsRegular() || info.Size() != entry.size {
			return exists
		}
		same, err := sameFileContent(root, entry.path, content)
		if err != nil {
			return recipeWriteError(recipe, err)
		}
		if !same {
			return exists
		}
		unchanged[entry.path] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return unchanged, nil
}

// sameFileContent reports whether the file at p below root holds exactly what
// want reads, without loading either into memory.
func sameFileContent(root *os.Root, p string, want io.Reader) (bool, error) {
	f, err := root.Open(filepath.FromSlash(p))
	if err != nil {
		return false, err
	}
	defer f.Close()
	have := bufio.NewReader(f)
	wantBuf := make([]byte, 32<<10)
	haveBuf := make([]byte, len(wantBuf))
	for {
		n, wantErr := io.ReadFull(want, wantBuf)
		if wantErr != nil && !errors.Is(wantErr, io.EOF) && !errors.Is(wantErr, io.ErrUnexpectedEOF) {
			return false, wantErr
		}
		m, haveErr := io.ReadFull(have, haveBuf[:n])
		if haveErr != nil && !errors.Is(haveErr, io.EOF) && !errors.Is(haveErr, io.ErrUnexpectedEOF) {
			return false, haveErr
		}
		if m != n || !bytes.Equal(wantBuf[:n], haveBuf[:m]) {
			return false, nil
		}
		if wantErr != nil {
			// want is done; the file must end here too.
			_, err := have.ReadByte()
			return errors.Is(err, io.EOF), nil
		}
	}
}
