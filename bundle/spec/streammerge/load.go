package streammerge

import (
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/databricks/cli/bundle/spec/yamlevent"
)

// rootFileNames are the bundle root file names, in the order the root is looked for (spec L1).
var rootFileNames = []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml"}

// Result is the merged stream of a bundle and the diagnostics of its files.
type Result struct {
	*Merged
	// Files are the files read, the root first; FileDiags their diagnostics (duplicate keys).
	Files     []string
	FileDiags []yamlevent.Diag
}

// Load reads the bundle in dir: its root file (the first of the root names that exists), the files
// its include entries name (globs expanded and sorted per entry, each file once, as bundles do), and
// merges them in order. The files are tokenized concurrently; the merge is sequential. err is a file
// that cannot be read or loaded.
func Load(dir string, schema *Schema, opts Options) (*Result, error) {
	root := ""
	for _, n := range rootFileNames {
		p := filepath.Join(dir, n)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			root = p
			break
		}
	}
	res := &Result{Merged: &Merged{}}
	if root == "" {
		return res, nil
	}
	rootStream, diags, err := tokenizeFile(root)
	if err != nil {
		return nil, err
	}
	res.FileDiags = append(res.FileDiags, diags...)
	files := includeFiles(dir, includeEntries(rootStream))
	streams := make([]*yamlevent.Stream, len(files)+1)
	streams[0] = rootStream
	fileDiags := make([][]yamlevent.Diag, len(files))
	errs := make([]error, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Go(func() {
			streams[i+1], fileDiags[i], errs[i] = tokenizeFile(f)
		})
	}
	wg.Wait()
	for i := range files {
		if errs[i] != nil {
			return nil, errs[i]
		}
		res.FileDiags = append(res.FileDiags, fileDiags[i]...)
	}
	res.Files = append([]string{root}, files...)
	res.Merged = Merge(streams, schema, opts)
	return res, nil
}

func tokenizeFile(path string) (*yamlevent.Stream, []yamlevent.Diag, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return yamlevent.Tokenize(path, src)
}

// includeEntries are the strings of the root file's include list, read from its stream.
func includeEntries(s *yamlevent.Stream) []string {
	g := &merger{out: &Merged{Streams: []*yamlevent.Stream{s}}}
	if len(s.Events) == 0 || s.Events[0].Kind != yamlevent.KindMapStart {
		return nil
	}
	inc, ok := g.lookup(ref{}, "include")
	if !ok || g.kindOf(inc) != yamlevent.KindSeqStart {
		return nil
	}
	var out []string
	for j := inc.i + 1; j < s.Events[inc.i].End; j = g.next(inc.s, j) {
		if el := g.deref(ref{s: inc.s, i: j}); g.kindOf(el) == yamlevent.KindScalar {
			out = append(out, s.Text(el.i))
		}
	}
	return out
}

// includeFiles are the files the include entries name: a literal name that exists as it is, else the
// sorted matches of the pattern; each file once, in entry order (the typed engine's includeFiles).
func includeFiles(dir string, entries []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range entries {
		full := filepath.Join(dir, e)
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
