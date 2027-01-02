package invariant

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// readLocalFile reads a file of .databricks while the CLI may be writing it. os.ReadFile opens
// without FILE_SHARE_DELETE, so while the snapshot holds the file open Windows refuses the CLI's
// rename of a new state into place and its removal of the state, and the snapshot's open fails
// while the CLI renames. Sharing delete lets both go on as when nothing reads along.
func readLocalFile(path string) ([]byte, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	return io.ReadAll(f)
}
