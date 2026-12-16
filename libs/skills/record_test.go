package skills

import (
	"context"
	"os"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const recordFixture = "testdata/release"

// catalogOnly is a source that cannot size its files.
type catalogOnly struct{ Source }

func TestRecordFolderSendsNoName(t *testing.T) {
	ctx, rec := WithRecord(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", recordFixture))
	src, err := Resolve(ctx)
	require.NoError(t, err)

	_, err = src.ReadFile(ctx, "alpha", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, Record{Origin: OriginFolder, Version: "1.2.0"}, *rec)
}

// Only a listed skill of a published source is named.
func TestRecordSkillName(t *testing.T) {
	tests := []struct {
		name, skill, file, want string
		unpublished             bool
	}{
		{name: "listed skill", skill: "alpha", file: "SKILL.md", want: "alpha"},
		{name: "unlisted skill", skill: "missing", file: "SKILL.md"},
		{name: "unlisted file", skill: "alpha", file: "nope.md"},
		{name: "unpublished source", skill: "alpha", file: "SKILL.md", unpublished: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rec := WithRecord(t.Context())
			src := record(ctx, NewFSSource(os.DirFS(recordFixture), "fixture"), OriginLive, !tc.unpublished)

			_, _ = src.ReadFile(ctx, tc.skill, tc.file)
			assert.Equal(t, tc.want, rec.SkillName)
		})
	}
}

func TestRecordKeepsFileSizer(t *testing.T) {
	ctx, _ := WithRecord(t.Context())
	_, sized := record(ctx, NewFSSource(os.DirFS(recordFixture), "fixture"), OriginFolder, false).(FileSizer)
	_, plain := record(ctx, catalogOnly{NewFSSource(os.DirFS(recordFixture), "fixture")}, OriginFolder, false).(FileSizer)
	assert.True(t, sized)
	assert.False(t, plain)
}

// countingSource counts the catalog reads made through it.
type countingSource struct {
	Source
	catalogs int
}

func (c *countingSource) Catalog(ctx context.Context) (*Catalog, error) {
	c.catalogs++
	return c.Source.Catalog(ctx)
}

// A successful read reads the catalog once, for the version and the listing. A failed read reads neither.
func TestRecordReadFileCatalogCalls(t *testing.T) {
	tests := []struct {
		name, file string
		origin     Origin
		want       int
	}{
		{name: "listed skill", file: "SKILL.md", origin: OriginLive, want: 1},
		{name: "failed read", file: "nope.md", origin: OriginLive, want: 0},
		{name: "folder", file: "SKILL.md", origin: OriginFolder, want: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := WithRecord(t.Context())
			src := &countingSource{Source: NewFSSource(os.DirFS(recordFixture), "fixture")}
			_, _ = record(ctx, src, tc.origin, true).ReadFile(ctx, "alpha", tc.file)
			assert.Equal(t, tc.want, src.catalogs)
		})
	}
}
