package testserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
)

// worldVersion is the version of the format SaveWorld writes. Raise it when a change to
// FakeWorkspace means a world saved before cannot be loaded as it was.
const worldVersion = 1

const (
	worldFileName = "world.json"
	blobDirName   = "blobs"
)

// worldSkippedFields are the FakeWorkspace fields SaveWorld leaves out, with the reason.
// Every other field is saved.
var worldSkippedFields = map[string]string{
	"mu":                  "a lock, unlocked whenever the world is at rest",
	"assumeMu":            "a lock, unlocked whenever the world is at rest",
	"clusterVenvs":        "a cache of Python environments in temporary directories of the process that made them",
	"url":                 "an argument of NewFakeWorkspace, which the loading process passes",
	"isServicePrincipal":  "derived by NewFakeWorkspace from the loading process's token",
	"eventualConsistency": "derived by NewFakeWorkspace from the loading process's token",
	"noTaskExecution":     "set by the loading process for itself (see NewEmbedded)",
	"workspaceID":         "set by the loading process from the workspace it stands in for (see NewEmbedded)",
	"sessionUser":         "set by the loading process from the identity its command runs as (see SetSessionUser)",
}

// worldProcessSettings are settings inside saved fields that belong to the process, not
// to the world: LoadWorld leaves them as the loading process set them. Each is a path of
// field names from FakeWorkspace; pointers on the way are followed.
var worldProcessSettings = [][]string{
	// The endpoints the Files API offers, which an embedded server restricts.
	{"filesAPI", "endpoints"},
	// The dashboards' copy of eventualConsistency.
	{"Dashboards", "eventualConsistency"},
}

// fieldAt returns the field at path below v, or false when a pointer on the way is nil.
func fieldAt(v reflect.Value, path []string) (reflect.Value, bool) {
	for _, name := range path {
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		v = writable(v.FieldByName(name))
	}
	return v, true
}

// worldCounters are the package-level counters the fake hands out IDs and timestamps
// from. A new process starts them over, so a loaded world would see its IDs again.
type worldCounters struct {
	TreenodeID   int64
	LastNowNano  int64
	LastNowMilli int64
}

// SaveWorld writes everything the workspace holds to dir, so that LoadWorld can rebuild it
// in another process.
func SaveWorld(w *FakeWorkspace, dir string) error {
	e := newEncoder()
	world, err := encodeWorld(w, e)
	if err != nil {
		return fmt.Errorf("cannot save the fake workspace: %w", err)
	}
	// The checksum makes a file that was changed or damaged but is still valid JSON an
	// error rather than a different world.
	compact, err := json.Marshal(world)
	if err != nil {
		return fmt.Errorf("cannot save the fake workspace: %w", err)
	}
	sum := sha256.Sum256(compact)
	data, err := json.MarshalIndent(map[string]any{
		"version": worldVersion,
		"sha256":  hex.EncodeToString(sum[:]),
		"world":   world,
	}, "", " ")
	if err != nil {
		return fmt.Errorf("cannot save the fake workspace: %w", err)
	}

	blobDir := filepath.Join(dir, blobDirName)
	if err := os.MkdirAll(blobDir, 0o700); err != nil {
		return err
	}
	// Blobs are named by their content, so one that exists already with the right size
	// is the same (LoadWorld checks the content), and the main file refers only to blobs
	// that are in place by the time it is renamed.
	for name, blob := range e.blobs {
		path := filepath.Join(blobDir, name)
		if info, err := os.Stat(path); err == nil && info.Size() == int64(len(blob)) {
			continue
		}
		if err := writeFileAtomic(path, blob); err != nil {
			return err
		}
	}
	if err := writeFileAtomic(filepath.Join(dir, worldFileName), data); err != nil {
		return err
	}
	return removeUnusedBlobs(blobDir, e.blobs)
}

func encodeWorld(w *FakeWorkspace, e *encoder) (any, error) {
	defer w.LockUnlock()()

	// Zero values are kept at the top level, so that LoadWorld can tell a field saved
	// as zero from one that a version of the fake without the field did not save.
	workspace, err := e.encodeStruct(reflect.ValueOf(w).Elem(), "workspace", skippedFieldSet(), true)
	if err != nil {
		return nil, err
	}
	counters, err := e.encode(reflect.ValueOf(readCounters()), "counters")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"counters":  counters,
		"workspace": workspace,
	}, nil
}

func skippedFieldSet() map[string]bool {
	set := make(map[string]bool, len(worldSkippedFields))
	for name := range worldSkippedFields {
		set[name] = true
	}
	return set
}

// writeFileAtomic writes data to a temporary file beside path and renames it into place,
// so that a reader never sees a partly written file.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func removeUnusedBlobs(blobDir string, used map[string][]byte) error {
	entries, err := os.ReadDir(blobDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if _, ok := used[entry.Name()]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(blobDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// LoadWorld restores into w what SaveWorld wrote to dir. It reports false when dir holds no
// saved workspace.
func LoadWorld(w *FakeWorkspace, dir string) (bool, error) {
	path := filepath.Join(dir, worldFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	loaded, present, counters, err := decodeWorld(data, dir)
	if err != nil {
		return false, fmt.Errorf("cannot load the fake workspace from %s: %w; delete %s to start over with an empty one", filepath.ToSlash(path), err, filepath.ToSlash(dir))
	}

	defer w.LockUnlock()()
	dst := reflect.ValueOf(w).Elem()
	src := reflect.ValueOf(loaded).Elem()
	for _, path := range worldProcessSettings {
		setting, ok := fieldAt(dst, path)
		if !ok {
			continue
		}
		if loadedSetting, ok := fieldAt(src, path); ok {
			loadedSetting.Set(setting)
		}
	}
	for i := range dst.NumField() {
		// A field the file does not have was added to the fake after the world was
		// saved, and keeps the value NewFakeWorkspace gave it.
		if name := dst.Type().Field(i).Name; present[name] {
			writable(dst.Field(i)).Set(writable(src.Field(i)))
		}
	}
	raiseCounters(counters)
	return true, nil
}

// decodeWorld returns the workspace saved in data, the names of the fields it has, and
// the counters.
func decodeWorld(data []byte, dir string) (*FakeWorkspace, map[string]bool, worldCounters, error) {
	var counters worldCounters
	tree, err := parseTree(data)
	if err != nil {
		return nil, nil, counters, err
	}
	obj, ok := tree.(map[string]any)
	if !ok {
		return nil, nil, counters, errors.New("the file does not hold a saved workspace")
	}
	version, ok := obj["version"].(json.Number)
	if !ok {
		return nil, nil, counters, errors.New("the file has no version")
	}
	if string(version) != strconv.Itoa(worldVersion) {
		return nil, nil, counters, fmt.Errorf("the file has version %s and this CLI reads only version %d", version, worldVersion)
	}
	sum, _ := obj["sha256"].(string)
	world, ok := obj["world"].(map[string]any)
	if len(obj) != 3 || sum == "" || !ok {
		return nil, nil, counters, errors.New("the file does not hold a saved workspace")
	}
	compact, err := json.Marshal(world)
	if err != nil {
		return nil, nil, counters, err
	}
	if actual := sha256.Sum256(compact); hex.EncodeToString(actual[:]) != sum {
		return nil, nil, counters, errors.New("the file was changed or damaged: its checksum does not match")
	}
	workspace, ok := world["workspace"].(map[string]any)
	if len(world) != 2 || world["counters"] == nil || !ok {
		return nil, nil, counters, errors.New("the file does not hold a saved workspace")
	}

	present := map[string]bool{}
	for name := range workspace {
		if _, skipped := worldSkippedFields[name]; skipped {
			return nil, nil, counters, fmt.Errorf("workspace: %s is not saved", name)
		}
		present[name] = true
	}

	d := newDecoder(func(name string) ([]byte, error) { return readBlob(dir, name) })
	if err := d.decode(world["counters"], reflect.ValueOf(&counters).Elem(), "counters"); err != nil {
		return nil, nil, counters, err
	}
	loaded := &FakeWorkspace{}
	if err := d.decode(workspace, reflect.ValueOf(loaded).Elem(), "workspace"); err != nil {
		return nil, nil, counters, err
	}
	if err := d.checkPointers(); err != nil {
		return nil, nil, counters, err
	}
	return loaded, present, counters, nil
}

func readBlob(dir, name string) ([]byte, error) {
	if decoded, err := hex.DecodeString(name); err != nil || len(decoded) != sha256.Size {
		return nil, fmt.Errorf("%q is not a blob name", name)
	}
	path := filepath.Join(dir, blobDirName, name)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != name {
		return nil, fmt.Errorf("%s does not hold the content it is named for", filepath.ToSlash(path))
	}
	return data, nil
}

func readCounters() worldCounters {
	idMutex.Lock()
	defer idMutex.Unlock()
	return worldCounters{
		TreenodeID:   workspaceID.Load(),
		LastNowNano:  lastNowNano,
		LastNowMilli: lastNowMilli,
	}
}

// raiseCounters moves the counters past the saved ones and never back: this process may
// have handed out IDs already.
func raiseCounters(saved worldCounters) {
	for {
		current := workspaceID.Load()
		if current >= saved.TreenodeID || workspaceID.CompareAndSwap(current, saved.TreenodeID) {
			break
		}
	}

	idMutex.Lock()
	defer idMutex.Unlock()
	lastNowNano = max(lastNowNano, saved.LastNowNano)
	lastNowMilli = max(lastNowMilli, saved.LastNowMilli)
}
