// Package dseed seeds a new fake workspace from the local state of a real deployment, so
// that a plan in fake workspace mode shows what a change would do to that deployment.
package dseed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

type seedFakeWorkspace struct{}

// SeedFakeWorkspace seeds the built-in fake from the target's real local state, once per fake
// world and target. Outside fake workspace mode, and with an external fake, it does nothing.
//
// It runs before the current user is read, so that the fake already answers with the user
// the real deployment was made by.
func SeedFakeWorkspace() bundle.Mutator {
	return &seedFakeWorkspace{}
}

func (*seedFakeWorkspace) Name() string {
	return "SeedFakeWorkspace"
}

func (*seedFakeWorkspace) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if !fakeworkspace.GetMode(ctx).Enabled {
		return nil
	}
	// Building the client opens the session.
	if _, err := b.WorkspaceClientE(ctx); err != nil {
		return diag.FromErr(err)
	}
	s := b.FakeWorkspace()
	world := fakeworkspace.InternalWorkspace(s)
	if world == nil {
		return nil
	}

	target := b.Config.Bundle.Target
	realPath := b.RealLocalStateDir(ctx, bundle.ResourcesFilename)
	fakePath := filepath.Join(s.BundleStateDir(target), bundle.ResourcesFilename)

	// The record is part of the world, saved with it when the command ends, while the fake's
	// state is written during the command. So every target the fake has seen has a record,
	// even one that had no real deployment then, and a fake state without a record is left
	// by a command whose world was not saved: the objects it names are gone.
	record, recorded := world.Seeded(target)

	// A seeded fake needs nothing from the real state, so a problem with it is not an error.
	if recorded && record.Skipped == "" {
		if header, err := readHeader(realPath); err == nil && (record.Lineage != header.Lineage || record.Serial != header.Serial) {
			cmdio.LogString(ctx, fmt.Sprintf("The real deployment of target %q changed since fake workspace %q was seeded from it; to seed it again, delete %s", target, s.Mode.Name, s.Dir()))
		}
		return nil
	}

	// Read once: what is checked below is what is seeded.
	data, err := os.ReadFile(realPath)
	if errors.Is(err, fs.ErrNotExist) {
		if !recorded {
			world.SetSeeded(target, testserver.SeedRecord{Skipped: "there is no real deployment"})
		}
		return nil
	}
	if err != nil {
		return diag.FromErr(err)
	}
	var header dstate.Header
	if err := json.Unmarshal(data, &header); err != nil {
		return diag.Errorf("seeding the fake workspace: reading %s: %s", realPath, err)
	}

	// A skip holds until the real deployment changes; then its reason may be gone.
	if recorded && record.Lineage == header.Lineage && record.Serial == header.Serial {
		return nil
	}

	// The seed removes and writes files in the fake's directory. Through a symlink or
	// DATABRICKS_BUNDLE_TMP, that could be the real state's.
	if err := checkSeparate(filepath.Dir(realPath), s.Dir()); err != nil {
		return diag.FromErr(err)
	}
	if !isWithin(fakePath, s.Dir()) {
		return diag.Errorf("internal error: %s is outside %s", fakePath, s.Dir())
	}

	if !recorded {
		// Left by a seed, or a fake deploy, whose world was not saved. The WAL is dropped too:
		// what it logs was done to that world.
		for _, p := range []string{fakePath, fakePath + ".wal"} {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return diag.FromErr(err)
			}
		}
	}

	// A deployment the fake will not take is recorded too, so that the reason is given once.
	skip := func(reason string) diag.Diagnostics {
		world.SetSeeded(target, testserver.SeedRecord{Lineage: header.Lineage, Serial: header.Serial, Skipped: reason})
		cmdio.LogString(ctx, fmt.Sprintf("Not seeding fake workspace %q from target %q: %s", s.Mode.Name, target, reason))
		return nil
	}

	// The fake holds no deployment history, and a recorded state is read through the service:
	// a fake seeded from one would plan against the wrong deployment.
	_, history := header.Features[dstate.FeatureDeploymentHistory]
	_, shadow := header.Features[dstate.FeatureDeploymentHistoryShadow]
	if history || shadow {
		return skip("the deployment records deployment history")
	}
	if _, err := os.Stat(realPath + ".wal"); err == nil {
		// Not recorded: once the deployment finishes, the next command seeds from it.
		cmdio.LogString(ctx, fmt.Sprintf("Not seeding fake workspace %q from target %q: its local state has an unfinished deployment", s.Mode.Name, target))
		return nil
	}

	// The fake was deployed to since it was last seen without a real deployment: its state
	// describes its own objects, which seeding would leave behind.
	if _, err := os.Stat(fakePath); err == nil {
		return skip("the fake already holds its own deployment of this target")
	}

	evidence, err := readSnapshots(filepath.Dir(realPath))
	if err != nil {
		return diag.FromErr(err)
	}
	hostKey := fakeworkspace.HostKey(s.Identity.Host)
	for _, h := range evidence.hosts {
		if fakeworkspace.HostKey(h) != hostKey {
			return skip(fmt.Sprintf("its local state was deployed to %s", h))
		}
	}

	source, err := loadSource(ctx, data, s.Dir())
	if err != nil {
		return diag.Errorf("seeding the fake workspace from %s: %s", realPath, err)
	}
	if len(source.State) == 0 {
		return skip("its local state holds no resources")
	}

	msg, err := seed(ctx, b, s, world, source, evidence)
	if err != nil {
		return diag.Errorf("seeding the fake workspace from %s: %s", realPath, err)
	}
	cmdio.LogString(ctx, msg)
	return nil
}

func seed(ctx context.Context, b *bundle.Bundle, s *fakeworkspace.Session, world *testserver.FakeWorkspace, source dstate.Database, evidence snapshotEvidence) (string, error) {
	target := b.Config.Bundle.Target

	userName := evidence.userName
	if userName == "" {
		userName = userFromPaths(source)
	}
	if userName != "" {
		world.SetCurrentUser(iam.User{Id: testserver.UserID, UserName: userName})
	}

	fakePath := filepath.Join(s.BundleStateDir(target), bundle.ResourcesFilename)

	// The client is the fake's own: never the bundle's, so that a mistake elsewhere cannot
	// make the seed create resources in a real workspace.
	client, err := databricks.NewWorkspaceClient((*databricks.Config)(s.NewConfig()))
	if err != nil {
		return "", err
	}
	report, err := direct.Seed(ctx, client, source, fakePath)
	if err != nil {
		return "", err
	}

	record := testserver.SeedRecord{Lineage: source.Lineage, Serial: source.Serial}
	for _, key := range report.Seeded {
		record.Seeded = append(record.Seeded, strings.TrimPrefix(key, "resources."))
	}
	for _, f := range report.Failed {
		log.Warnf(ctx, "Seeding the fake workspace: %s: %s", f.Key, f.Err)
		// A resource created but not waited for is in the fake, under the state it was created with.
		if !slices.Contains(report.Seeded, f.Key) {
			record.NotSeeded = append(record.NotSeeded, strings.TrimPrefix(f.Key, "resources."))
		}
	}
	slices.Sort(record.NotSeeded)
	world.SetSeeded(target, record)

	return seedLine(s.Mode.Name, target, len(report.Seeded), record.NotSeeded, userName == "", len(evidence.hosts) == 0, s.Identity.Host), nil
}

// seedLine is the line a seed prints to stderr.
func seedLine(name, target string, seeded int, notSeeded []string, noUser, hostUnverified bool, host string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Seeded fake workspace %q from the local state of target %q: %d resources", name, target, seeded)
	if len(notSeeded) > 0 {
		fmt.Fprintf(&sb, "; not seeded, so plan shows them as new: %s", strings.Join(notSeeded, ", "))
	}
	if hostUnverified {
		fmt.Fprintf(&sb, "; the state does not record its host, assumed to be %s", host)
	}
	if noUser {
		sb.WriteString("; no user name found in the state, so paths and development-mode names show as changed")
	}
	return sb.String()
}

// loadSource reads the real state through the state code, so that old layouts are migrated
// and unknown features refused, on a copy: opening the real file could write it. The copy
// goes to dir, the fake's own directory, so that one left behind by a killed process stays
// with the fake rather than in a system directory.
func loadSource(ctx context.Context, data []byte, dir string) (dstate.Database, error) {
	tmp, err := os.MkdirTemp(dir, "seed-source-")
	if err != nil {
		return dstate.Database{}, err
	}
	defer os.RemoveAll(tmp)
	copyPath := filepath.Join(tmp, bundle.ResourcesFilename)
	if err := os.WriteFile(copyPath, data, 0o600); err != nil {
		return dstate.Database{}, err
	}
	var db dstate.DeploymentState
	if err := db.Open(ctx, copyPath, dstate.ReadingFile, false, dstate.OpenDmsArgs{}); err != nil {
		return dstate.Database{}, err
	}
	return db.Data, nil
}

type snapshotEvidence struct {
	hosts    []string
	userName string
}

var userPathRegexp = regexp.MustCompile(`^(?:/Workspace)?/Users/([^/]+)/`)

// readSnapshots reads the host and the user from the sync snapshots of the real local state,
// the only part of it that records the host. The files are not copied: the fake holds none.
func readSnapshots(realDir string) (snapshotEvidence, error) {
	var ev snapshotEvidence
	paths, err := filepath.Glob(filepath.Join(realDir, "sync-snapshots", "*.json"))
	if err != nil {
		return ev, err
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return ev, err
		}
		var snap struct {
			Host       string `json:"host"`
			RemotePath string `json:"remote_path"`
		}
		if json.Unmarshal(data, &snap) != nil || snap.Host == "" {
			continue
		}
		ev.hosts = append(ev.hosts, snap.Host)
		if m := userPathRegexp.FindStringSubmatch(snap.RemotePath); m != nil && ev.userName == "" {
			ev.userName = m[1]
		}
	}
	return ev, nil
}

var userInStateRegexp = regexp.MustCompile(`"(?:/Workspace)?/Users/([^/"]+)/`)

// userFromPaths finds the user in the workspace paths the state holds, such as a job's
// deployment metadata file.
func userFromPaths(source dstate.Database) string {
	for _, key := range slices.Sorted(maps.Keys(source.State)) {
		if m := userInStateRegexp.FindSubmatch(source.State[key].State); m != nil {
			return string(m[1])
		}
	}
	return ""
}

func isWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func readHeader(path string) (dstate.Header, error) {
	var header dstate.Header
	data, err := os.ReadFile(path)
	if err != nil {
		return header, err
	}
	err = json.Unmarshal(data, &header)
	return header, err
}

// checkSeparate refuses a real state directory and a fake directory that are, once symlinks
// are resolved, the same or one inside the other.
func checkSeparate(realDir, fakeDir string) error {
	realResolved, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		return err
	}
	fakeResolved, err := filepath.EvalSymlinks(fakeDir)
	if err != nil {
		return err
	}
	if isWithin(realResolved, fakeResolved) || isWithin(fakeResolved, realResolved) {
		return fmt.Errorf("fake workspace mode: the real local state %s and the fake's directory %s overlap; refusing to seed", realDir, fakeDir)
	}
	return nil
}
