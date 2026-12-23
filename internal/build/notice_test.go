package build

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

// moduleToGitHub maps non-GitHub go.mod paths to their GitHub org/repo slug.
var moduleToGitHub = map[string]string{
	"google.golang.org/grpc":     "grpc/grpc-go",
	"google.golang.org/protobuf": "protocolbuffers/protobuf-go",
	"gopkg.in/ini.v1":            "go-ini/ini",
	"go.yaml.in/yaml/v4":         "yaml/go-yaml",
	"dario.cat/mergo":            "darccio/mergo",

	"charm.land/bubbles/v2":   "charmbracelet/bubbles",
	"charm.land/bubbletea/v2": "charmbracelet/bubbletea",
	"charm.land/cvt":          "charmbracelet/cvt",
	"charm.land/huh/v2":       "charmbracelet/huh",
	"charm.land/lipgloss/v2":  "charmbracelet/lipgloss",
}

// isNoticeExcluded reports whether a module is Databricks-owned and needs no NOTICE entry.
// The sdk-go modules match by prefix because that SDK ships one module per service.
func isNoticeExcluded(modPath string) bool {
	return modPath == "github.com/databricks/databricks-sdk-go" ||
		strings.HasPrefix(modPath, "github.com/databricks/sdk-go/")
}

// Entries required in the NOTICE file that are not go.mod dependencies.
var noticeExtra = map[string][]string{
	// Fonts embedded by cmd/air for the recap cards.
	"itfoundry/Poppins": {"OFL-1.1"},
}

// Expected order of license sections in the NOTICE file.
var expectedSectionOrder = []string{
	"Apache-2.0",
	"BSD-2-Clause",
	"BSD-3-Clause",
	"MIT",
	"OFL-1.1",
}

var headerToSPDX = map[string]string{
	"apache 2.0":     "Apache-2.0",
	"mpl 2.0":        "MPL-2.0",
	"bsd (2-clause)": "BSD-2-Clause",
	"bsd (3-clause)": "BSD-3-Clause",
	"mit":            "MIT",
	"sil ofl 1.1":    "OFL-1.1",
}

var (
	githubSlugRe    = regexp.MustCompile(`github\.com/([^/\s]+/[^/\s]+)`)
	sectionHeaderRe = regexp.MustCompile(`(?i)licensed under the (.+?) license`)
)

func githubSlugFromModule(modPath string) string {
	if slug, ok := moduleToGitHub[modPath]; ok {
		return slug
	}
	if strings.HasPrefix(modPath, "github.com/") {
		parts := strings.SplitN(modPath, "/", 4)
		if len(parts) >= 3 {
			return parts[1] + "/" + parts[2]
		}
	}
	if after, ok := strings.CutPrefix(modPath, "golang.org/x/"); ok {
		return "golang/" + after
	}
	return ""
}

// parseNoticeSections parses the NOTICE file into a map from SPDX license
// identifier to the list of GitHub org/repo slugs in that section.
// It also returns the order in which sections appear.
func parseNoticeSections(content string) (map[string][]string, []string) {
	sections := map[string][]string{}
	var order []string
	var currentSPDX string
	var block []string

	flush := func() {
		if currentSPDX != "" && len(block) > 0 {
			text := strings.Join(block, "\n")
			if m := githubSlugRe.FindStringSubmatch(text); m != nil {
				sections[currentSPDX] = append(sections[currentSPDX], m[1])
			}
		}
		block = nil
	}

	for line := range strings.SplitSeq(content, "\n") {
		if m := sectionHeaderRe.FindStringSubmatch(line); m != nil {
			flush()
			key := strings.ToLower(strings.TrimSpace(m[1]))
			if spdx, ok := headerToSPDX[key]; ok {
				currentSPDX = spdx
				order = append(order, spdx)
			}
			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.Trim(trimmed, "-—") == "" {
			flush()
			continue
		}

		if currentSPDX != "" {
			block = append(block, line)
		}
	}
	flush()

	return sections, order
}

func extractLicenseComment(r *modfile.Require) string {
	for _, c := range r.Syntax.Suffix {
		text := strings.TrimPrefix(c.Token, "//")
		text = strings.TrimSpace(text)
		if text != "indirect" {
			return text
		}
	}
	return ""
}

func TestNoticeFileCompleteness(t *testing.T) {
	goModBytes, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)
	modFile, err := modfile.Parse("../../go.mod", goModBytes, nil)
	require.NoError(t, err)

	// Build expected: license → sorted list of slugs.
	expected := map[string][]string{}
	for _, r := range modFile.Require {
		if r.Indirect || isNoticeExcluded(r.Mod.Path) {
			continue
		}
		slug := githubSlugFromModule(r.Mod.Path)
		if slug == "" {
			assert.Failf(t, r.Mod.Path, "cannot map to GitHub slug for NOTICE verification")
			continue
		}
		license := extractLicenseComment(r)
		if license == "" {
			continue // license_test.go catches missing comments
		}
		ids, _ := parseSPDXExpression(license)
		for _, id := range ids {
			expected[id] = append(expected[id], slug)
		}
	}
	for slug, licenses := range noticeExtra {
		for _, id := range licenses {
			expected[id] = append(expected[id], slug)
		}
	}
	for k := range expected {
		slices.Sort(expected[k])
	}

	// Parse NOTICE file.
	noticeBytes, err := os.ReadFile("../../NOTICE")
	require.NoError(t, err)
	actual, sectionOrder := parseNoticeSections(string(noticeBytes))
	for k := range actual {
		slices.Sort(actual[k])
	}

	// Check section order.
	assert.Equal(t, expectedSectionOrder, sectionOrder, "NOTICE section order")

	// Check entries per section.
	for _, license := range expectedSectionOrder {
		assert.Equal(t, expected[license], actual[license], "NOTICE %s section", license)
	}
}

func TestIsNoticeExcluded(t *testing.T) {
	tests := []struct {
		modPath string
		want    bool
	}{
		{
			modPath: "github.com/databricks/databricks-sdk-go",
			want:    true,
		},
		{
			modPath: "github.com/databricks/sdk-go/core",
			want:    true,
		},
		{
			// Not in go.mod: a module the SDK adds later needs no entry.
			modPath: "github.com/databricks/sdk-go/jobs",
			want:    true,
		},
		{
			// The prefix ends at a path separator, so a sibling repository still needs one.
			modPath: "github.com/databricks/sdk-go-extra",
			want:    false,
		},
		{
			modPath: "github.com/stretchr/testify",
			want:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.modPath, func(t *testing.T) {
			assert.Equal(t, tt.want, isNoticeExcluded(tt.modPath))
		})
	}
}
