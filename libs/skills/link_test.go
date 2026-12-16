package skills

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type goldenVectors struct {
	CanonicalNamespace string   `json:"canonical_namespace"`
	ShippedSkills      []string `json:"shipped_skills"`
	Vectors            []struct {
		ID               string `json:"id"`
		SourceSkill      string `json:"source_skill"`
		CanonicalAddress string `json:"canonical_address"`
		InputMarkdown    string `json:"input_markdown"`
		LegacyMarkdown   string `json:"legacy_input_markdown"`
		Expected         struct {
			Filesystem string `json:"filesystem"`
			MCPTools   string `json:"mcp_tools"`
		} `json:"expected"`
	} `json:"vectors"`
}

// splitAddress splits skill://<namespace>/<skill>/<path>[#anchor] into the
// skill and the path from the skill root, without the anchor.
func splitAddress(t *testing.T, namespace, address string) (skill, file string) {
	t.Helper()
	rest, ok := strings.CutPrefix(address, "skill://"+namespace+"/")
	require.True(t, ok, address)
	rest, _, _ = strings.Cut(rest, "#")
	skill, file, ok = strings.Cut(rest, "/")
	require.True(t, ok, address)
	return skill, file
}

func loadGolden(t *testing.T) goldenVectors {
	t.Helper()
	data, err := os.ReadFile("testdata/golden-link-vectors.json")
	require.NoError(t, err)
	var g goldenVectors
	require.NoError(t, json.Unmarshal(data, &g))
	return g
}

func TestResolveFileGoldenVectors(t *testing.T) {
	g := loadGolden(t)

	files := map[string][]string{}
	for _, name := range g.ShippedSkills {
		files[name] = []string{"SKILL.md"}
	}
	type target struct{ source, skill, file, address string }
	var targets []target
	for _, v := range g.Vectors {
		if v.CanonicalAddress == "" {
			continue
		}
		skill, file := splitAddress(t, g.CanonicalNamespace, v.CanonicalAddress)
		if file != "SKILL.md" {
			files[skill] = append(files[skill], file)
		}
		targets = append(targets, target{v.SourceSkill, skill, file, v.CanonicalAddress})
	}
	catalog := &Catalog{}
	for _, name := range g.ShippedSkills {
		catalog.Skills = append(catalog.Skills, Skill{Name: name, Files: files[name]})
	}

	for _, tt := range targets {
		t.Run(tt.address, func(t *testing.T) {
			var forms []string
			if tt.skill == tt.source {
				forms = append(forms, tt.file)
			}
			forms = append(forms, "../"+tt.skill+"/"+tt.file)
			if tt.skill != tt.source {
				forms = append(forms, tt.skill+"/"+tt.file)
			}
			for _, form := range forms {
				for _, anchor := range []string{"", "#filtering"} {
					skill, file, err := ResolveFile(catalog, tt.source, form+anchor)
					require.NoError(t, err, form+anchor)
					assert.Equal(t, tt.skill, skill)
					assert.Equal(t, tt.file, file)
				}
			}
		})
	}
}

func testCatalog() *Catalog {
	return &Catalog{Skills: []Skill{
		{Name: "alpha", Files: []string{"SKILL.md", "references/a.md", "references/b.md", "x/b.md", "beta/SKILL.md"}},
		{Name: "beta", Files: []string{"SKILL.md", "notes.md"}},
		{Name: "gamma", Files: []string{"SKILL.md"}},
	}}
}

func TestResolveFileOwnFileWinsOverSkillName(t *testing.T) {
	skill, file, err := ResolveFile(testCatalog(), "alpha", "beta/SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "alpha", skill)
	assert.Equal(t, "beta/SKILL.md", file)
}

func TestResolveFileRejects(t *testing.T) {
	catalog := testCatalog()
	tests := []struct {
		name    string
		skill   string
		file    string
		wantErr string
	}{
		{
			name:    "unknown skill argument",
			skill:   "nope",
			file:    "SKILL.md",
			wantErr: `unknown skill "nope"`,
		},
		{
			name:    "unknown skill in cross link",
			skill:   "alpha",
			file:    "../nope/SKILL.md",
			wantErr: `unknown skill file: "../nope/SKILL.md" in skill "alpha"`,
		},
		{
			name:    "folder of the skill, not a skill",
			skill:   "alpha",
			file:    "../references/a.md",
			wantErr: `did you mean "references/a.md"?`,
		},
		{
			name:    "folder named like another skill",
			skill:   "alpha",
			file:    "../beta/missing.md",
			wantErr: `unknown skill file: "beta/missing.md" in skill "alpha"`,
		},
		{
			name:    "unknown file in other skill",
			skill:   "gamma",
			file:    "../beta/missing.md",
			wantErr: `unknown skill file: "missing.md" in skill "beta"`,
		},
		{
			name:    "unknown file in other skill without dots",
			skill:   "gamma",
			file:    "beta/missing.md",
			wantErr: `unknown skill file: "missing.md" in skill "beta"`,
		},
		{
			name:    "skill without file",
			skill:   "alpha",
			file:    "../beta",
			wantErr: "is a skill, not a file",
		},
		{
			name:    "skill with empty file",
			skill:   "alpha",
			file:    "../beta/",
			wantErr: "is a skill, not a file",
		},
		{
			name:    "dotdot in the middle",
			skill:   "alpha",
			file:    "references/../SKILL.md",
			wantErr: "unknown skill file",
		},
		{
			name:    "dotdot after skill",
			skill:   "alpha",
			file:    "../beta/../alpha/SKILL.md",
			wantErr: "unknown skill file",
		},
		{
			name:    "dotdot to a file beside the skills",
			skill:   "alpha",
			file:    "../manifest.json",
			wantErr: "unknown skill file",
		},
		{
			name:    "absolute path",
			skill:   "alpha",
			file:    "/etc/passwd",
			wantErr: "unknown skill file",
		},
		{
			name:    "backslash dotdot",
			skill:   "alpha",
			file:    `..\beta\SKILL.md`,
			wantErr: "unknown skill file",
		},
		{
			name:    "empty path",
			skill:   "alpha",
			file:    "",
			wantErr: "unknown skill file",
		},
		{
			name:    "only an anchor",
			skill:   "alpha",
			file:    "#frag",
			wantErr: "unknown skill file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ResolveFile(catalog, tt.skill, tt.file)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestResolveFileStripsEveryLeadingDotDot(t *testing.T) {
	for _, file := range []string{"../beta/SKILL.md", "../../beta/SKILL.md", "../../../beta/SKILL.md#top"} {
		skill, got, err := ResolveFile(testCatalog(), "alpha", file)
		require.NoError(t, err, file)
		assert.Equal(t, "beta", skill)
		assert.Equal(t, "SKILL.md", got)
	}
}

func TestResolveFileHintsUniqueBasename(t *testing.T) {
	catalog := testCatalog()
	_, _, err := ResolveFile(catalog, "alpha", "a.md")
	require.ErrorIs(t, err, ErrUnknownFile)
	assert.Contains(t, err.Error(), `did you mean "references/a.md"?`)

	// b.md is in two folders, so no single file to suggest.
	_, _, err = ResolveFile(catalog, "alpha", "b.md")
	require.ErrorIs(t, err, ErrUnknownFile)
	assert.NotContains(t, err.Error(), "did you mean")

	// The hint never reaches into another folder's file of the same name.
	_, _, err = ResolveFile(catalog, "gamma", "../beta/other/notes.md#top")
	require.ErrorIs(t, err, ErrUnknownFile)
	assert.NotContains(t, err.Error(), "did you mean")
}

func TestResolveFileKeepsHashInListedFileName(t *testing.T) {
	catalog := &Catalog{Skills: []Skill{{Name: "alpha", Files: []string{"SKILL.md", "notes#1.md"}}}}
	_, file, err := ResolveFile(catalog, "alpha", "notes#1.md")
	require.NoError(t, err)
	assert.Equal(t, "notes#1.md", file)
}

func TestResolveFileKeepsHashInOtherSkillsFileName(t *testing.T) {
	catalog := &Catalog{Skills: []Skill{
		{Name: "alpha", Files: []string{"SKILL.md"}},
		{Name: "gamma", Files: []string{"SKILL.md", "references/C#-guide.md", "references/C"}},
	}}
	for _, file := range []string{"../gamma/references/C#-guide.md", "gamma/references/C#-guide.md"} {
		skill, got, err := ResolveFile(catalog, "alpha", file)
		require.NoError(t, err, file)
		assert.Equal(t, "gamma", skill)
		assert.Equal(t, "references/C#-guide.md", got)
	}
}

func TestResolveFileHintsFileRelativeParentPath(t *testing.T) {
	_, _, err := ResolveFile(testCatalog(), "alpha", "../a.md")
	require.ErrorIs(t, err, ErrUnknownFile)
	assert.Contains(t, err.Error(), `did you mean "references/a.md"?`)
}

var linkTarget = regexp.MustCompile(`\]\(([^)\s]+)\)`)

// TestResolveFileVectorLinkTargets feeds the link targets the vectors write, in
// every form, to the resolver. A form that resolves must reach the canonical
// file. A form relative to the containing file (`metric-views.md` inside
// references/appkit/) cannot resolve from the skill root, so it must at least
// point at the canonical file.
func TestResolveFileVectorLinkTargets(t *testing.T) {
	g := loadGolden(t)
	files := map[string][]string{}
	for _, name := range g.ShippedSkills {
		files[name] = []string{"SKILL.md"}
	}
	for _, v := range g.Vectors {
		if v.CanonicalAddress != "" {
			skill, file := splitAddress(t, g.CanonicalNamespace, v.CanonicalAddress)
			if !slices.Contains(files[skill], file) {
				files[skill] = append(files[skill], file)
			}
		}
	}
	catalog := &Catalog{}
	for _, name := range g.ShippedSkills {
		catalog.Skills = append(catalog.Skills, Skill{Name: name, Files: files[name]})
	}

	for _, v := range g.Vectors {
		if v.CanonicalAddress == "" {
			continue
		}
		wantSkill, wantFile := splitAddress(t, g.CanonicalNamespace, v.CanonicalAddress)
		for _, md := range []string{v.InputMarkdown, v.LegacyMarkdown, v.Expected.Filesystem, v.Expected.MCPTools} {
			m := linkTarget.FindStringSubmatch(md)
			if m == nil || strings.HasPrefix(m[1], "skill://") {
				continue
			}
			t.Run(v.ID+"/"+m[1], func(t *testing.T) {
				skill, file, err := ResolveFile(catalog, v.SourceSkill, m[1])
				if err != nil {
					require.ErrorIs(t, err, ErrUnknownFile)
					assert.Contains(t, err.Error(), `did you mean "`+wantFile+`"?`)
					return
				}
				assert.Equal(t, wantSkill, skill)
				assert.Equal(t, wantFile, file)
			})
		}
	}
}

func TestResolveFileCutsAnchorAtLastHash(t *testing.T) {
	catalog := &Catalog{Skills: []Skill{{Name: "alpha", Files: []string{"SKILL.md", "notes/c#-tips.md"}}}}
	_, file, err := ResolveFile(catalog, "alpha", "notes/c#-tips.md#setup")
	require.NoError(t, err)
	assert.Equal(t, "notes/c#-tips.md", file)
}
