package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/libs/skills"
	"golang.org/x/mod/module"
	"golang.org/x/sync/errgroup"
)

// fillSnapshot replaces dir with the files of the skills release ref, or of the
// latest release when ref is empty, and returns the release it bundled. The
// manifest paths are checked with skills.CheckManifest before anything is
// written. Any failed download or check leaves dir as it was, so a release
// build cannot ship a partial snapshot. A non-empty token authenticates the latest-release lookup.
func fillSnapshot(ctx context.Context, dir, ref, token string) (string, error) {
	if ref == "" {
		var err error
		ref, err = skills.FetchLatestSkillsReleaseRefWithToken(ctx, token)
		if err != nil {
			return "", err
		}
	}
	base := skills.GetSkillsBaseURL(ctx) + "/" + ref

	raw, err := get(ctx, skills.FetchStageManifest, base+"/manifest.json", true)
	if err != nil {
		return "", fmt.Errorf("fetch skills manifest at %s: %w", ref, err)
	}
	var m skills.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", fmt.Errorf("parse skills manifest at %s: %w", ref, err)
	}
	skills.NormalizeManifest(&m)
	if err := skills.CheckManifest(&m); err != nil {
		return "", err
	}
	files := releaseFiles(&m)

	stage, err := os.MkdirTemp(filepath.Dir(dir), "."+filepath.Base(dir)+"-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), raw, 0o644); err != nil {
		return "", err
	}
	// The manifest's version is a schema version, so the tag names the release.
	if err := os.WriteFile(filepath.Join(stage, skills.BundledReleaseFile), []byte(skills.ReleaseVersion(ref)+"\n"), 0o644); err != nil {
		return "", err
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(skills.FetchConcurrency)
	for _, rel := range files {
		g.Go(func() error { return fetchTo(gctx, base, stage, rel) })
	}
	if err := g.Wait(); err != nil {
		return "", err
	}

	// The readback below uses os.DirFS, which sees files go:embed would drop.
	if err := checkEmbeddable(stage); err != nil {
		return "", err
	}

	// Read the staged manifest and rules the way the bundled source does at run time.
	catalog, err := skills.NewFSSource(os.DirFS(stage), skills.BundledLabel).Catalog(ctx)
	if err != nil {
		return "", err
	}
	// The bundled source rejects a snapshot without skills, so the binary could not use it.
	if len(catalog.Skills) == 0 {
		return "", fmt.Errorf("skills release %s lists no skills", ref)
	}
	// MkdirTemp creates the folder 0700; the snapshot is a source folder.
	if err := os.Chmod(stage, 0o755); err != nil {
		return "", err
	}
	// Move the old snapshot aside so a failed rename can put it back.
	old := stage + ".old"
	if err := os.Rename(dir, old); err != nil {
		return "", err
	}
	if err := os.Rename(stage, dir); err != nil {
		if restoreErr := os.Rename(old, dir); restoreErr != nil {
			return "", errors.Join(err, restoreErr)
		}
		return "", err
	}
	if err := os.RemoveAll(old); err != nil {
		return "", fmt.Errorf("snapshot filled with release %s, but removing the old snapshot failed: %w", ref, err)
	}
	return ref, nil
}

// checkEmbeddable fails when go:embed would leave out part of the staged tree.
// The compiler silently skips a directory that holds a go.mod and any name that
// is not a valid module file path or is a version-control folder, so the binary
// would list files in its catalog that it does not contain. Any entry named
// go.mod is refused, file or directory, which is stricter than go:embed needs
// (it only stats dir/go.mod) but keeps the check simple. The rules come from
// resolveEmbed and isBadEmbedName in cmd/go/internal/load/pkg.go.
func checkEmbeddable(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		name := d.Name()
		switch name {
		case "", ".git", ".hg", ".svn", ".bzr":
			return fmt.Errorf("skills release file %q cannot be embedded: %q is not allowed in a path", rel, name)
		}
		if err := module.CheckFilePath(rel); err != nil {
			return fmt.Errorf("skills release file %q cannot be embedded: %w", rel, err)
		}
		if name == "go.mod" {
			return fmt.Errorf("skills release file %q cannot be embedded: an entry named go.mod is not allowed", rel)
		}
		return nil
	})
}

// releaseFiles lists the files a snapshot needs, relative to the release root:
// the catalog rules and every skill file. The embed uses all:, so files whose
// names start with "." or "_" are bundled like any other.
func releaseFiles(m *skills.Manifest) []string {
	var files []string
	if m.CatalogRules != "" {
		files = append(files, m.CatalogRules)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Skills)) {
		meta := m.Skills[name]
		for _, file := range meta.Files {
			files = append(files, path.Join(meta.RepoDir, name, file))
		}
	}
	return files
}

// fetchTo downloads the release file rel into the staging folder.
func fetchTo(ctx context.Context, base, stage, rel string) error {
	data, err := get(ctx, skills.FetchStageFile, base+"/"+skills.EscapeFilePath(rel), false)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", rel, err)
	}
	dest := filepath.Join(stage, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// get returns the body of a GET that must answer 200. A capped read fails when
// the body is larger than skills.MaxFetchBodySize, as the release source does
// for the manifest.
func get(ctx context.Context, stage, rawURL string, capped bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := skills.HTTPClient().Do(req)
	if err != nil {
		return nil, &skills.FetchError{Stage: stage, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, skills.NewHTTPFetchError(stage, resp, fmt.Errorf("HTTP %d for %s", resp.StatusCode, rawURL))
	}
	var body io.Reader = resp.Body
	if capped {
		body = io.LimitReader(resp.Body, skills.MaxFetchBodySize+1)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, &skills.FetchError{Stage: stage, StatusCode: resp.StatusCode, Err: err}
	}
	if capped && len(data) > skills.MaxFetchBodySize {
		return nil, skills.ErrManifestTooLarge
	}
	return data, nil
}
