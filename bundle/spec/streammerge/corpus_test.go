package streammerge

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/yamlevent"

	"github.com/stretchr/testify/require"
)

// pair is one (bundle, target) of the acceptance corpus, enumerated as the corpus tool does
// (bundle/spec/corpus main.go discover and inputs.go): one pair per target of each root file, the
// target "default" for a bundle without targets; a test bundle with an inputs.json is the run it
// describes.
type pair struct {
	name   string
	dir    string // the folder of the root file
	target string
	env    map[string]string
	// flagTarget says the target is given as --target; otherwise the bundle's default target is used.
	flagTarget bool
}

// corpusInputs is the part of a test bundle's inputs.json that names its run.
type corpusInputs struct {
	Target   *string           `json:"target"`
	Env      map[string]string `json:"env"`
	Root     string            `json:"root"`
	StartDir string            `json:"start_dir"`
}

var corpusRootNames = []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml"}

func corpusPairs(t testing.TB) []pair {
	base := filepath.Join(repoRoot, "acceptance", "bundle")
	var pairs []pair
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(base, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			data, err := os.ReadFile(filepath.Join(p, "inputs.json"))
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			var in corpusInputs
			if err := json.Unmarshal(data, &in); err != nil {
				return err
			}
			root := filepath.Join(p, in.Root)
			switch {
			case in.Target != nil:
				pairs = append(pairs, pair{name: rel + "/" + *in.Target, dir: root, target: *in.Target, env: in.Env, flagTarget: *in.Target != ""})
			case in.StartDir != "" || in.Env["DATABRICKS_BUNDLE_ROOT"] != "" || in.Env["BUNDLE_ROOT"] != "":
				// the run finds its root itself; the pair is still counted, with the root of the inputs
				pairs = append(pairs, pair{name: rel, dir: root, env: in.Env})
			default:
				for _, ts := range rootTargets(t, root) {
					pairs = append(pairs, pair{name: rel + "/" + ts, dir: root, target: ts, env: in.Env, flagTarget: true})
				}
			}
			return filepath.SkipDir
		}
		if !slices.Contains(corpusRootNames, d.Name()) {
			return nil
		}
		dir := filepath.Dir(p)
		drel, _ := filepath.Rel(base, dir)
		for _, ts := range rootTargets(t, dir) {
			pairs = append(pairs, pair{name: filepath.ToSlash(drel) + "/" + ts, dir: dir, target: ts, flagTarget: true})
		}
		return nil
	})
	require.NoError(t, err)
	slices.SortFunc(pairs, func(a, b pair) int { return strings.Compare(a.name, b.name) })
	return pairs
}

// rootTargets are the sorted target names of the root file in dir, or "default" when it has none.
func rootTargets(t testing.TB, dir string) []string {
	for _, n := range corpusRootNames {
		src, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		s, _, err := yamlevent.Tokenize(n, src)
		if err != nil {
			return []string{"default"}
		}
		g := &merger{out: &Merged{Streams: []*yamlevent.Stream{s}}}
		var names []string
		if len(s.Events) > 0 && s.Events[0].Kind == yamlevent.KindMapStart {
			names = g.keysOf(g.children([]ref{{}}, "targets"))
		}
		if len(names) == 0 {
			return []string{"default"}
		}
		slices.Sort(names)
		return names
	}
	return []string{"default"}
}
