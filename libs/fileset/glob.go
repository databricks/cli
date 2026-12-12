package fileset

import (
	"path"
	"path/filepath"

	"github.com/databricks/cli/libs/vfs"
)

func NewGlobSet(root vfs.Path, includes []string) (*FileSet, error) {
	if len(includes) == 0 {
		return Empty(), nil
	}
	for k := range includes {
		includes[k] = path.Clean(includes[k])
	}

	fs := New(root)
	fs.SetIgnorer(newIncluder(includes))
	return fs, nil
}

// NewGlobSetInPath matches includes relative to a literal directory under root.
// Keeping the directory separate prevents its name from becoming a glob pattern.
// A missing directory matches no files, including when removed during a watch.
func NewGlobSetInPath(root vfs.Path, directory string, includes []string) *FileSet {
	fs := New(root, []string{directory})
	fs.allowMissingPaths = true
	fs.SetIgnorer(&directoryIncluder{
		includer:  newIncluder(includes),
		directory: path.Clean(filepath.ToSlash(directory)),
	})
	return fs
}

type directoryIncluder struct {
	*includer
	directory string
}

func (i *directoryIncluder) IgnoreFile(name string) (bool, error) {
	relative, err := filepath.Rel(i.directory, name)
	if err != nil {
		return false, err
	}
	return i.includer.IgnoreFile(filepath.ToSlash(relative))
}
