package sqltext

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTrimQuery(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain",
			in:   "SELECT 1",
			want: "SELECT 1",
		},
		{
			name: "surrounding whitespace and line endings",
			in:   "\r\n  SELECT 1\r\nFROM t \r\n",
			want: "SELECT 1\r\nFROM t",
		},
		{
			name: "line ending in string kept",
			in:   "SELECT 'line1\r\nline2' AS s;\r\n",
			want: "SELECT 'line1\r\nline2' AS s",
		},
		{
			name: "line comment with Windows line ending",
			in:   "-- lead\r\nSELECT 1; -- trail\r\n",
			want: "SELECT 1",
		},
		{
			name: "line comment with bare CR keeps following statement",
			in:   "SELECT 1 -- note\rUNION ALL SELECT 2",
			want: "SELECT 1 -- note\rUNION ALL SELECT 2",
		},
		{
			name: "leading line comment with bare CR",
			in:   "-- lead\rSELECT 1",
			want: "SELECT 1",
		},
		{
			name: "inner whitespace kept",
			in:   "SELECT  1\n\n  FROM t",
			want: "SELECT  1\n\n  FROM t",
		},
		{
			name: "trailing semicolon",
			in:   "SELECT 1;",
			want: "SELECT 1",
		},
		{
			name: "trailing semicolons and whitespace",
			in:   "SELECT 1 ; ;\n",
			want: "SELECT 1",
		},
		{
			name: "semicolon in string and trailing comment",
			in:   "SELECT 'a;b' AS x; -- trail",
			want: "SELECT 'a;b' AS x",
		},
		{
			name: "leading block comment",
			in:   "/* lead */ SELECT 1;",
			want: "SELECT 1",
		},
		{
			name: "leading line comments",
			in:   "-- one\n  -- two\nSELECT 1",
			want: "SELECT 1",
		},
		{
			name: "comment marker in string",
			in:   "SELECT '-- not comment' AS s;",
			want: "SELECT '-- not comment' AS s",
		},
		{
			name: "block comment marker in double-quoted string",
			in:   `SELECT "/* x */" AS s /* trail */`,
			want: `SELECT "/* x */" AS s`,
		},
		{
			name: "comment markers in quoted identifier",
			in:   "SELECT `a;--b` FROM t;",
			want: "SELECT `a;--b` FROM t",
		},
		{
			name: "escaped quote in string",
			in:   `SELECT 'it\'s; -- x' AS s; -- c`,
			want: `SELECT 'it\'s; -- x' AS s`,
		},
		{
			name: "doubled quote in string",
			in:   "SELECT 'it''s;' AS s;",
			want: "SELECT 'it''s;' AS s",
		},
		{
			name: "doubled backtick in identifier",
			in:   "SELECT `a``;` FROM t;",
			want: "SELECT `a``;` FROM t",
		},
		{
			name: "backslash in raw string",
			in:   `SELECT r'a\' AS x; -- trail`,
			want: `SELECT r'a\' AS x`,
		},
		{
			name: "double backslash in uppercase raw string",
			in:   `SELECT R'foo\\';`,
			want: `SELECT R'foo\\'`,
		},
		{
			name: "backslash in double-quoted raw string",
			in:   `SELECT r"a\" AS x; /* trail */`,
			want: `SELECT r"a\" AS x`,
		},
		{
			name: "raw string followed by adjacent string",
			in:   `SELECT r'a''b\'' AS s; -- trailing comment`,
			want: `SELECT r'a''b\'' AS s`,
		},
		{
			name: "double-quoted raw string followed by adjacent string",
			in:   `SELECT R"a""b\"" AS s; -- c`,
			want: `SELECT R"a""b\"" AS s`,
		},
		{
			name: "raw string after operator",
			in:   `SELECT 1 FROM t WHERE x=r'a\'; -- c`,
			want: `SELECT 1 FROM t WHERE x=r'a\'`,
		},
		{
			name: "identifier ending in r before string",
			in:   `SELECT var'x\'; -- y'`,
			want: `SELECT var'x\'; -- y'`,
		},
		{
			name: "dollar-quoted string",
			in:   "SELECT $$a; -- b$$ AS x; -- end",
			want: "SELECT $$a; -- b$$ AS x",
		},
		{
			name: "tagged dollar-quoted string",
			in:   "SELECT $tag$/* not comment */;$tag$;",
			want: "SELECT $tag$/* not comment */;$tag$",
		},
		{
			name: "other tag inside tagged dollar-quoted string",
			in:   "SELECT $a$x$b$; $$ ;$a$ ;",
			want: "SELECT $a$x$b$; $$ ;$a$",
		},
		{
			name: "quotes and backslashes in dollar-quoted string",
			in:   `SELECT $$it's \$$; -- c`,
			want: `SELECT $$it's \$$`,
		},
		{
			name: "dollar sign without tag",
			in:   "SELECT ${var}, $ 1; -- c",
			want: "SELECT ${var}, $ 1",
		},
		{
			name: "unterminated dollar-quoted string",
			in:   "SELECT $$a; -- b",
			want: "SELECT $$a; -- b",
		},
		{
			name: "nested block comment",
			in:   "SELECT 1 /* a /* b */ ; */ ;",
			want: "SELECT 1",
		},
		{
			name: "inner comments and semicolons kept",
			in:   "SELECT 1 -- c\n; SELECT 2;",
			want: "SELECT 1 -- c\n; SELECT 2",
		},
		{
			name: "unterminated string",
			in:   "SELECT 'a; -- b",
			want: "SELECT 'a; -- b",
		},
		{
			name: "unterminated block comment",
			in:   "SELECT 1 /* a",
			want: "SELECT 1",
		},
		{
			name: "only a semicolon",
			in:   ";",
			want: "",
		},
		{
			name: "only a line comment",
			in:   "-- comment only",
			want: "",
		},
		{
			name: "only a block comment",
			in:   " /* x */ ",
			want: "",
		},
		{
			name: "empty",
			in:   " \n",
			want: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, TrimQuery(tc.in))
		})
	}
}
