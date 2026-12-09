package aircmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/databricks/cli/libs/env"
)

const (
	cookbookRepoURL    = "https://github.com/databricks-solutions/ai-runtime-cookbook"
	cookbookTarballURL = "https://codeload.github.com/databricks-solutions/ai-runtime-cookbook/tar.gz/refs/heads/main"
	// cookbookTarballURLEnv points the download at a test server, or at a local
	// tarball when its value is not an http(s) URL, so acceptance tests need no
	// server on any platform.
	cookbookTarballURLEnv = "DATABRICKS_AIR_COOKBOOK_TARBALL_URL"
	// The cookbook is kept in memory while init runs; the cap is far above its
	// size, so a wrong or hostile response is not read whole.
	maxCookbookArchiveBytes = 100 << 20
	cookbookDownloadTimeout = 2 * time.Minute
	recipeWorkloadFile      = "workload.yaml"
)

// downloadCookbook returns the gzipped tarball of the cookbook's main branch.
func downloadCookbook(ctx context.Context) ([]byte, error) {
	url := env.Get(ctx, cookbookTarballURLEnv)
	if url == "" {
		url = cookbookTarballURL
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		f, err := os.Open(url)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readCookbookBody(f)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: cookbookDownloadTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return readCookbookBody(resp.Body)
}

func readCookbookBody(r io.Reader) ([]byte, error) {
	// One byte past the cap tells an oversized body apart from one that fits.
	data, err := io.ReadAll(io.LimitReader(r, maxCookbookArchiveBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCookbookArchiveBytes {
		return nil, fmt.Errorf("the archive is larger than %d MiB", maxCookbookArchiveBytes>>20)
	}
	return data, nil
}

// cookbookEntry is a tar entry with its path inside the cookbook, as stored in
// the archive below the top-level directory GitHub adds.
type cookbookEntry struct {
	path     string
	typeflag byte
	mode     int64
}

// cookbookArchive indexes the tarball's entries without their contents, which
// are read again only for the chosen recipe.
type cookbookArchive struct {
	data    []byte
	entries []cookbookEntry
}

func readCookbookArchive(data []byte) (*cookbookArchive, error) {
	archive := &cookbookArchive{data: data}
	err := walkCookbookArchive(data, func(entry cookbookEntry, _ io.Reader) error {
		archive.entries = append(archive.entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return archive, nil
}

// walkCookbookArchive calls fn for each entry of the gzipped tarball in data,
// with the entry's path relative to the archive's top-level directory.
func walkCookbookArchive(data []byte, fn func(entry cookbookEntry, content io.Reader) error) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		// GitHub records the commit in a global header, which names no file.
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		// GitHub puts every file below one <repo>-<ref>/ directory.
		_, rel, ok := strings.Cut(strings.TrimSuffix(hdr.Name, "/"), "/")
		if !ok || rel == "" {
			continue
		}
		if err := fn(cookbookEntry{path: rel, typeflag: hdr.Typeflag, mode: hdr.Mode}, tr); err != nil {
			return err
		}
	}
}

// resolve returns the cookbook-relative directory of recipe. A bare name
// matches a recipe directory of that name at any depth; a path matches only
// that directory.
func (a *cookbookArchive) resolve(recipe string) (string, error) {
	if strings.Contains(recipe, "/") {
		if !a.hasPath(recipe) {
			return "", fmt.Errorf("recipe %q was not found in the AI Runtime Cookbook", recipe)
		}
		return recipe, nil
	}

	var matches []string
	for _, e := range a.entries {
		// The path is split as stored, not cleaned, so check sees the same
		// entries below the match that extract would write.
		dir, ok := strings.CutSuffix(e.path, "/"+recipeWorkloadFile)
		if !ok || e.typeflag != tar.TypeReg {
			continue
		}
		if dir[strings.LastIndex(dir, "/")+1:] == recipe {
			matches = append(matches, dir)
		}
	}
	slices.Sort(matches)
	matches = slices.Compact(matches)
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("recipe %q was not found in the AI Runtime Cookbook", recipe)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("recipe %q is ambiguous: %s; use a cookbook-relative path", recipe, strings.Join(matches, ", "))
	}
}

// hasPath reports whether the archive has an entry at p or below it. An entry
// at p that is not a directory is left for check to reject.
func (a *cookbookArchive) hasPath(p string) bool {
	for _, e := range a.entries {
		if isInRecipe(e.path, p) {
			return true
		}
	}
	return false
}

// check rejects a recipe that holds anything but plain files and directories at
// paths inside it, or that has no workload.yaml to run.
func (a *cookbookArchive) check(recipe, dir string) error {
	hasWorkload := false
	for _, e := range a.entries {
		if !isInRecipe(e.path, dir) {
			continue
		}
		if !isSafeCookbookPath(e.path) || (e.typeflag != tar.TypeReg && e.typeflag != tar.TypeDir) {
			return fmt.Errorf("recipe %q contains unsupported links or special files", recipe)
		}
		if e.path == dir+"/"+recipeWorkloadFile && e.typeflag == tar.TypeReg {
			hasWorkload = true
		}
	}
	if !hasWorkload {
		return fmt.Errorf("recipe %q does not contain a %s", recipe, recipeWorkloadFile)
	}
	return nil
}

// isInRecipe compares the path as stored, so an entry such as dir/../x counts as
// inside dir and is rejected rather than written elsewhere.
func isInRecipe(entryPath, dir string) bool {
	return entryPath == dir || strings.HasPrefix(entryPath, dir+"/")
}

// isSafeCookbookPath reports whether p is a relative, slash-separated path that
// names a location inside the cookbook on every platform.
func isSafeCookbookPath(p string) bool {
	if p == "" || strings.ContainsRune(p, '\\') || strings.ContainsFunc(p, unicode.IsControl) {
		return false
	}
	if path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return false
	}
	for segment := range strings.SplitSeq(p, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func checkRecipeDestination(destRoot, dir string) error {
	_, err := os.Lstat(filepath.Join(destRoot, filepath.FromSlash(dir)))
	if err == nil {
		return fmt.Errorf("recipe destination already exists: %s", dir)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// pendingRecipe is a resolved and checked recipe, written once the skill
// install succeeded.
type pendingRecipe struct {
	archive *cookbookArchive
	name    string
	dir     string
	// support holds the paths outside dir that the recipe's code_source
	// packages; unchanged holds those of them that destRoot already has.
	support   map[string]bool
	unchanged map[string]bool
	destRoot  string
	// created lists the files and outermost directories this command made, in
	// order, so a failed write can remove them.
	created []string
}

// write writes the recipe's files under destRoot. On failure it removes what it
// created, so a retry does not stop at an existing destination.
func (r *pendingRecipe) write() error {
	err := r.extract()
	if err != nil {
		for _, p := range slices.Backward(r.created) {
			_ = os.RemoveAll(p)
		}
		return fmt.Errorf("failed to write recipe %q: %w", r.name, err)
	}
	return nil
}

func (r *pendingRecipe) extract() error {
	if err := r.mkdirAll(r.dir); err != nil {
		return err
	}
	return walkCookbookArchive(r.archive.data, func(entry cookbookEntry, content io.Reader) error {
		if !isInRecipe(entry.path, r.dir) && (!r.support[entry.path] || r.unchanged[entry.path]) {
			return nil
		}
		if entry.typeflag == tar.TypeDir {
			return r.mkdirAll(entry.path)
		}
		if err := r.mkdirAll(path.Dir(entry.path)); err != nil {
			return err
		}
		// Only the executable bit is kept; Windows ignores it.
		perm := os.FileMode(0o644)
		if entry.mode&0o111 != 0 {
			perm = 0o755
		}
		dest := filepath.Join(r.destRoot, filepath.FromSlash(entry.path))
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		r.created = append(r.created, dest)
		_, err = io.Copy(f, content)
		return errors.Join(err, f.Close())
	})
}

// mkdirAll creates the slash-separated dir below destRoot and records the
// outermost directory it had to create.
func (r *pendingRecipe) mkdirAll(dir string) error {
	if dir == "." {
		return nil
	}
	if created := firstMissingDir(r.destRoot, dir); created != "" {
		r.created = append(r.created, created)
	}
	return os.MkdirAll(filepath.Join(r.destRoot, filepath.FromSlash(dir)), 0o755)
}

// firstMissingDir returns the outermost directory of dir below destRoot that
// does not exist yet, or "" when they all exist.
func firstMissingDir(destRoot, dir string) string {
	current := destRoot
	for segment := range strings.SplitSeq(dir, "/") {
		current = filepath.Join(current, segment)
		if _, err := os.Lstat(current); errors.Is(err, fs.ErrNotExist) {
			return current
		}
	}
	return ""
}
