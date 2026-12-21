package recap2026

import (
	"bytes"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/imageio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font"
)

// Contrast floors for text on the cards, as WCAG 2 ratios: no more than 5% of
// any line's glyph pixels may fall below the large-text floor, and its median
// must clear the normal-text floor.
const (
	minTextContrastP5     = 3.0
	minTextContrastMedian = 4.5
)

// cardSafeArea is where on-card text must land, so nothing is clipped.
var cardSafeArea = image.Rect(40, 40, cardSize-40, cardSize-40)

func TestRenderRecapCards(t *testing.T) {
	s := defaultRecapStatsFixture()
	images, err := renderRecapCards(buildRecapCards(&s, classifyPersona(&s)), recapProgress{})
	require.NoError(t, err)

	var names []string
	for _, im := range images {
		names = append(names, im.name)
		cfg, err := png.DecodeConfig(bytes.NewReader(im.png))
		require.NoError(t, err, im.name)
		assert.Equal(t, cardSize, cfg.Width, im.name)
		assert.Equal(t, cardSize, cfg.Height, im.name)
	}
	assert.Equal(t, []string{
		"01-title.png", "02-runs.png", "03-gpu-hours.png", "04-favorite-gpu.png",
		"05-longest-run.png", "06-peak-gpus.png", "07-persona.png",
	}, names)
}

// assertReadableCard checks every line of text drawn on c: it must stand out
// from the pixels behind it and, unless it sits on a rotated layer, stay
// inside the safe area.
func assertReadableCard(t *testing.T, c *canvas, label string) {
	t.Helper()
	require.NotEmpty(t, c.texts, label)
	for _, run := range c.texts {
		assert.GreaterOrEqual(t, run.p5, minTextContrastP5, "%s: %q 5th-percentile contrast", label, run.text)
		assert.GreaterOrEqual(t, run.median, minTextContrastMedian, "%s: %q median contrast", label, run.text)
		if !run.layered {
			assert.True(t, run.box.In(cardSafeArea), "%s: %q at %v is outside the safe area", label, run.text, run.box)
		}
	}
}

func TestRecapCardsAreReadableForEveryPersona(t *testing.T) {
	for _, p := range allPersonas() {
		t.Run(p.ID, func(t *testing.T) {
			s := defaultRecapStatsFixture()
			cards := buildRecapCards(&s, p)
			for i, card := range cards {
				c, err := renderRecapCard(card, i+1, len(cards))
				require.NoError(t, err)
				assertReadableCard(t, c, card.slug)
				idx := slices.IndexFunc(c.texts, func(run textRun) bool {
					return run.text == "databricks air recap2026"
				})
				require.NotEqual(t, -1, idx, "%s: missing recap command", card.slug)
				box := c.texts[idx].box
				assert.InDelta(t, cardFooterY-10, float64(box.Min.Y+box.Max.Y)/2, 1, "%s: footer command must align with the star", card.slug)
				assert.False(t, slices.ContainsFunc(c.texts, func(run textRun) bool {
					return run.text == "AI Runtime on Databricks"
				}), "%s: redundant footer", card.slug)
				assert.GreaterOrEqual(t, c.texts[idx].p5, 4.5, "%s: small footer command contrast", card.slug)
			}
		})
	}
}

func TestRecapTitleCardIsNeutral(t *testing.T) {
	s := defaultRecapStatsFixture()
	cards := buildRecapCards(&s, classifyPersona(&s))
	require.Equal(t, "Your AI Runtime highlights. Let's go.", cards[0].subline)
	c, err := renderRecapCard(cards[0], 1, len(cards))
	require.NoError(t, err)
	assertReadableCard(t, c, cards[0].slug)
	for _, run := range c.texts {
		assert.NotContains(t, run.text, "60 days")
	}
}

// allPersonas is every persona the classifier can return.
func allPersonas() []recapPersona {
	out := []recapPersona{fallbackPersona}
	for _, r := range personaRules {
		out = append(out, r.persona)
	}
	return out
}

func TestRecapCardsFitOversizedContent(t *testing.T) {
	s := defaultRecapStatsFixture()
	s.UserDisplayName = strings.Repeat("Bartholomew ", 6)
	s.TotalRuns = 9_876_543_210
	s.TotalGPUHours = new(98_765_432_109.0)
	peak := int64(1_234_567)
	s.PeakConcurrent = &peak
	s.FavoriteGPU.GPUType = "SUPERCALIFRAGILISTIC-ACCELERATOR-X9000"
	s.LongestRun = &longestRun{Name: strings.Repeat("very-long-run-name-", 6), DurationSeconds: 98765 * 3600, GPUType: "H100", GPUCount: 4096}
	p := recapPersona{
		ID: fallbackPersona.ID, Article: "an extraordinarily", Title: "Supercalifragilistic Hyperparameter Grandmaster Extraordinaire",
		Tagline: strings.Repeat("A tagline that keeps going. ", 8),
	}

	cards := buildRecapCards(&s, p)
	for i, card := range cards {
		c, err := renderRecapCard(card, i+1, len(cards))
		require.NoError(t, err, card.slug)
		assertReadableCard(t, c, card.slug)
	}
}

func TestPersonaArtCoversEveryPersona(t *testing.T) {
	for _, p := range allPersonas() {
		assert.Contains(t, personaArts, p.ID)
	}
}

func TestRecapCardsUseReadableNames(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback bool
	}{
		{
			name: "Ada Lovelace",
		},
		{
			name:     "Иван Петров",
			fallback: true,
		},
		{
			name:     "山田太郎",
			fallback: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultRecapStatsFixture()
			s.UserDisplayName = tc.name
			s.LongestRun.Name = tc.name
			cards := buildRecapCards(&s, classifyPersona(&s))
			for i, card := range cards {
				if card.kind != cardTitle && card.kind != cardLongestRun {
					continue
				}
				c, err := renderRecapCard(card, i+1, len(cards))
				require.NoError(t, err)
				assertReadableCard(t, c, card.slug)
				expected := card.label
				if card.kind == cardTitle {
					expected = card.kicker
				}
				if tc.fallback {
					expected = "on 64 × H100"
					if card.kind == cardTitle {
						expected = "Hey, here's your"
					}
				}
				assert.True(t, slices.ContainsFunc(c.texts, func(run textRun) bool { return run.text == expected }), expected)
			}
			assert.Equal(t, tc.name, s.UserDisplayName)
			assert.Equal(t, tc.name, s.LongestRun.Name)
		})
	}
}

func TestLayoutTextBoundsLinesAndWidth(t *testing.T) {
	fonts, err := loadRecapFonts()
	require.NoError(t, err)
	st := textStyle{font: fonts.display, maxSize: 200, minSize: 60, maxLines: 2, lineSpacing: 1, width: 500}
	for _, text := range []string{"", " \t\n"} {
		b, err := layoutText(text, st)
		require.NoError(t, err)
		assert.Empty(t, b.lines)
		assert.Zero(t, b.width())
		assert.Zero(t, b.height())
	}

	b, err := layoutText("short", st)
	require.NoError(t, err)
	assert.Len(t, b.lines, 1)

	b, err = layoutText(strings.Repeat("overflowing words ", 30), st)
	require.NoError(t, err)
	assert.Len(t, b.lines, 2)
	assert.True(t, strings.HasSuffix(b.lines[1], "…"), b.lines[1])
	for _, l := range b.lines {
		assert.LessOrEqual(t, font.MeasureString(b.face, l).Ceil(), st.width, l)
	}
}

func TestWrapWords(t *testing.T) {
	fonts, err := loadRecapFonts()
	require.NoError(t, err)
	face, err := imageio.NewFace(fonts.body, 40)
	require.NoError(t, err)
	defer face.Close()

	lines, ok := imageio.WrapWords(face, "one two three", cardContentW)
	assert.True(t, ok)
	assert.Equal(t, []string{"one two three"}, lines)

	lines, ok = imageio.WrapWords(face, strings.Repeat("word ", 60), cardContentW)
	assert.True(t, ok)
	assert.Greater(t, len(lines), 1)

	lines, ok = imageio.WrapWords(face, strings.Repeat("x", 200), cardContentW)
	assert.False(t, ok)

	clamped := clampLines(face, lines, 1, cardContentW)
	require.Len(t, clamped, 1)
	assert.True(t, strings.HasSuffix(clamped[0], "…"))
	assert.LessOrEqual(t, font.MeasureString(face, clamped[0]).Ceil(), cardContentW)
}

func TestContrastRatio(t *testing.T) {
	assert.InDelta(t, 21.0, contrastRatio(relativeLuminance(rgb(0xFFFFFF)), relativeLuminance(rgb(0x000000))), 0.01)
	assert.InDelta(t, 1.0, contrastRatio(relativeLuminance(colPink), relativeLuminance(colPink)), 0.001)
}
