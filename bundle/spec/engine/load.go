//go:generate go run ../gen -spec ../initialize.dspec -out .

package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// rootFileNames are the bundle root file names, in the order the root is looked for (spec L1).
var rootFileNames = []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml"}

// Stage is a cut point of the load. The corpus differential compares the new engine with the old
// pipeline at each cut: after the files are merged (StageLoad), after the selected target is merged
// (StageTarget), and after the whole slice has run (StageInit).
type Stage int

const (
	StageLoad Stage = iota
	StageTarget
	StageInit
)

// Load loads the bundle at bundleRoot with the inputs in: it finds the root file, decodes it and its
// includes, merges them in order, selects the target, and runs the rules of the slice. The returned
// tree has its targets removed, as the loader leaves it. ctx carries the logger: the engine does no
// I/O that a context would cancel.
func Load(ctx context.Context, bundleRoot string, in Inputs) (*config.Root, *Meta, Diagnostics) {
	return LoadAt(ctx, bundleRoot, StageInit, in)
}

// LoadAt is Load stopped at stage: the stages of a Session run one after the other with all their
// inputs known up front. At StageLoad the targets are still in the tree. The tree and the meta are
// nil when the files could not be read.
func LoadAt(ctx context.Context, bundleRoot string, stage Stage, in Inputs) (*config.Root, *Meta, Diagnostics) {
	se, diags := Open(ctx, bundleRoot, OpenInputs{Env: in.Env})
	if se.loadErr {
		return nil, nil, diags
	}
	if stage != StageLoad {
		se.Select(SelectInputs{Target: in.Target})
	}
	if stage == StageInit {
		se.Init(InitInputs{Command: in.Command, Vars: in.Vars, Flags: in.Flags, Host: in.Host, User: in.User, Git: in.Git, Lookup: in.Lookup})
	}
	return se.s.cfg, se.s.meta, se.Diagnostics()
}

// includeList is the include list of the root file once its files are loaded: the files it named,
// relative to the root, and the number of entries the root wrote (the ones before the entries that
// the included files add).
type includeList struct {
	files []string
	root  int
}

// expanded is the include list the tree keeps: the loaded files, then the entries the included
// files added. It is nil when there are none, as the loader leaves it.
func (l includeList) expanded(merged []string) []string {
	out := append(l.files, merged[l.root:]...)
	if len(out) == 0 {
		return nil
	}
	return out
}

// loaded is what the files give before any rule runs: the merged tree with the targets still in it
// and the include list as written, its meta, the warnings of the decoders and the include list.
type loaded struct {
	cfg   *config.Root
	meta  *Meta
	diags diag.Diagnostics
	inc   includeList
	// patterns are the include patterns as the root file wrote them.
	patterns []string
}

// loadFiles reads the root file and its includes, and merges them in order into one tree. It is the
// load of the spec's L1 to L5; the rules do the rest. On an error the tree holds the files merged
// before it.
func loadFiles(bundleRoot string) (*loaded, error) {
	l := &loaded{cfg: &config.Root{}, meta: &Meta{Files: []string{""}, Refs: []string{""}, Root: &RootMeta{}}}
	if err := l.loadRoot(bundleRoot); err != nil {
		return l, err
	}
	return l, l.loadIncludes(bundleRoot)
}

// loadRoot reads the root file into the tree. The includes are a step of their own: what runs
// between the two (the preinit script of the old loader) may write the files they name.
func (l *loaded) loadRoot(bundleRoot string) error {
	rootPath, err := findRoot(bundleRoot)
	if err != nil {
		return err
	}
	rootCfg, rootMeta, d, err := decodeFile(l.meta, rootPath)
	if err != nil {
		return err
	}
	l.diags = append(l.diags, d.diags...)
	l.patterns = rootCfg.Include
	l.inc.root = len(rootCfg.Include)
	mergeRoot(l.meta, l.cfg, l.meta.Root, rootCfg, rootMeta)
	return nil
}

// loadIncludes reads the files the root's include list names and merges them in order.
func (l *loaded) loadIncludes(bundleRoot string) error {
	// The included files parse concurrently, since they are independent until the merge. The merge
	// and the file indices follow the include order, so the result does not depend on scheduling.
	files := includeFiles(bundleRoot, l.patterns)
	docs := make([]*yaml.Node, len(files))
	errs := make([]error, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Go(func() {
			docs[i], errs[i] = parseFile(f)
		})
	}
	wg.Wait()
	for i, f := range files {
		if errs[i] != nil {
			return errs[i]
		}
		cfg, m, d := decodeDoc(l.meta, f, docs[i])
		l.diags = append(l.diags, d.diags...)
		mergeRoot(l.meta, l.cfg, l.meta.Root, cfg, m)
	}
	// The files become the include list, relative to the root (as the loader does, see
	// process_root_includes.go).
	for _, f := range files {
		rel, err := filepath.Rel(bundleRoot, f)
		if err != nil {
			return err
		}
		l.inc.files = append(l.inc.files, rel)
	}
	return nil
}

// findRoot is the one bundle root file in bundleRoot. None or several is an error (spec L1).
func findRoot(bundleRoot string) (string, error) {
	var found []string
	for _, n := range rootFileNames {
		p := filepath.Join(bundleRoot, n)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no bundle root file in %s", bundleRoot)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("several bundle root files in %s", bundleRoot)
}

// parseFile reads and parses a YAML file. It touches no shared state, so files parse concurrently.
func parseFile(path string) (*yaml.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("failed to load %s: %w", path, err)
	}
	if err := checkAliases(&doc, map[*yaml.Node]bool{}); err != nil {
		return nil, fmt.Errorf("failed to load %s: %w", path, err)
	}
	return &doc, nil
}

// decodeFile reads a YAML file and decodes it into a new tree. The file gets the next index in the
// meta's file table, so locations name it.
func decodeFile(meta *Meta, path string) (*config.Root, *RootMeta, *decoder, error) {
	doc, err := parseFile(path)
	if err != nil {
		return nil, nil, nil, err
	}
	cfg, m, d := decodeDoc(meta, path, doc)
	return cfg, m, d, nil
}

// decodeDoc decodes a parsed file into a new tree. The file gets the next index in the meta's file
// table, so the caller decodes files in order to keep the indices in the load order.
func decodeDoc(meta *Meta, path string, doc *yaml.Node) (*config.Root, *RootMeta, *decoder) {
	meta.Files = append(meta.Files, path)
	d := &decoder{meta: meta, file: int32(len(meta.Files) - 1)}
	cfg := &config.Root{}
	m := &RootMeta{}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return cfg, m, d
	}
	d.decodeRoot(doc.Content[0], cfg, m)
	return cfg, m, d
}

// checkAliases fails on an alias that refers to itself through the anchors it expands, which the
// old loader reports too ("cyclic reference to anchor"). Expanding such an alias would never end.
func checkAliases(n *yaml.Node, active map[*yaml.Node]bool) error {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		if active[n] {
			return fmt.Errorf("cyclic reference to anchor %q", n.Value)
		}
		active[n] = true
		defer delete(active, n)
		return checkAliases(n.Alias, active)
	}
	for _, c := range n.Content {
		if err := checkAliases(c, active); err != nil {
			return err
		}
	}
	return nil
}

// includeFiles are the files the include patterns name, sorted per pattern, each file once, in
// pattern order (spec L4). A literal name that exists is taken as written.
func includeFiles(bundleRoot string, patterns []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, pat := range patterns {
		full := filepath.Join(bundleRoot, pat)
		var matches []string
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
			matches = []string{full}
		} else {
			matches, _ = filepath.Glob(full)
			slices.Sort(matches)
		}
		for _, m := range matches {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	return out
}
