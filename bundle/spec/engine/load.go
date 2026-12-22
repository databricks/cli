//go:generate go run ../gen -spec ../initialize.dspec -out .

package engine

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/databricks/cli/libs/diag"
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

// Load loads the bundle at bundleRoot with the inputs in: it finds the root file, merges it and its
// includes in order, decodes the result, selects the target, and runs the rules of the slice. The returned
// tree has its targets removed, as the loader leaves it. ctx carries the logger: the engine does no
// I/O that a context would cancel.
func Load(ctx context.Context, bundleRoot string, in Inputs) (*config.Root, *Meta, Diagnostics) {
	return LoadAt(ctx, bundleRoot, StageInit, in)
}

// LoadAt is Load stopped at stage: the stages of a Session run one after the other with all their
// inputs known up front. At StageLoad the targets are still in the tree. The tree and the meta are
// nil when the files could not be read. StageInit includes the checks of Session.Check, which Go
// runs at the end of initialize.
func LoadAt(ctx context.Context, bundleRoot string, stage Stage, in Inputs) (*config.Root, *Meta, Diagnostics) {
	se, diags := Open(ctx, bundleRoot, OpenInputs{Env: in.Env, CLIVersion: in.CLIVersion})
	if se.loadErr {
		return nil, nil, diags
	}
	if stage == StageLoad {
		se.DecodeTargets()
	} else {
		se.Select(SelectInputs{Target: in.Target})
	}
	if stage == StageInit {
		se.Init(InitInputs{Command: in.Command, Vars: in.Vars, Flags: in.Flags, Host: in.Host, User: in.User, Git: in.Git, Lookup: in.Lookup})
		se.Check()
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
// and the include list as written, its meta, the warnings of the checks of the files and the include
// list.
type loaded struct {
	cfg   *config.Root
	meta  *Meta
	diags diag.Diagnostics
	inc   includeList
	// patterns are the include patterns as the root file wrote them.
	patterns []string
	// dec is the decoder of the files, kept for the fields it left for later (deferField).
	dec *sdec
}

// loadFiles reads the root file and its includes, merges them in order as events and decodes the
// merged events into one tree. The warnings of the files are the decoder's and, for what the merge
// leaves out, the merge's. It is the load of the spec's L1 to L5; the rules do the rest. On an error
// the tree holds the files merged before it.
func loadFiles(bundleRoot string) (*loaded, error) {
	l := &loaded{cfg: &config.Root{}, meta: &Meta{Files: []string{""}, Refs: []string{""}, Root: &RootMeta{}}}
	rootPath, err := findRoot(bundleRoot)
	if err != nil {
		return l, err
	}
	root, err := readStream(rootPath)
	if err != nil {
		return l, err
	}
	l.patterns = includePatterns(root)
	l.inc.root = len(l.patterns)
	paths := includeFiles(bundleRoot, l.patterns)
	files := append([]string{"", rootPath}, paths...)
	if len(paths) == 0 {
		// One file has nothing to be merged with: it is decoded as it is, and the decoder reports
		// what the check of a file reports (TestCheckMatchesDecoder).
		l.meta.Files = files
		d := &sdec{ev: root.Events, buf: root.Buf, load: true, pending: map[*config.Target]pendingField{}}
		d.meta, d.file = l.meta, 1
		l.dec = d
		if len(d.ev) > 0 && d.ev[0].Kind == yamlevent.KindMapStart {
			d.sreflRoot(0, l.cfg, l.meta.Root)
		}
		l.diags = d.diags
		return l, nil
	}

	// The included files are read concurrently, since they are independent until the merge. The
	// merge and the file indices follow the include order, so the result does not depend on
	// scheduling.
	checked := make([]*sdec, len(files)-1)
	errs := make([]error, len(files)-1)
	var wg sync.WaitGroup
	for i, f := range paths {
		wg.Go(func() {
			s, err := readStream(f)
			if err != nil {
				errs[i+1] = err
				return
			}
			checked[i+1] = newCheck(files, int32(i+2), s)
		})
	}
	checked[0] = newCheck(files, 1, root)
	wg.Wait()
	var readErr error
	for i, err := range errs {
		if err != nil {
			readErr = err
			checked, files = checked[:i], files[:i+1]
			break
		}
	}
	l.meta.Files = files
	if err := l.decodeMerged(checked); err != nil {
		return l, err
	}
	if readErr != nil {
		return l, readErr
	}
	// The files become the include list, relative to the root (as the loader does, see
	// process_root_includes.go).
	for _, f := range paths {
		rel, err := filepath.Rel(bundleRoot, f)
		if err != nil {
			return l, err
		}
		l.inc.files = append(l.inc.files, rel)
	}
	return l, nil
}

// decodeMerged merges the files as events and decodes the merged events into the tree, with the
// warnings of the files.
func (l *loaded) decodeMerged(checked []*sdec) error {
	files := l.meta.Files
	ev, src, err := mergeStreams(l.meta, checked)
	if err != nil {
		// The old loader has normalized every file by the time the merge fails: the warnings are
		// those of the check of each file.
		for _, c := range checked {
			c.diags = nil
			c.check()
			l.diags = append(l.diags, c.diags...)
		}
		return err
	}
	d := &sdec{ev: ev, src: src, files: make([]*sdec, len(files)), load: true, pending: map[*config.Target]pendingField{}}
	d.meta = l.meta
	l.dec = d
	for _, c := range checked {
		d.files[c.file] = c
		l.diags = append(l.diags, c.diags...)
	}
	if len(ev) > 0 {
		d.sreflRoot(0, l.cfg, l.meta.Root)
	}
	l.diags = sortByPlace(files, append(l.diags, d.diags...))
	return nil
}

// sortByPlace puts the warnings of the files in the order the old loader reports them: file by file
// in the order of the load, and within a file in the order of the text. The decoder reports them in
// the order of the merged tree, and the merge as it comes to them.
func sortByPlace(files []string, diags diag.Diagnostics) diag.Diagnostics {
	if len(diags) < 2 {
		return diags
	}
	index := make(map[string]int, len(files))
	for i, f := range files {
		index[f] = i
	}
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		la, lb := a.Locations[0], b.Locations[0]
		return cmp.Or(cmp.Compare(index[la.File], index[lb.File]), cmp.Compare(la.Line, lb.Line), cmp.Compare(la.Column, lb.Column))
	})
	return diags
}

// includePatterns is the include list of the root file as the decoder reads it: the entries that
// are strings, of the last include key that is a list.
func includePatterns(s *yamlevent.Stream) []string {
	d := &sdec{ev: s.Events, buf: s.Buf}
	d.meta, d.file, d.mute = &Meta{Files: []string{"", s.File}, Refs: []string{""}}, 1, true
	if len(d.ev) == 0 || d.ev[0].Kind != yamlevent.KindMapStart {
		return nil
	}
	var out []string
	for k, end := int32(1), d.ev[0].End; k < end; k = d.after(k + 1) {
		if string(d.raw(k)) != "include" {
			continue
		}
		var fm FieldMeta
		if x, _, ok := d.sreflElems(k+1, &fm); ok {
			out = x
		}
	}
	return out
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

// includeFiles are the files the include patterns name, sorted per pattern, each file once, in
// pattern order (spec L4). A name with no glob character that names a file is taken as written; any
// other is a pattern, also where a file has its name, as Go's filepath.Glob reads it.
func includeFiles(bundleRoot string, patterns []string) []string {
	var out []string
	// The root file is loaded once, also when a pattern matches it: the old loader starts its list
	// of the files it has seen with the names of a root file (process_root_includes.go).
	seen := map[string]bool{}
	for _, n := range rootFileNames {
		seen[filepath.Join(bundleRoot, n)] = true
	}
	for _, pat := range patterns {
		full := filepath.Join(bundleRoot, pat)
		var matches []string
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() && !strings.ContainsAny(pat, "*?[") {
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
