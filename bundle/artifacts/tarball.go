package artifacts

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/cli/libs/fileset"
	libsync "github.com/databricks/cli/libs/sync"
	"github.com/databricks/cli/libs/vfs"
	"github.com/klauspost/pgzip"
)

// tarballEpoch stamps every entry so the archive is reproducible: identical contents
// produce identical bytes regardless of file mtimes.
var tarballEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// pgzipBlockSize is the input chunk pgzip compresses per block. gzip's single-threaded
// compression dominates packaging time on a large tree, so we use klauspost/pgzip to
// spread it across cores. We keep the default compression level (matching the old
// single-threaded gzip, so tarball sizes don't change) and pin the block size: pgzip
// only parallelizes *across* blocks, so a fixed block size keeps the compressed byte
// stream identical regardless of how many cores the build host has — preserving the
// reproducibility contract above. This is pgzip's own default block size (1 MiB).
const pgzipBlockSize = 1 << 20

// newParallelGzip returns a parallel gzip writer with a deterministic block size. Callers
// must Close it to flush the trailer.
func newParallelGzip(w io.Writer) (*pgzip.Writer, error) {
	gzw := pgzip.NewWriter(w)
	if err := gzw.SetConcurrency(pgzipBlockSize, runtime.GOMAXPROCS(0)); err != nil {
		return nil, err
	}
	return gzw, nil
}

// buildTarballArtifact produces the gzipped tarball for a `type: tgz` artifact that
// DABs builds itself (no user `build` command). Archive entries are the packed files
// named relative to the artifact's `path`. With `git` set the tarball snapshots that
// ref; otherwise it packs the working tree scoped to `include`. The result is written
// to the artifact's single output file, which the normal artifact upload path uploads
// and references.
func buildTarballArtifact(ctx context.Context, b *bundle.Bundle, name string, a *config.Artifact) error {
	if len(a.Files) != 1 {
		return fmt.Errorf("artifact %q: a tgz artifact needs exactly one `files` entry naming the output path", name)
	}
	out := a.Files[0].Source // made absolute by artifacts.Prepare
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}

	// Write to a temp file and rename on success, so a failed build never leaves a
	// partial tarball at `out`.
	tmp, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(tmpName) // no-op once renamed into place
	}()

	if a.Git != nil {
		err = tarballFromGit(ctx, b, a, tmp)
	} else {
		err = tarballFromInclude(ctx, b, a, out, tmp)
	}
	if err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, out)
}

// codeRel returns the artifact's `path` as a slash-separated path relative to the sync
// root ("." when they are the same). include paths and archive entry names are relative
// to it.
func codeRel(b *bundle.Bundle, a *config.Artifact) (string, error) {
	rel, err := filepath.Rel(b.SyncRootPath, a.Path)
	if err != nil {
		return "", fmt.Errorf("artifact path %q: %w", a.Path, err)
	}
	return filepath.ToSlash(rel), nil
}

// tarballFromInclude packs the working tree under the artifact's `path`, optionally
// narrowed to `include` subpaths (relative to `path`). Entries are named relative to
// `path`. The bundle's sync walker is used so .gitignore is honored, but the
// bundle-wide sync.include/sync.exclude are deliberately NOT applied — they scope
// bundle file sync, not a code artifact. The output file `out`, the temp file `tmp`
// being written and temp files left by interrupted builds are never packed, even when
// they sit under `path`.
func tarballFromInclude(ctx context.Context, b *bundle.Bundle, a *config.Artifact, out string, tmp *os.File) error {
	relBase, err := codeRel(b, a)
	if err != nil {
		return err
	}
	opts, err := files.GetSyncOptions(ctx, b)
	if err != nil {
		return err
	}
	paths := []string{relBase}
	if len(a.Include) > 0 {
		paths = paths[:0]
		for _, inc := range a.Include {
			paths = append(paths, path.Join(relBase, filepath.ToSlash(inc)))
		}
	}
	// nil include/exclude: only .gitignore filters the walk, not the bundle sync globs.
	fl, err := libsync.NewFileList(ctx, opts.WorktreeRoot, opts.LocalRoot, paths, nil, nil)
	if err != nil {
		return err
	}
	list, err := fl.Files(ctx)
	if err != nil {
		return err
	}
	if relBase != "." {
		prefix := relBase + "/"
		list = slices.DeleteFunc(list, func(f fileset.File) bool {
			return !strings.HasPrefix(f.Relative, prefix)
		})
	}
	output, err := newTarballOutput(out, tmp)
	if err != nil {
		return err
	}
	kept := list[:0]
	for _, f := range list {
		skip, err := output.matches(filepath.Join(b.SyncRootPath, filepath.FromSlash(f.Relative)))
		if err != nil {
			return err
		}
		if !skip {
			kept = append(kept, f)
		}
	}
	list = kept
	if len(list) == 0 {
		return fmt.Errorf("artifact tgz: no files to pack under %q (empty, gitignored, or no `include` match)", a.Path)
	}
	// Sort so the archive byte stream doesn't depend on walk order.
	slices.SortFunc(list, func(x, y fileset.File) int {
		return strings.Compare(x.Relative, y.Relative)
	})

	gzw, err := newParallelGzip(tmp)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gzw)
	for _, file := range list {
		if err := addFileToTarball(tw, b.SyncRoot, relBase, file); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gzw.Close()
}

// tarballOutput identifies a tgz artifact's own files, which must not be packed into
// it: the output file (from an earlier build), the temp file being written and temp
// files left by interrupted builds. Packing them would nest every previous build in the
// archive, and copying the temp file while pgzip writes to it fails with
// "archive/tar: write too long".
type tarballOutput struct {
	dir   os.FileInfo   // the directory of the output file
	base  string        // the output file's name as configured
	files []os.FileInfo // the output file, if it exists, and the temp file
}

func newTarballOutput(out string, tmp *os.File) (*tarballOutput, error) {
	dir, err := os.Stat(filepath.Dir(out))
	if err != nil {
		return nil, err
	}
	tmpInfo, err := tmp.Stat()
	if err != nil {
		return nil, err
	}
	o := &tarballOutput{dir: dir, base: filepath.Base(out), files: []os.FileInfo{tmpInfo}}
	outInfo, err := os.Stat(out)
	if err == nil {
		o.files = append(o.files, outInfo)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return o, nil
}

// matches reports whether file is one of the artifact's own files. Files are compared
// by identity, not by spelling: the configured output path may differ from the walked
// one in case where the filesystem ignores it (default macOS and Windows). Only names
// that could be one of them are stat'ed.
func (o *tarballOutput) matches(file string) (bool, error) {
	name := filepath.Base(file)
	stale := isTempName(name, o.base)
	if !stale && !strings.EqualFold(name, o.base) && !strings.HasSuffix(name, ".tmp") {
		return false, nil
	}
	info, err := os.Stat(file)
	if err != nil {
		return false, err
	}
	for _, own := range o.files {
		if os.SameFile(info, own) {
			return true, nil
		}
	}
	if !stale {
		return false, nil
	}
	dir, err := os.Stat(filepath.Dir(file))
	if err != nil {
		return false, err
	}
	return os.SameFile(dir, o.dir), nil
}

// isTempName reports whether name is <base>.<digits>.tmp, the name os.CreateTemp
// gives the temp files for base (ignoring case, as the output path may be spelled
// differently), so a leftover from an interrupted build is recognized while a user file
// such as code.tgz.notes.tmp is still packed.
func isTempName(name, base string) bool {
	prefix := base + "."
	if len(name) <= len(prefix) || !strings.EqualFold(name[:len(prefix)], prefix) {
		return false
	}
	digits, ok := strings.CutSuffix(name[len(prefix):], ".tmp")
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}

// tarballFromGit snapshots a git ref via `git archive`, so the archive reflects the
// committed tree at that ref. Entries are named relative to `path`; `include`, when
// set, scopes the archived pathspecs. Commit wins over Branch.
func tarballFromGit(ctx context.Context, b *bundle.Bundle, a *config.Artifact, w io.Writer) error {
	ref := a.Git.Commit
	if ref == "" {
		ref = a.Git.Branch
	}
	if ref == "" {
		return errors.New("git artifact: specify git.commit or git.branch")
	}
	// Run from `path`: git archive then keeps only that directory, with entries and
	// include pathspecs relative to it, wherever it sits in the repository. Archiving a
	// commit (not a <ref>:<path> tree) also stamps entries with the commit time, which
	// keeps the tarball reproducible.
	// git archive run from a directory the ref doesn't have (uncommitted, or added
	// after an older ref) succeeds with an empty archive, so check that it exists.
	// Only once the ref resolves: otherwise git archive below reports git's own error
	// (unknown ref, not a git repository).
	if gitVerify(ctx, a.Path, ref+"^{commit}") && !gitVerify(ctx, a.Path, ref+":./") {
		return fmt.Errorf("git artifact: %s is not in the tree of %s; commit it or pick a ref that contains it", a.Path, ref)
	}
	// Ask git for an uncompressed tar and gzip it ourselves with pgzip: git's
	// --format=tar.gz gzip is single-threaded, whereas pgzip spreads it across cores.
	args := []string{"-C", a.Path, "archive", "--format=tar", ref}
	if len(a.Include) > 0 {
		args = append(args, "--")
		args = append(args, a.Include...)
	}
	gzw, err := newParallelGzip(w)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Stdout = gzw
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		gzw.Close()
		return fmt.Errorf("git archive %s in %s: %w: %s", ref, a.Path, err, stderr.String())
	}
	return gzw.Close()
}

// gitVerify reports whether rev resolves when git runs in dir.
func gitVerify(ctx context.Context, dir, rev string) bool {
	return exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--verify", "--quiet", rev).Run() == nil
}

// addFileToTarball writes f (a sync-root-relative file) to the archive under a name
// relative to relBase, so entries are relative to the artifact's `path`.
func addFileToTarball(tw *tar.Writer, root vfs.Path, relBase string, f fileset.File) error {
	name := f.Relative
	if relBase != "." {
		trimmed, ok := strings.CutPrefix(name, relBase+"/")
		if !ok {
			// Outside the code root; the walk is scoped to it, so this shouldn't
			// happen, but skip defensively rather than mis-place a file.
			return nil
		}
		name = trimmed
	}

	rc, err := root.Open(f.Relative)
	if err != nil {
		return fmt.Errorf("open %s: %w", f.Relative, err)
	}
	defer rc.Close()

	info, err := rc.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", f.Relative, err)
	}
	// Only regular files; the walker never yields directories and symlinks are out
	// of scope for a code snapshot.
	if !info.Mode().IsRegular() {
		return nil
	}

	// Preserve the owner execute bit; normalize the rest.
	mode := int64(0o644)
	if info.Mode().Perm()&0o100 != 0 {
		mode = 0o755
	}
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Size:     info.Size(),
		Mode:     mode,
		ModTime:  tarballEpoch,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("tar header for %s: %w", name, err)
	}
	if _, err := io.Copy(tw, rc); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}
