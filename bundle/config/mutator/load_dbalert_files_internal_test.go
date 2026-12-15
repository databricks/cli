package mutator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJoinAlertFileLines(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		lines   []string
		want    string
		wantErr string
	}{
		{
			name: "neither set",
			want: "",
		},
		{
			name: "text only",
			text: "select 2",
			want: "select 2",
		},
		{
			name:  "lines only",
			lines: []string{"select 2", "from t"},
			want:  "select 2\nfrom t\n",
		},
		{
			name:  "empty text with lines",
			text:  "",
			lines: []string{"select 2"},
			want:  "select 2\n",
		},
		{
			name:  "text with empty lines",
			text:  "select 2",
			lines: []string{},
			want:  "select 2",
		},
		{
			name:    "both set",
			text:    "select 2",
			lines:   []string{"select 3"},
			wantErr: "query_text and query_lines are both set; set only one",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := joinAlertFileLines(tc.text, tc.lines, "query_text", "query_lines")
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
