package recap2026

import (
	"image/color"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildRecapCards(t *testing.T) {
	s := defaultRecapStatsFixture()
	p := classifyPersona(&s)
	cards := buildRecapCards(&s, p)

	var slugs []string
	for i, c := range cards {
		slugs = append(slugs, c.slug)
		assert.Equal(t, cardKind(i), c.kind, c.slug)
		assert.NotEmpty(t, c.value, c.slug)
		assert.NotEmpty(t, c.subline, c.slug)
	}
	assert.Equal(t, []string{"title", "runs", "gpu-hours", "favorite-gpu", "longest-run", "peak-gpus", "persona"}, slugs)

	assert.Equal(t, "Hey Ada Lovelace, here's your", cards[0].kicker)
	assert.Equal(t, "2026", cards[0].value)
	assert.Equal(t, "RECAP", cards[0].label)
	assert.Equal(t, "1,284", cards[1].value)
	assert.Equal(t, "18,433", cards[2].value)
	assert.Equal(t, "estimated GPU hours", cards[2].label)
	assert.Equal(t, "62% of your GPU hours", cards[3].label)
	assert.Equal(t, "37h 12m", cards[4].value)
	assert.Equal(t, "llama-70b-sft-final on 64 × H100", cards[4].label)
	assert.Equal(t, "Big ideas. Complex workloads. Powerful compute.", cards[4].subline)
	assert.Equal(t, "You are a real", cards[6].kicker)
	assert.Equal(t, "Data + AI Sorcerer", cards[6].value)
	assert.Equal(t, "data-ai-sorcerer", cards[6].persona)
}

func TestCardStylesCoverEveryKind(t *testing.T) {
	for kind := cardTitle; kind <= cardPersona; kind++ {
		st, ok := cardStyles[kind]
		require.True(t, ok, "card kind %d has no style", kind)
		assert.Contains(t, []color.RGBA{colInk, colCream}, st.text, "card kind %d text must be ink or cream", kind)
	}
}

func TestBuildRecapCardsLeavesOutMissingStats(t *testing.T) {
	s := recapStats{Year: recapYear, UserDisplayName: "Ada"}
	var slugs []string
	for _, c := range buildRecapCards(&s, fallbackPersona) {
		slugs = append(slugs, c.slug)
	}
	assert.Equal(t, []string{"title", "runs", "persona"}, slugs, "unknown GPU hours get no card")
}

func TestBuildRecapCardsRunsQuipWithoutBusiestMonth(t *testing.T) {
	s := defaultRecapStatsFixture()
	s.BusiestMonth = nil
	assert.Equal(t, "Every one of them a step closer to the model you wanted.", buildRecapCards(&s, fallbackPersona)[1].subline)
}

func TestBuildRecapCardsTruncatesLongRunName(t *testing.T) {
	s := defaultRecapStatsFixture()
	s.LongestRun.Name = strings.Repeat("x", 100)
	label := buildRecapCards(&s, fallbackPersona)[4].label
	assert.True(t, strings.HasPrefix(label, strings.Repeat("x", maxCardRunNameRunes-1)+"… on "), label)
}

func TestLongestRunCopyAtOneHour(t *testing.T) {
	s := defaultRecapStatsFixture()
	s.LongestRun.DurationSeconds = 3599
	assert.Equal(t, "Big ideas on powerful compute", buildRecapCards(&s, fallbackPersona)[4].subline)
	s.LongestRun.DurationSeconds = 3600
	assert.Equal(t, "Big ideas. Complex workloads. Powerful compute.", buildRecapCards(&s, fallbackPersona)[4].subline)
}

func TestLongestRunLabel(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  longestRun
		want string
	}{
		{
			name: "no name or hardware",
		},
		{
			name: "hardware without a name",
			run:  longestRun{GPUType: "H100", GPUCount: 8},
			want: "on 8 × H100",
		},
		{
			name: "whitespace name",
			run:  longestRun{Name: " \t", GPUType: "H100", GPUCount: 8},
			want: "on 8 × H100",
		},
		{
			name: "name and hardware",
			run:  longestRun{Name: "train", GPUType: "H100", GPUCount: 8},
			want: "train on 8 × H100",
		},
		{
			name: "incomplete hardware",
			run:  longestRun{Name: "train", GPUCount: 8},
			want: "train",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, longestRunLabel(tc.run.Name, &tc.run))
		})
	}
}

func TestRecapFormatting(t *testing.T) {
	assert.Equal(t, "1,234,567", formatCount(1234567))
	assert.Equal(t, "18,433", formatGPUHours(18432.5))
	assert.Equal(t, "72h 20m", formatRunLength(260430))
	assert.Equal(t, "45s", formatRunLength(45))
	assert.Equal(t, "That's 2.1 years of GPU time, packed into one.", gpuTimeQuip(18432.5))
	assert.Equal(t, "Your GPUs say hi.", gpuTimeQuip(0.5))
	assert.Equal(t, "Your GPUs say hi.", gpuTimeQuip(23.999))
	assert.Equal(t, "That's 1 day of nonstop GPU time. Your GPUs say hi.", gpuTimeQuip(24))
	assert.Equal(t, "That's 2 days of nonstop GPU time. Your GPUs say hi.", gpuTimeQuip(38.5))
	assert.Equal(t, "One GPU, all year long. Loyalty like that is rare.", favoriteGPUQuip(1))
	assert.Equal(t, "Your pick out of all the GPU types you tried this year.", favoriteGPUQuip(3))
	assert.Equal(t, "Busiest month: March, with 1 run. You are building something huge!", runsQuip(&busiestMonth{Month: 3, Runs: 1}))
}
