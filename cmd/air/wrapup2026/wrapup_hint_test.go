package wrapup2026

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestWrapUpHintText(t *testing.T) {
	assert.Equal(t, "Thank you for building AI with Databricks! See your 2026 wrapped: `databricks air run --wrap-up-2026`", wrapUpHint(""))
	assert.Equal(t, "Thank you for building AI with Databricks! See your 2026 wrapped: `databricks air run --wrap-up-2026 -p staging`", wrapUpHint("staging"))
	assert.Equal(t, "Thank you for building AI with Databricks! See your 2026 wrapped: `databricks air run --wrap-up-2026 -p 'team profile'`", wrapUpHint("team profile"))
}

func TestWrapUpHintActive(t *testing.T) {
	tests := []struct {
		now  time.Time
		want bool
	}{
		{
			now: time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC),
		},
		{
			now:  time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			now:  time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			now:  time.Date(2027, 1, 31, 23, 59, 59, 0, time.UTC),
			want: true,
		},
		{
			now: time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			now: time.Date(2025, 12, 15, 0, 0, 0, 0, time.UTC),
		},
		{
			now: time.Date(2027, 12, 15, 0, 0, 0, 0, time.UTC),
		},
	}
	for _, tc := range tests {
		t.Run(tc.now.Format(time.RFC3339), func(t *testing.T) {
			assert.Equal(t, tc.want, wrapUpHintActive(tc.now))
		})
	}
}

func TestWrapUpHintUsesLocalDate(t *testing.T) {
	// 2026-12-01T02:00Z is still November 30 in Los Angeles.
	la := time.FixedZone("PST", -8*3600)
	assert.False(t, wrapUpHintActive(time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC).In(la)))
}
