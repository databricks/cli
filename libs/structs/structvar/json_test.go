package structvar_test

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJSONEscape(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: `say "hi"`, want: `say \"hi\"`},
		{in: "a\\b\nc\td\x01", want: `a\\b\nc\td\u0001`},
		{in: "R&D <b>", want: "R&D <b>"},
		{in: "line\u2028para\u2029end", want: "line\u2028para\u2029end"},
		// The text of a backslash and "u2028", not the character.
		{in: `\u2028`, want: `\\u2028`},
	}
	for _, tt := range tests {
		got := structvar.JSONEscape(tt.in)
		assert.Equal(t, tt.want, got)

		var decoded string
		require.NoError(t, json.Unmarshal([]byte(`"`+got+`"`), &decoded))
		assert.Equal(t, tt.in, decoded)
	}
}

func TestJSONStringScanner(t *testing.T) {
	doc := `{"a":"x\"y","b\\":1,"c":"`
	var scan structvar.JSONStringScanner
	assert.False(t, scan.InsideString(doc[:1]))
	assert.True(t, scan.InsideString(doc[:8]))
	assert.False(t, scan.InsideString(doc[:12]))
	assert.True(t, scan.InsideString(doc))
}
