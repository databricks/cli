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

// The stream decoder and the node decoder give the same tree, the same meta (positions, presence,
// pending references) and the same diagnostics for every YAML file of the acceptance tests and of the
// spec's test bundles that both can read.
func TestStreamDecoderMatchesNodeDecoder(t *testing.T) {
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
	compared := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		s, _, err := streammerge.Tokenize(f, data)
		doc, perr := parseFile(f)
		if err != nil || perr != nil || len(s.Events) == 0 || s.Events[0].Kind != streammerge.KindMapStart {
			continue
		}
		compared++
		nodeMeta := &Meta{Files: []string{""}, Refs: []string{""}}
		nodeCfg, nodeRoot, nd := decodeDoc(nodeMeta, f, doc)
		streamMeta := &Meta{Files: []string{""}, Refs: []string{""}}
		streamCfg, streamRoot, sd := decodeStream(streamMeta, f, streamFile{s: s})
		if !assert.Equal(t, nodeCfg, streamCfg, f) || !assert.Equal(t, nodeRoot, streamRoot, f) ||
			!assert.Equal(t, nodeMeta, streamMeta, f) || !assert.Equal(t, nd.diags, sd.diags, f) {
			return
		}
	}
	t.Logf("%d files, %d compared", len(files), compared)
	assert.Greater(t, compared, len(files)/2)
}
