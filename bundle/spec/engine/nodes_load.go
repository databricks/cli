package engine

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// NodeLoad makes LoadAt load the files the other way (LoadNodesAt). It is an experiment switch: the
// corpus tool and the benchmarks set it to compare the two loads.
var NodeLoad bool

// targetSections are the fields of a target that are merged into the field of the same name of the
// root (spec L9). The other fields of a target stay with the typed rules of the select phase.
var targetSections = []string{"bundle", "workspace", "artifacts", "resources", "sync", "presets"}

// loadNodes is loadFiles of the node load: every file is parsed and checked on its own, the files
// are merged as nodes, and the merged tree is decoded once. With a stage after the load, the
// selected target is merged as nodes too, and of the other targets only what the selection reads is
// decoded.
func loadNodes(bundleRoot string, stage Stage, in Inputs) (*config.Root, *Meta, diag.Diagnostics, includeList, error) {
	meta := &Meta{Files: []string{""}, Refs: []string{""}}
	var diags diag.Diagnostics

	rootPath, err := findRoot(bundleRoot)
	if err != nil {
		return nil, nil, diags, includeList{}, err
	}
	rootDoc, err := parseFile(rootPath)
	if err != nil {
		return nil, nil, diags, includeList{}, err
	}
	// The include list is read from the checked node of the root file: the entries the decoder keeps.
	meta.Files = append(meta.Files, rootPath)
	d, err := checkFile(meta, 1, rootDoc)
	diags = append(diags, d...)
	if err != nil {
		return nil, nil, diags, includeList{}, err
	}
	var patterns []string
	if inc := deref(mapValueOr(docRoot(rootDoc), "include")); inc != nil && inc.Kind == yaml.SequenceNode {
		for _, it := range inc.Content {
			text, _ := scalarText(it)
			patterns = append(patterns, text)
		}
	}
	files := includeFiles(bundleRoot, patterns)
	meta.Files = append(meta.Files, files...)

	// The included files are parsed and checked concurrently: a check reads the file table and
	// writes only its own tree.
	docs := make([]*yaml.Node, len(files))
	errs := make([]error, len(files))
	fileDiags := make([]diag.Diagnostics, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Go(func() {
			if docs[i], errs[i] = parseFile(f); errs[i] == nil {
				fileDiags[i], errs[i] = checkFile(meta, int32(i+2), docs[i])
			}
		})
	}
	wg.Wait()
	roots := make([]*yaml.Node, 0, len(files)+1)
	if r := docRoot(rootDoc); r != nil {
		roots = append(roots, r)
	}
	for i := range files {
		diags = append(diags, fileDiags[i]...)
		if errs[i] != nil {
			return nil, nil, diags, includeList{}, errs[i]
		}
		if r := docRoot(docs[i]); r != nil {
			roots = append(roots, r)
		}
	}

	cfg := &config.Root{}
	rootMeta := &RootMeta{}
	meta.Root = rootMeta
	if len(roots) > 0 {
		var m nodeMerger
		tree := m.merge(roots, schemaRoot, scAppend, 0)
		if stage != StageLoad {
			tree = withTarget(tree, in)
		}
		dec := &decoder{meta: meta, packed: true}
		dec.decodeRoot(tree, cfg, rootMeta)
	}

	var inc includeList
	inc.root = len(patterns)
	for _, f := range files {
		rel, err := filepath.Rel(bundleRoot, f)
		if err != nil {
			return nil, nil, diags, includeList{}, err
		}
		inc.files = append(inc.files, rel)
	}
	return cfg, meta, diags, inc, nil
}

// docRoot is the mapping of a document, or nil when the file holds none.
func docRoot(doc *yaml.Node) *yaml.Node {
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	return doc.Content[0]
}

// mapValueOr is mapValue for a mapping that may be nil.
func mapValueOr(n *yaml.Node, key string) *yaml.Node {
	if v := mapValue(n, key); v != nil {
		return v
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"}
}

// withTarget is the merged tree with the sections of the selected target merged into the root, and
// the targets cut down to what the typed rules of the selection still read: of the selected target
// the fields that are not merged here, of the others the default mark. The tree is returned as it is
// when the selection is not plain (no target, a name that is not one, the old environments key): the
// typed rules then report it on the whole tree.
func withTarget(root *yaml.Node, in Inputs) *yaml.Node {
	if mapValue(root, "environments") != nil {
		return root
	}
	targets := mapValue(root, "targets")
	if targets = derefOrNil(targets); targets == nil || targets.Kind != yaml.MappingNode {
		return root
	}
	name := targetName(targets, in)
	sel := derefOrNil(mapValue(targets, name))
	if sel == nil {
		return root
	}
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: root.Line, Column: root.Column}
	out.Content = append(make([]*yaml.Node, 0, len(root.Content)+2*len(targetSections)), root.Content...)
	rest := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: sel.Line, Column: sel.Column}
	st := &schemaTypes[schemaRoot]
	m := nodeMerger{target: true}
	if sel.Kind == yaml.MappingNode {
	next:
		for i := 0; i+1 < len(sel.Content); i += 2 {
			k, v := sel.Content[i], sel.Content[i+1]
			f := st.field(k.Value)
			if f == nil || !isTargetSection(k.Value) {
				rest.Content = append(rest.Content, k, v)
				continue
			}
			if k.Value == "workspace" {
				// a rule of the workspace paths reads whether the target wrote a root path
				if rp := mapValue(deref(v), "root_path"); rp != nil && nodeKeyText(deref(v), "root_path") != "" {
					ws := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: v.Line, Column: v.Column, Content: []*yaml.Node{keyNode(deref(v), "root_path"), rp}}
					rest.Content = append(rest.Content, k, ws)
				}
			}
			for j := 0; j+1 < len(out.Content); j += 2 {
				if out.Content[j].Value == k.Value {
					out.Content[j+1] = m.merge([]*yaml.Node{out.Content[j+1], v}, uint32(f.typ), f.class, f.key)
					continue next
				}
			}
			out.Content = append(out.Content, k, v)
		}
	} else {
		rest = sel
	}
	cut := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: targets.Line, Column: targets.Column}
	cut.Content = make([]*yaml.Node, 0, len(targets.Content))
	for i := 0; i+1 < len(targets.Content); i += 2 {
		k, v := targets.Content[i], deref(targets.Content[i+1])
		switch {
		case k.Value == name:
			v = rest
		case v.Kind == yaml.MappingNode:
			stub := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: v.Line, Column: v.Column}
			if def := mapValue(v, "default"); def != nil {
				stub.Content = []*yaml.Node{keyNode(v, "default"), def}
			}
			v = stub
		}
		cut.Content = append(cut.Content, k, v)
	}
	for j := 0; j+1 < len(out.Content); j += 2 {
		if out.Content[j].Value == "targets" {
			out.Content[j+1] = cut
		}
	}
	return out
}

func isTargetSection(key string) bool {
	for _, s := range targetSections {
		if s == key {
			return true
		}
	}
	return false
}

// keyNode is the key node of a key of a mapping that has it.
func keyNode(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i]
		}
	}
	return nil
}

// derefOrNil is deref of a node that may be nil; a null is nil too.
func derefOrNil(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	if n = deref(n); isNull(n) {
		return nil
	}
	return n
}

// targetName is the name of the selected target as the spec's target_name gives it (§7): the flag,
// else the environment, else the only target or the one marked as default. "" when there is none.
func targetName(targets *yaml.Node, in Inputs) string {
	name := in.Target
	if name == "" {
		if v, ok := in.Env["DATABRICKS_BUNDLE_TARGET"]; ok {
			name = v
		} else {
			name = in.Env["DATABRICKS_BUNDLE_ENV"]
		}
	}
	if name != "" {
		return name
	}
	if len(targets.Content) == 2 {
		return targets.Content[0].Value
	}
	d := decoder{check: true}
	for i := 0; i+1 < len(targets.Content); i += 2 {
		def := mapValue(deref(targets.Content[i+1]), "default")
		if def == nil {
			continue
		}
		var fm FieldMeta
		if b, ok := d.boolean(def, &fm); ok && b {
			if name != "" {
				return ""
			}
			name = targets.Content[i].Value
		}
	}
	return name
}

// LoadNodesAt is LoadAt with the node load.
func LoadNodesAt(ctx context.Context, bundleRoot string, stage Stage, in Inputs) (*config.Root, *Meta, Diagnostics) {
	return loadAt(ctx, bundleRoot, stage, in, true)
}
