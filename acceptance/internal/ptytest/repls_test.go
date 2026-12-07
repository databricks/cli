package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeRepls(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ACC_REPLS")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func TestLoadTextFilterAppliesOrderBeforeFileOrder(t *testing.T) {
	// The regular expression is written first, but the literal has a lower
	// Order, so it is applied first, as the harness applies it.
	path := writeRepls(t, `{"Old":"d[a-z]+","New":"[D]","Order":0,"Distinct":false}
{"Literal":"dog","New":"[X]","Order":-100}
`)
	f, err := loadTextFilter(path)
	require.NoError(t, err)
	require.NotNil(t, f)
	assert.Equal(t, "[X] cat", f("dog cat"))
}

func TestLoadTextFilterLiteralIsEscapedAsInJSON(t *testing.T) {
	// A literal with a backslash is also replaced in its JSON-escaped form,
	// as testdiff does for every literal.
	path := writeRepls(t, `{"Literal":"C:\\tmp","New":"[W]","Order":-100}`+"\n")
	f, err := loadTextFilter(path)
	require.NoError(t, err)
	assert.Equal(t, "[W] and [W]", f(`C:\tmp and C:\\tmp`))
}

// A Distinct value is numbered across the whole run, so the screen shows the same
// placeholder the report does. A lone value is indexed too, see loadTextFilter.
func TestLoadTextFilterNumbersDistinctAcrossPieces(t *testing.T) {
	path := writeRepls(t, `{"Old":"[0-9a-f]{8}","New":"[UUID]","Order":0,"Distinct":true}`+"\n")
	f, err := loadTextFilter(path)
	require.NoError(t, err)
	require.NotNil(t, f)
	assert.Equal(t, "[UUID][0]", f("aaaaaaaa"))
	assert.Equal(t, "[UUID][1] [UUID][0]", f("bbbbbbbb aaaaaaaa"))
}

// A Distinct literal has no form the harness writes, so it is refused rather than
// guessed at.
func TestLoadTextFilterRejectsDistinctLiteral(t *testing.T) {
	_, err := loadTextFilter(writeRepls(t, `{"Literal":"dog","New":"[X]","Order":-100,"Distinct":true}`+"\n"))
	assert.ErrorContains(t, err, "a Literal cannot be Distinct")
}

// No path, or a file with no replacement, is a run without replacements. A named
// file that does not exist is an error, so a typo cannot let raw values reach the
// goldens.
func TestLoadTextFilterEmptyPathOrFileMeansNoFilter(t *testing.T) {
	for _, path := range []string{"", writeRepls(t, "\n\n")} {
		f, err := loadTextFilter(path)
		require.NoError(t, err, path)
		assert.Nil(t, f, path)
	}
}

func TestLoadTextFilterRejectsBadLine(t *testing.T) {
	_, err := loadTextFilter(writeRepls(t, "not json\n"))
	assert.Error(t, err)
	_, err = loadTextFilter(writeRepls(t, `{"New":"[X]"}`+"\n"))
	assert.Error(t, err)
}

// A named file that cannot be read is an error, not a run without replacements.
func TestLoadTextFilterRejectsMissingFile(t *testing.T) {
	_, err := loadTextFilter(filepath.Join(t.TempDir(), "no-such-repls"))
	require.Error(t, err)
}
