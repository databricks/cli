package packaging

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Extract unpacks a .dab archive into dest. Names that escape dest are rejected.
func Extract(src, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return fmt.Errorf("opening package %s: %w", src, err)
	}
	defer r.Close()

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	for _, f := range r.File {
		if err := extractFile(f, dest); err != nil {
			return err
		}
	}
	return nil
}

func extractFile(f *zip.File, dest string) error {
	// A backslash is a separator on Windows and a legal character elsewhere.
	// Reject it on the raw name so the check does not depend on the OS.
	if strings.Contains(f.Name, `\`) || path.IsAbs(f.Name) {
		return fmt.Errorf("package entry %q escapes the archive", f.Name)
	}
	name := path.Clean(filepath.ToSlash(f.Name))
	if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("package entry %q escapes the archive", f.Name)
	}
	target := filepath.Join(dest, filepath.FromSlash(name))
	rel, err := filepath.Rel(dest, target)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("package entry %q escapes the archive", f.Name)
	}
	if f.FileInfo().IsDir() {
		return os.MkdirAll(target, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	// Archives are built by this CLI, but a renamed file could still carry a
	// symlink header. Refuse it rather than writing outside dest.
	if f.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("package entry %q is a symlink", f.Name)
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, rc)
	return err
}
