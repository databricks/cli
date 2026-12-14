package packaging

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/artifacts"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/vfs"
)

// packageCacheTarget is the local cache scope used when no target is selected.
// Package build keeps every target in the archive, so it does not select one,
// but artifact build and the sync file list still store state under
// .databricks/bundle/<target> and panic when the target is empty.
const packageCacheTarget = "package"

// Options configures package build.
type Options struct {
	// Version overrides bundle.version when set.
	Version string

	// Output is the archive path. Empty writes <name>-<version>.dab in the
	// working directory.
	Output string

	Fetcher Fetcher
}

// Build writes a .dab archive of the bundle: the files deploy would sync,
// built artifacts, and PyPI and Maven dependencies downloaded into vendor/.
// It does not contact a workspace. The archive deploys to any target whose
// dependencies were declared in the config, including target overrides.
func Build(ctx context.Context, b *bundle.Bundle, opts Options) (string, error) {
	name := b.Config.Bundle.Name
	if name == "" {
		return "", errors.New("bundle package build requires bundle.name")
	}
	version := opts.Version
	if version == "" {
		version = b.Config.Bundle.Version
	}
	if version == "" {
		return "", errors.New("bundle package build requires a version. Set bundle.version in databricks.yml or pass --version")
	}
	archive, err := archiveName(name, version)
	if err != nil {
		return "", err
	}
	outPath, err := outputPath(opts.Output, archive)
	if err != nil {
		return "", err
	}

	if err := prepareSync(ctx, b); err != nil {
		return "", err
	}
	if logdiag.HasError(ctx) {
		return "", nil
	}
	if b.SyncRootPath != b.BundleRootPath {
		return "", errors.New("bundle package build requires the sync root to be the bundle root (sync.paths reaches outside it)")
	}
	if b.Config.Bundle.Target == "" {
		if err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
			return dyn.Set(v, "bundle.target", dyn.V(packageCacheTarget))
		}); err != nil {
			return "", err
		}
	}

	// Build artifacts before listing files so wheels and jars the build command
	// writes, including ones gitignore hides, are in the archive.
	bundle.ApplySeqContext(ctx, b, artifacts.Prepare(), artifacts.Build())
	if logdiag.HasError(ctx) {
		return "", nil
	}

	files, err := filesToPack(ctx, b, outPath)
	if err != nil {
		return "", err
	}

	stage, err := os.MkdirTemp("", "dab-package-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	manifest, err := vendor(ctx, b, opts.Fetcher, stage, files)
	if err != nil {
		return "", err
	}
	manifest.Name = name
	manifest.Version = version
	if err := writeManifest(stage, manifest); err != nil {
		return "", err
	}
	files[manifestRel] = filepath.Join(stage, filepath.FromSlash(manifestRel))

	if err := writeZip(outPath, files); err != nil {
		return "", err
	}
	return outPath, nil
}

func archiveName(name, version string) (string, error) {
	if err := safeComponent("bundle.name", name); err != nil {
		return "", err
	}
	if err := safeComponent("bundle.version", version); err != nil {
		return "", err
	}
	return name + "-" + version + ".dab", nil
}

func safeComponent(what, s string) error {
	if s == "" || s == "." || s == ".." || strings.Contains(s, "..") || strings.ContainsAny(s, `/\`) {
		return fmt.Errorf("%s %q cannot be used in a package filename", what, s)
	}
	return nil
}

func outputPath(output, archive string) (string, error) {
	if output != "" {
		return output, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(cwd, archive), nil
}

func prepareSync(ctx context.Context, b *bundle.Bundle) error {
	info, err := git.FetchRepositoryInfo(ctx, b.BundleRootPath, nil)
	if err != nil {
		return err
	}
	if info.WorktreeRoot == "" {
		b.WorktreeRoot = b.BundleRoot
	} else {
		b.WorktreeRoot = vfs.MustNew(info.WorktreeRoot)
	}
	bundle.ApplySeqContext(ctx, b,
		mutator.RewriteSyncPaths(),
		mutator.SyncDefaultPath(),
		mutator.SyncInferRoot(),
	)
	if logdiag.HasError(ctx) {
		return nil
	}
	if b.SyncRootPath == "" {
		b.SyncRoot = b.BundleRoot
		b.SyncRootPath = b.BundleRootPath
	}
	return nil
}

func filesToPack(ctx context.Context, b *bundle.Bundle, outPath string) (map[string]string, error) {
	listed, err := b.GetSyncFiles(ctx)
	if err != nil {
		return nil, err
	}
	outAbs, err := filepath.Abs(outPath)
	if err != nil {
		return nil, err
	}
	files := make(map[string]string)
	for _, f := range listed {
		rel := filepath.ToSlash(f.Relative)
		if skipPackPath(rel) {
			continue
		}
		abs := filepath.Join(b.BundleRootPath, filepath.FromSlash(rel))
		if sameFile(abs, outAbs) {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			continue
		}
		files[rel] = abs
	}
	if err := addArtifactFiles(b, files); err != nil {
		return nil, err
	}
	return files, nil
}

func skipPackPath(rel string) bool {
	return rel == ".databricks" || strings.HasPrefix(rel, ".databricks/") ||
		rel == ".git" || strings.HasPrefix(rel, ".git/") ||
		rel == ".dab" || strings.HasPrefix(rel, ".dab/")
}

func addArtifactFiles(b *bundle.Bundle, files map[string]string) error {
	names := slices.Sorted(slices.Values(artifactNames(b)))
	for _, name := range names {
		artifact := b.Config.Artifacts[name]
		if artifact == nil {
			continue
		}
		for _, f := range artifact.Files {
			paths, err := expandSource(f.Source)
			if err != nil {
				return fmt.Errorf("artifact %s: %w", name, err)
			}
			for _, abs := range paths {
				rel, err := filepath.Rel(b.BundleRootPath, abs)
				if err != nil {
					return err
				}
				if !filepath.IsLocal(rel) {
					return fmt.Errorf("artifact %s output %s is outside the bundle root", name, abs)
				}
				files[filepath.ToSlash(rel)] = abs
			}
		}
	}
	return nil
}

func artifactNames(b *bundle.Bundle) []string {
	names := make([]string, 0, len(b.Config.Artifacts))
	for name := range b.Config.Artifacts {
		names = append(names, name)
	}
	return names
}

func expandSource(source string) ([]string, error) {
	if strings.ContainsAny(source, "*?[") {
		matches, err := filepath.Glob(source)
		if err != nil {
			return nil, err
		}
		return matches, nil
	}
	if _, err := os.Stat(source); err != nil {
		return nil, err
	}
	return []string{source}, nil
}

func vendor(ctx context.Context, b *bundle.Bundle, fetcher Fetcher, stage string, files map[string]string) (Manifest, error) {
	deps, err := collectDependencies(b.BundleRootPath, b.Config.Value())
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	for _, dep := range deps {
		switch dep.kind {
		case "pypi":
			cmdio.LogProgress(ctx, fmt.Sprintf("Downloading %s...", dep.key))
			got, err := placePyPI(ctx, fetcher, dep.key, dep.repo, stage, files)
			if err != nil {
				return Manifest{}, err
			}
			manifest.PyPI = append(manifest.PyPI, Resolved{Key: dep.key, Repo: dep.repo, Files: got})
		case "maven":
			cmdio.LogProgress(ctx, fmt.Sprintf("Downloading %s...", dep.key))
			got, err := placeMaven(ctx, fetcher, dep, stage, files)
			if err != nil {
				return Manifest{}, err
			}
			manifest.Maven = append(manifest.Maven, Resolved{
				Key:        dep.key,
				Repo:       dep.repo,
				Exclusions: dep.exclusions,
				Files:      got,
			})
		case "requirements":
			var all []string
			for _, line := range dep.lines {
				cmdio.LogProgress(ctx, fmt.Sprintf("Downloading %s...", line))
				got, err := placePyPI(ctx, fetcher, line, "", stage, files)
				if err != nil {
					return Manifest{}, fmt.Errorf("requirements file %s: %w", dep.path, err)
				}
				all = append(all, got...)
			}
			slices.Sort(all)
			all = slices.Compact(all)
			manifest.Requirements = append(manifest.Requirements, Resolved{Key: dep.key, Path: dep.path, Files: all})
		default:
			return Manifest{}, fmt.Errorf("internal error: unknown dependency kind %q", dep.kind)
		}
	}
	return manifest, nil
}

func placePyPI(ctx context.Context, fetcher Fetcher, requirement, repo, stage string, files map[string]string) ([]string, error) {
	// A fresh directory per requirement so a wheel already downloaded for
	// another requirement is still listed for this one.
	dest, err := os.MkdirTemp(stage, "pypi-")
	if err != nil {
		return nil, err
	}
	got, err := fetcher.pypi(ctx, requirement, repo, dest)
	if err != nil {
		return nil, err
	}
	return place(got, "vendor/pypi", files)
}

func placeMaven(ctx context.Context, fetcher Fetcher, dep dependency, stage string, files map[string]string) ([]string, error) {
	dest, err := os.MkdirTemp(stage, "maven-")
	if err != nil {
		return nil, err
	}
	got, err := fetcher.maven(ctx, dep.key, dep.repo, dep.exclusions, dest)
	if err != nil {
		return nil, err
	}
	return place(got, "vendor/maven", files)
}

// place copies downloaded files into the archive under dir. The same file
// from two dependencies is stored once. Two different files with the same
// name are an error: upload keys libraries by basename.
func place(sources []string, dir string, files map[string]string) ([]string, error) {
	var rels []string
	for _, src := range sources {
		base := filepath.Base(src)
		rel := dir + "/" + base
		if prev, ok := files[rel]; ok {
			same, err := sameContent(prev, src)
			if err != nil {
				return nil, err
			}
			if !same {
				return nil, fmt.Errorf("two dependencies produced different files named %s", base)
			}
		} else {
			files[rel] = src
		}
		rels = append(rels, rel)
	}
	slices.Sort(rels)
	return slices.Compact(rels), nil
}

func sameContent(a, b string) (bool, error) {
	if a == b {
		return true, nil
	}
	ab, err := os.ReadFile(a)
	if err != nil {
		return false, err
	}
	bb, err := os.ReadFile(b)
	if err != nil {
		return false, err
	}
	if len(ab) != len(bb) {
		return false, nil
	}
	for i := range ab {
		if ab[i] != bb[i] {
			return false, nil
		}
	}
	return true, nil
}

func sameFile(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	return errA == nil && errB == nil && aa == bb
}

func writeZip(outPath string, files map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".dab-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	zw := zip.NewWriter(tmp)
	names := slices.Sorted(slices.Values(mapKeys(files)))
	for _, name := range names {
		if err := addZipFile(zw, name, files[name]); err != nil {
			zw.Close()
			tmp.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, outPath)
}

func mapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func addZipFile(zw *zip.Writer, name, src string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = name
	hdr.Method = zip.Deflate
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}
