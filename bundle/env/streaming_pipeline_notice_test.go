package env

import (
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
)

func TestStreamingPipelineNotice(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"1", true},
		{"true", true},
		{"0", false},
		{"false", false},
		{"", false},
	} {
		ctx := env.Set(t.Context(), StreamingPipelineNoticeVariable, tc.value)
		assert.Equal(t, tc.want, StreamingPipelineNotice(ctx), "value %q", tc.value)
	}
}

func TestStreamingPipelineNoticeUnset(t *testing.T) {
	assert.False(t, StreamingPipelineNotice(t.Context()))
}
