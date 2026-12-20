package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/streammerge"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reflection decoders give the same tree, the same meta (positions, presence, pending
// references) and the same diagnostics as the generated decoders, over nodes and over events, for
// every YAML file of the acceptance tests and of the spec's test bundles.
func TestReflDecoderMatchesGenerated(t *testing.T) {
	var files []string
	for _, root := range []string{filepath.Join("..", "..", "..", "acceptance"), filepath.Join("..", "testdata")} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ext := strings.ToLower(filepath.Ext(p)); err == nil && (ext == ".yml" || ext == ".yaml") {
				files = append(files, p)
			}
			return err
		})
		require.NoError(t, err)
	}
	nodes, streams := 0, 0
	for _, f := range files {
		doc, err := parseFile(f)
		if err != nil {
			continue
		}
		nodes++
		genMeta := &Meta{Files: []string{""}, Refs: []string{""}}
		genCfg, genRoot, gd := decodeDoc(genMeta, f, doc)
		ReflDecode = true
		reflMeta := &Meta{Files: []string{""}, Refs: []string{""}}
		reflCfg, reflRoot, rd := decodeDoc(reflMeta, f, doc)
		ReflDecode = false
		if !assert.Equal(t, genCfg, reflCfg, f) || !assert.Equal(t, genRoot, reflRoot, f) ||
			!assert.Equal(t, genMeta, reflMeta, f) || !assert.Equal(t, gd.diags, rd.diags, f) {
			return
		}

		data, err := os.ReadFile(f)
		require.NoError(t, err)
		s, _, err := streammerge.Tokenize(f, data)
		if err != nil || len(s.Events) == 0 || s.Events[0].Kind != streammerge.KindMapStart {
			continue
		}
		streams++
		genMeta = &Meta{Files: []string{""}, Refs: []string{""}}
		genCfg, genRoot, gd = decodeStream(genMeta, f, streamFile{s: s})
		ReflDecode = true
		reflMeta = &Meta{Files: []string{""}, Refs: []string{""}}
		reflCfg, reflRoot, rd = decodeStream(reflMeta, f, streamFile{s: s})
		ReflDecode = false
		if !assert.Equal(t, genCfg, reflCfg, f) || !assert.Equal(t, genRoot, reflRoot, f) ||
			!assert.Equal(t, genMeta, reflMeta, f) || !assert.Equal(t, gd.diags, rd.diags, f) {
			return
		}
	}
	types := 0
	reflStructs.Range(func(_, _ any) bool {
		types++
		return true
	})
	t.Logf("%d files, %d compared as nodes, %d as events, %d struct types reached", len(files), nodes, streams, types)
	assert.Greater(t, streams, len(files)/2)
}
