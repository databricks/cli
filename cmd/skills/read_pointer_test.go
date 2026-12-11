package skills

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWritePointer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pointer string
		want    string
	}{
		{
			name: "no pointer writes nothing",
		},
		{
			name:    "a pointer ends with a blank line",
			pointer: "This folder is a bundle.",
			want:    "This folder is a bundle.\n\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, writePointer(&out, tc.pointer))
			assert.Equal(t, tc.want, out.String())
		})
	}
}
