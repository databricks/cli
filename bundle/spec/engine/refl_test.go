package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reflection decoder gives the same tree, the same meta (positions, presence, pending
// references) and the same diagnostics as the generated decoder, for every YAML and JSON file of the
// acceptance tests and of the spec's test bundles.
func TestReflDecoderMatchesGenerated(t *testing.T) {
	var files []string
	for _, root := range []string{filepath.Join("..", "..", "..", "acceptance"), filepath.Join("..", "testdata")} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ext := strings.ToLower(filepath.Ext(p)); err == nil && (ext == ".yml" || ext == ".yaml" || ext == ".json") {
				files = append(files, p)
			}
			return err
		})
		require.NoError(t, err)
	}
	defer func() { generatedDecode = false }()
	compared, panics := 0, 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		s, err := yamlevent.Read(f, data)
		if err != nil {
			continue
		}
		compared++
		// a decoder may add events to the stream (a merge key, a shorthand): each gets its own
		gen, refl := *s, *s
		gen.Events, refl.Events = append([]yamlevent.Event(nil), s.Events...), append([]yamlevent.Event(nil), s.Events...)
		genMeta := &Meta{Files: []string{""}, Refs: []string{""}}
		genCfg, genRoot, gd, ok := generatedDecodeStream(genMeta, f, &gen)
		if !ok {
			// The generated decoder writes through an embedded pointer it has not allocated
			// (workspace.current_user, in the JSON outputs of the tests); the reflection decoder
			// allocates it.
			panics++
			decodeStream(&Meta{Files: []string{""}, Refs: []string{""}}, f, &refl)
			continue
		}
		reflMeta := &Meta{Files: []string{""}, Refs: []string{""}}
		reflCfg, reflRoot, rd := decodeStream(reflMeta, f, &refl)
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
	t.Logf("%d files, %d compared, %d where the generated decoder panics, %d struct types reached", len(files), compared-panics, panics, types)
	assert.Greater(t, compared, len(files)/2)
}

// generatedDecodeStream is decodeStream with the generated decoder; ok is false when it panics.
func generatedDecodeStream(meta *Meta, path string, s *yamlevent.Stream) (cfg *config.Root, m *RootMeta, d *decoder, ok bool) {
	generatedDecode = true
	defer func() {
		generatedDecode = false
		ok = recover() == nil
	}()
	cfg, m, d = decodeStream(meta, path, s)
	return cfg, m, d, true
}
