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

// Load loads the bundle at bundleRoot for target: it finds the root file, decodes it and its
// includes, merges them in order, selects the target, and runs the rules of the slice. The returned
// tree has its targets removed, as the loader leaves it. ctx is not used: the engine does no I/O
// that a context would cancel.
func Load(_ context.Context, bundleRoot, target string, vars []string, env map[string]string, currentUser *config.User) (*config.Root, *Meta, diag.Diagnostics) {
	return LoadAt(bundleRoot, target, StageInit, vars, env, currentUser)
}

// LoadAt is Load stopped at stage. At StageLoad the targets are still in the tree.
func LoadAt(bundleRoot, target string, stage Stage, vars []string, env map[string]string, currentUser *config.User) (*config.Root, *Meta, diag.Diagnostics) {
	acc, meta, diags, err := loadFiles(bundleRoot)
	if err != nil {
		return nil, nil, diags.Extend(diag.Errorf("%s", err))
	}
	s := &state{cfg: acc, meta: meta, root: meta.Root, in: Inputs{Target: target, Vars: vars, Env: env, User: currentUser, BundleRoot: bundleRoot}}
	s.runLoadRules()
	if stage != StageLoad && !s.failed() {
		s.runSelectRules()
	}
	if stage == StageInit && !s.failed() {
		// the old pipeline sets the current user just before Initialize, not during the load
		s.setCurrentUser()
		s.runRules()
	}
	diags = append(diags, s.diags...)
	// The targets are removed when one is selected; a failed selection leaves them in the tree.
	if stage != StageLoad && acc.Bundle.Target != "" {
		acc.Targets = nil
		acc.Environments = nil
	}
	return acc, meta, diags
}

// loadFiles reads the root file and its includes, and merges them in order into one tree, with
// the targets still in it. It is the load of the spec's L1 to L5; the rules do the rest.
func loadFiles(bundleRoot string) (*config.Root, *Meta, diag.Diagnostics, error) {
	meta := &Meta{Files: []string{""}, Refs: []string{""}}
	var diags diag.Diagnostics

	rootPath, err := findRoot(bundleRoot)
	if err != nil {
		return nil, nil, diags, err
	}
	rootCfg, rootMeta, d, err := decodeFile(meta, rootPath)
	if err != nil {
		return nil, nil, diags, err
	}
	diags = append(diags, d.diags...)

	acc := &config.Root{}
	accMeta := &RootMeta{}
	meta.Root = accMeta
	mergeRoot(acc, accMeta, rootCfg, rootMeta)

	// The included files parse concurrently, since they are independent until the merge. The merge
	// and the file indices follow the include order, so the result does not depend on scheduling.
	files := includeFiles(bundleRoot, rootCfg.Include)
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
			return nil, nil, diags, errs[i]
		}
		cfg, m, d := decodeDoc(meta, f, docs[i])
		diags = append(diags, d.diags...)
		mergeRoot(acc, accMeta, cfg, m)
	}
	// The include list becomes the expanded files, relative to the root, followed by the include
	// entries the included files added (as the loader does, see process_root_includes.go).
	var expanded []string
	for _, f := range files {
		rel, err := filepath.Rel(bundleRoot, f)
		if err != nil {
			return nil, nil, diags, err
		}
		expanded = append(expanded, rel)
	}
	acc.Include = append(expanded, acc.Include[len(rootCfg.Include):]...)
	if len(acc.Include) == 0 {
		acc.Include = nil
	}
	return acc, meta, diags, nil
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
