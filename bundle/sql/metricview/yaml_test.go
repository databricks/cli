package metricview

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{
			name: "minimal",
			raw:  "version: 1.1\nsource: orders\n",
		},
		{
			name: "version 0.1",
			raw:  "version: 0.1\nsource: orders\nmeasures:\n  - name: m\n    expr: COUNT(1)\n",
		},
		{
			name: "version 1.0",
			raw:  "version: 1.0\nsource: orders\n",
		},
		{
			name: "fields",
			raw:  "version: \"9.9\"\nsource: orders\nfields:\n  - name: d\n    expr: d\n",
		},
		{
			name: "future version and unknown keys",
			raw:  "version: \"2.0\"\nsource: orders\nnew_section:\n  anything: [1, {a: b}]\nmeasures:\n  - name: m\n    expr: COUNT(1)\n    future_option: true\n",
		},
		{
			name: "polymorphic shapes",
			raw:  "version: 9\nsource:\n  table: orders\n  filter: x > 1\nmeasures: {m: COUNT(1)}\n",
		},
		{
			name: "shared anchor",
			raw:  "version: 1.1\nsource: orders\nbase: &b {expr: x}\nmeasures:\n  - *b\n  - *b\n",
		},
		{
			name: "dry run false",
			raw:  "version: 1.1\nsource: orders\nmaterialization:\n  dry_run: false\n",
		},
		{
			name:    "not utf-8",
			raw:     "version: 1.1\nsource: \xff\n",
			wantErr: "metric view definition is not valid UTF-8",
		},
		{
			name:    "empty",
			raw:     "",
			wantErr: "metric view definition is empty",
		},
		{
			name:    "comment only",
			raw:     "# nothing here\n",
			wantErr: "metric view definition is empty",
		},
		{
			name:    "null document",
			raw:     "~\n",
			wantErr: "metric view definition is empty",
		},
		{
			name:    "multiple documents",
			raw:     "version: 1.1\n---\nversion: 1.1\n",
			wantErr: "metric view definition must be a single YAML document",
		},
		{
			name:    "sequence root",
			raw:     "- version: 1.1\n",
			wantErr: "line 1: metric view definition must be a mapping",
		},
		{
			name:    "scalar root",
			raw:     "orders\n",
			wantErr: "line 1: metric view definition must be a mapping",
		},
		{
			name:    "syntax error",
			raw:     "version: [1.1\n",
			wantErr: "parse metric view definition:",
		},
		{
			name:    "duplicate top-level key",
			raw:     "version: 1.1\nsource: a\nsource: b\n",
			wantErr: `line 3: duplicate key "source"`,
		},
		{
			name:    "duplicate nested key",
			raw:     "version: 1.1\nsource: a\nmeasures:\n  - name: m\n    expr: x\n    expr: y\n",
			wantErr: `line 6: duplicate key "expr"`,
		},
		{
			name:    "duplicate key in unknown section",
			raw:     "version: 1.1\nsource: a\nfuture:\n  deep:\n    k: 1\n    k: 2\n",
			wantErr: `line 6: duplicate key "k"`,
		},
		{
			name:    "duplicate key through alias",
			raw:     "version: 1.1\nk: &k source\nsource: a\n*k : b\n",
			wantErr: `duplicate key "source"`,
		},
		{
			name:    "merge key",
			raw:     "version: 1.1\nbase: &b {source: a}\nview:\n  <<: *b\n",
			wantErr: "line 4: merge keys are not supported",
		},
		{
			name:    "cyclic alias",
			raw:     "version: 1.1\nsource: a\nloop: &l\n  - *l\n",
			wantErr: `line 4: cyclic alias "l"`,
		},
		{
			name:    "collection key",
			raw:     "version: 1.1\n? [a, b]\n: c\n",
			wantErr: "line 2: mapping keys must be scalars",
		},
		{
			name:    "duplicate boolean key spellings",
			raw:     "version: 1.1\nfuture:\n  true: a\n  True: b\n",
			wantErr: `line 4: duplicate key "True"`,
		},
		{
			name:    "duplicate null key spellings",
			raw:     "version: 1.1\nfuture:\n  null: a\n  ~: b\n",
			wantErr: `line 4: duplicate key "~"`,
		},
		{
			name:    "fields and dimensions",
			raw:     "version: 1.1\nsource: orders\ndimensions:\n  - name: a\n    expr: a\nfields:\n  - name: b\n    expr: b\n",
			wantErr: `line 6: "fields" and "dimensions" cannot both be set`,
		},
		{
			name:    "fields and dimensions in a materialized view",
			raw:     "version: 1.1\nsource: orders\nmaterialization:\n  materialized_views:\n    - name: mv\n      dimensions: [a]\n      fields: [b]\n",
			wantErr: `line 7: "fields" and "dimensions" cannot both be set`,
		},
		{
			name:    "dry run true",
			raw:     "version: 1.1\nsource: orders\nmaterialization:\n  dry_run: true\n",
			wantErr: "materialization.dry_run is supported only for temporary metric views",
		},
		{
			name:    "dry run True",
			raw:     "version: 1.1\nsource: orders\nmaterialization:\n  dry_run: True\n",
			wantErr: "materialization.dry_run is supported only for temporary metric views",
		},
		{
			name:    "dry run quoted true",
			raw:     "version: 1.1\nsource: orders\nmaterialization:\n  dry_run: \"true\"\n",
			wantErr: "materialization.dry_run is supported only for temporary metric views",
		},
		{
			name:    "dry run quoted True",
			raw:     "version: 1.1\nsource: orders\nmaterialization:\n  dry_run: \"True\"\n",
			wantErr: "materialization.dry_run is supported only for temporary metric views",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.raw)
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

// aliasBomb returns a definition whose anchors each alias the previous one
// eight times, so that it expands exponentially with levels.
func aliasBomb(levels int) string {
	var b strings.Builder
	b.WriteString("version: 1.1\na0: &a0 [" + strings.Repeat("x, ", 7) + "x]\n")
	for i := 1; i < levels; i++ {
		prev := "*a" + strconv.Itoa(i-1)
		b.WriteString("a" + strconv.Itoa(i) + ": &a" + strconv.Itoa(i) + " [" + strings.Repeat(prev+", ", 7) + prev + "]\n")
	}
	return b.String()
}

// Validation and the tree builder enforce the same bound on alias
// expansion, so that a definition that validates can be compared.
func TestAliasExpansionBound(t *testing.T) {
	raw := aliasBomb(10)
	const want = "metric view definition is too large after alias expansion"
	assert.EqualError(t, Validate(raw), want)
	_, err := parseTree(raw)
	assert.EqualError(t, err, want)
	_, _, _, err = ExtractTopLevelComment(raw)
	assert.EqualError(t, err, want)

	// Six levels expand to about 385,000 nodes, below the bound.
	raw = aliasBomb(6)
	require.NoError(t, Validate(raw))
	_, err = parseTree(raw)
	assert.NoError(t, err)
}

// The checker counts the nodes that alias expansion creates, with each alias
// counted as a node of its own.
func TestCheckTreeSize(t *testing.T) {
	_, root, err := parseYAMLDocument("a: &x [1, 2]\nb: *x\nc: {d: *x}\n")
	require.NoError(t, err)
	c := yamlChecker{
		active: map[*yaml.Node]bool{},
		size:   map[*yaml.Node]int{},
	}
	size, err := c.check(root)
	require.NoError(t, err)
	// The root, the list and its items (3), the alias in b and its expansion
	// (4), and c with its alias and expansion (5).
	assert.Equal(t, 13, size)
}

func TestExtractTopLevelComment(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		wantComment  string
		wantHas      bool
		wantStripped string
		wantErr      string
	}{
		{
			name:         "absent",
			raw:          "version: 1.1\nsource:   orders # kept verbatim\n",
			wantStripped: "version: 1.1\nsource:   orders # kept verbatim\n",
		},
		{
			name:         "present",
			raw:          "# Header\nversion: \"1.1\"\ncomment: Orders view\nsource: orders # inline\nfuture:\n  comment: nested comments stay\n",
			wantComment:  "Orders view",
			wantHas:      true,
			wantStripped: "# Header\nversion: \"1.1\"\nsource: orders # inline\nfuture:\n  comment: nested comments stay\n",
		},
		{
			name:         "block scalar",
			raw:          "version: 1.1\ncomment: |\n  line one\n  line two\nsource: orders\n",
			wantComment:  "line one\nline two\n",
			wantHas:      true,
			wantStripped: "version: 1.1\nsource: orders\n",
		},
		{
			name:         "null",
			raw:          "version: 1.1\ncomment:\nsource: orders\n",
			wantHas:      true,
			wantStripped: "version: 1.1\nsource: orders\n",
		},
		{
			name:         "first key keeps the document comment",
			raw:          "# Header\ncomment: Orders\nversion: \"1.1\"\nsource: orders\n",
			wantComment:  "Orders",
			wantHas:      true,
			wantStripped: "# Header\nversion: \"1.1\"\nsource: orders\n",
		},
		{
			name:         "anchored comment is inlined into its aliases",
			raw:          "version: 1.1\ncomment: &c Orders\nsource: orders\nfuture: *c\n",
			wantComment:  "Orders",
			wantHas:      true,
			wantStripped: "version: 1.1\nsource: orders\nfuture: Orders\n",
		},
		{
			name:         "aliased comment",
			raw:          "version: 1.1\nfuture: &c Orders\ncomment: *c\nsource: orders\n",
			wantComment:  "Orders",
			wantHas:      true,
			wantStripped: "version: 1.1\nfuture: &c Orders\nsource: orders\n",
		},
		{
			name:    "list",
			raw:     "version: 1.1\ncomment: [a]\n",
			wantErr: "line 2: comment must be a string",
		},
		{
			name:    "number",
			raw:     "version: 1.1\ncomment: 123\n",
			wantErr: "line 2: comment must be a string",
		},
		{
			name:    "boolean",
			raw:     "version: 1.1\ncomment: true\n",
			wantErr: "line 2: comment must be a string",
		},
		{
			name:    "invalid",
			raw:     "- a\n",
			wantErr: "metric view definition must be a mapping",
		},
		{
			name:    "duplicate key",
			raw:     "version: 1.1\ncomment: a\ncomment: b\n",
			wantErr: `line 3: duplicate key "comment"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			comment, has, stripped, err := ExtractTopLevelComment(tc.raw)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantComment, comment)
			assert.Equal(t, tc.wantHas, has)
			assert.Equal(t, tc.wantStripped, stripped)
		})
	}
}

func TestVersion(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "quoted",
			raw:  "version: \"1.1\"\n",
			want: "1.1",
		},
		{
			name: "float 1.0 keeps its spelling",
			raw:  "version: 1.0\n",
			want: "1.0",
		},
		{
			name: "float 0.1",
			raw:  "version: 0.1\n",
			want: "0.1",
		},
		{
			name: "unquoted future",
			raw:  "version: 9.9\n",
			want: "9.9",
		},
		{
			name: "future",
			raw:  "version: '2.0'\n",
			want: "2.0",
		},
		{
			name: "absent",
			raw:  "source: orders\n",
			want: "",
		},
		{
			name: "empty",
			raw:  "version:\n",
			want: "",
		},
		{
			name: "null",
			raw:  "version: ~\n",
			want: "",
		},
		{
			name: "not a scalar",
			raw:  "version: [1]\n",
			want: "",
		},
		{
			name: "invalid",
			raw:  "- 1.1\n",
			want: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Version(tc.raw))
		})
	}
}

func TestCRLFCommentsPreservedWithoutBlankLines(t *testing.T) {
	crlf := "# top comment\r\nversion: 1.1\r\ncomment: Orders\r\n# mid comment\r\nsource: orders\r\n"
	comment, hasComment, stripped, err := ExtractTopLevelComment(crlf)
	require.NoError(t, err)
	assert.True(t, hasComment)
	assert.Equal(t, "Orders", comment)
	assert.Equal(t, "# top comment\nversion: 1.1\n# mid comment\nsource: orders\n", stripped)

	encoded, err := EncodeForDollarQuote(crlf)
	require.NoError(t, err)
	assert.Equal(t, "$$\n# top comment\nversion: 1.1\ncomment: Orders\n# mid comment\nsource: orders\n$$", encoded)
}

func TestRemovedColumnComments(t *testing.T) {
	const remote = `version: "1.1"
dimensions:
  - name: Region
    expr: region
    comment: Sales region
  - name: kept
    expr: k
    comment: Kept
  - name: dropped
    expr: d
    comment: Gone with the column
  - expr: unnamed
    comment: Unnamed
measures:
  - name: total
    expr: SUM(x)
    comment: Total
  - name: plain
    expr: COUNT(1)
`
	tests := []struct {
		name    string
		desired string
		want    []string
	}{
		{
			name:    "removed and emptied comments",
			desired: "version: \"1.1\"\nfields:\n  - name: region\n    expr: region\n  - name: kept\n    expr: k\n    comment: Kept\nmeasures:\n  - name: total\n    expr: SUM(x)\n    comment: \"\"\n  - name: plain\n    expr: COUNT(1)\n",
			want:    []string{"region", "total"},
		},
		{
			name:    "nothing removed",
			desired: remote,
		},
		{
			name:    "version 1.0",
			desired: "version: 1.0\nmeasures:\n  - name: total\n    expr: SUM(x)\n",
		},
		{
			name:    "version 0.1",
			desired: "version: 0.1\nmeasures:\n  - name: total\n    expr: SUM(x)\n",
		},
		{
			name:    "trailing space in column name",
			desired: "version: \"1.1\"\nmeasures:\n  - name: \"total \"\n    expr: SUM(x)\n",
			want:    []string{"total "},
		},
		{
			name:    "future version",
			desired: "version: \"2.0\"\nmeasures:\n  - name: TOTAL\n    expr: SUM(x)\n",
			want:    []string{"TOTAL"},
		},
		{
			name:    "invalid desired",
			desired: "- a\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, RemovedColumnComments(remote, tc.desired))
		})
	}
	assert.Nil(t, RemovedColumnComments("- a\n", remote))
}

func TestEncodeForDollarQuote(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{
			name:  "dollar quote",
			value: "SELECT '$$' AS a",
		},
		{
			name:  "single dollar",
			value: "costs $5",
		},
		{
			name:  "escaped dollar",
			value: `a \$ b \\$$ c`,
		},
		{
			name:  "unicode escape text",
			value: `$ and \\u0024`,
		},
		{
			name:  "multiline",
			value: "SELECT *\nFROM t\nWHERE a = '$$'\n  AND b = '$'",
		},
		{
			name:  "long line",
			value: strings.Repeat("price in $$ and ", 20),
		},
		{
			name:  "quotes and backticks",
			value: "SELECT `a$b`, 'it''s $$' FROM `c`.`d`",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := "version: \"1.1\"\n" +
				"source: " + yamlQuote(tc.value) + "\n" +
				yamlQuote("key "+tc.value) + ": value\n" +
				"future:\n  - " + yamlQuote(tc.value) + "\n" +
				"measures:\n  - name: total\n    expr: |\n      " + strings.ReplaceAll(tc.value, "\n", "\n      ") + "\n"
			body, err := EncodeForDollarQuote(raw)
			require.NoError(t, err)

			require.True(t, strings.HasPrefix(body, "$$\n"))
			require.True(t, strings.HasSuffix(body, "$$"))
			inner := body[len("$$\n") : len(body)-len("$$")]
			assert.NotContains(t, inner, "$")

			want, err := parseTree(raw)
			require.NoError(t, err)
			got, err := parseTree(inner)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

// yamlQuote returns s as a double-quoted YAML scalar.
func yamlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// Anchors and tags are written as is; only scalars and comments have their
// dollar signs escaped.
func TestEncodeForDollarQuoteKeepsAnchorsAndTags(t *testing.T) {
	raw := "version: \"1.1\" # costs $$5\nfuture: &a$ !foo$bar x\nother: *a$\nsource: \"$$\"\n"
	body, err := EncodeForDollarQuote(raw)
	require.NoError(t, err)
	inner := body[len("$$\n") : len(body)-len("$$")]
	assert.NotContains(t, inner, "$$")
	assert.Contains(t, inner, "&a$ !foo$bar")
	assert.Contains(t, inner, "*a$")
	assert.Contains(t, inner, `# costs \u0024\u00245`)
	assert.Contains(t, inner, `source: "\u0024\u0024"`)

	var got, want yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(inner), &got))
	require.NoError(t, yaml.Unmarshal([]byte(raw), &want))
	future := got.Content[0].Content[3]
	assert.Equal(t, "a$", future.Anchor)
	assert.Equal(t, "!foo$bar", future.Tag)
	assert.Equal(t, "x", resolveAlias(got.Content[0].Content[5]).Value)
	assert.Equal(t, "$$", got.Content[0].Content[7].Value)
}

func TestEncodeForDollarQuoteRejectsDoubleDollar(t *testing.T) {
	_, err := EncodeForDollarQuote("version: 1.1\nfuture: &a$$ x\nother: *a$$\n")
	assert.EqualError(t, err, `line 2: anchor "a$$" must not contain "$$"`)
	_, err = EncodeForDollarQuote("version: 1.1\nfuture: !a$$ x\n")
	assert.EqualError(t, err, `line 2: tag "!a$$" must not contain "$$"`)
}

// The placeholder for an escaped dollar sign is a character the definition
// does not hold.
func TestEncodeForDollarQuoteAvoidsPlaceholderClash(t *testing.T) {
	raw := "version: \"1.1\"\nsource: \"\ue000 costs $ \ue001\"\n"
	body, err := EncodeForDollarQuote(raw)
	require.NoError(t, err)
	inner := body[len("$$\n") : len(body)-len("$$")]
	want, err := parseTree(raw)
	require.NoError(t, err)
	got, err := parseTree(inner)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestEncodeForDollarQuoteKeepsLayout(t *testing.T) {
	raw := "# Orders\nversion: 1.1 # unquoted\nsource: orders\nunknown:\n  - {a: 1}\n"
	body, err := EncodeForDollarQuote(raw)
	require.NoError(t, err)
	assert.Equal(t, "$$\n"+raw+"$$", body)

	_, err = EncodeForDollarQuote("a: 1\n---\nb: 2\n")
	assert.ErrorContains(t, err, "single YAML document")
}

func TestWithEmptyColumnComments(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "existing and missing comments",
			raw:  "version: 1.1\nmeasures:\n  - name: A\n    expr: x\n    comment: Old\n  - name: b\n    expr: y\n  - name: c\n    expr: z\n    comment: Kept\n",
			want: "version: 1.1\nmeasures:\n  - name: A\n    expr: x\n    comment: \"\"\n  - name: b\n    expr: y\n    comment: \"\"\n  - name: c\n    expr: z\n    comment: Kept\n",
		},
		{
			name: "aliased column is copied",
			raw:  "version: 1.1\nfuture: &m\n  name: a\n  expr: x\n  comment: Old\nmeasures:\n  - *m\n",
			want: "version: 1.1\nfuture: &m\n  name: a\n  expr: x\n  comment: Old\nmeasures:\n  - name: a\n    expr: x\n    comment: \"\"\n",
		},
		{
			name: "anchored column is copied into its aliases",
			raw:  "version: 1.1\nmeasures:\n  - &m\n    name: a\n    expr: x\n    comment: Old\nfuture: *m\n",
			want: "version: 1.1\nmeasures:\n  - &m\n    name: a\n    expr: x\n    comment: \"\"\nfuture:\n  name: a\n  expr: x\n  comment: Old\n",
		},
		{
			name: "aliased list is copied",
			raw:  "version: 1.1\nfuture: &l\n  - name: a\n    expr: x\n    comment: Old\nmeasures: *l\n",
			want: "version: 1.1\nfuture: &l\n  - name: a\n    expr: x\n    comment: Old\nmeasures:\n  - name: a\n    expr: x\n    comment: \"\"\n",
		},
		{
			name: "anchored comment is copied into its aliases",
			raw:  "version: 1.1\nmeasures:\n  - name: a\n    expr: x\n    comment: &c Old\nfuture: *c\n",
			want: "version: 1.1\nmeasures:\n  - name: a\n    expr: x\n    comment: \"\"\nfuture: Old\n",
		},
		{
			name: "version without column comments is unchanged",
			raw:  "version: 1.0\nmeasures:\n  - name: a\n    expr: x\n",
			want: "version: 1.0\nmeasures:\n  - name: a\n    expr: x\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := WithEmptyColumnComments(tc.raw, []string{"a", "B"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.NoError(t, Validate(got))
		})
	}
}

func TestWithEmptyColumnCommentsWithoutColumns(t *testing.T) {
	raw := "# kept as written\nversion: 1.1\nmeasures:\n  - name: a\n    expr: x\n    comment: Old\n"
	got, err := WithEmptyColumnComments(raw, nil)
	require.NoError(t, err)
	assert.Equal(t, raw, got)
}

func TestWithEmptyColumnCommentsRejectsInvalid(t *testing.T) {
	_, err := WithEmptyColumnComments("[]", []string{"a"})
	assert.ErrorContains(t, err, "must be a mapping")
}

func TestEqual(t *testing.T) {
	tests := []struct {
		name   string
		local  string
		remote string
		opts   EqualOptions
		want   bool
	}{
		{
			name:   "identical",
			local:  "version: 1.1\nsource: orders\n",
			remote: "version: 1.1\nsource: orders\n",
			want:   true,
		},
		{
			name:   "layout differences",
			local:  "version: 1.1\nsource: orders\nmeasures: [{name: m, expr: COUNT(1)}]\n",
			remote: "measures:\n    - expr: COUNT(1)\n      name: m\nsource: 'orders'\nversion: \"1.1\"\n",
			want:   true,
		},
		{
			name:   "version spelled as float and string",
			local:  "version: 1.0\nsource: orders\n",
			remote: "version: \"1.0\"\nsource: orders\n",
			want:   true,
		},
		{
			name:   "version 0.1",
			local:  "version: 0.1\nsource: orders\n",
			remote: "version: '0.1'\nsource: orders\n",
			want:   true,
		},
		{
			name:   "different version",
			local:  "version: 1.1\nsource: orders\n",
			remote: "version: 9.9\nsource: orders\n",
			want:   false,
		},
		{
			name:   "unknown boolean versus string",
			local:  "version: 1.1\nfuture_field: true\n",
			remote: "version: 1.1\nfuture_field: \"true\"\n",
			want:   false,
		},
		{
			name:   "unknown number versus string",
			local:  "version: 1.1\nfuture_field: 1.1\n",
			remote: "version: 1.1\nfuture_field: \"1.1\"\n",
			want:   false,
		},
		{
			name:   "unknown empty list versus omitted",
			local:  "version: 1.1\nfuture_field: []\n",
			remote: "version: 1.1\n",
			want:   false,
		},
		{
			name:   "unknown null versus omitted",
			local:  "version: 1.1\nfuture_field: null\n",
			remote: "version: 1.1\n",
			want:   false,
		},
		{
			name:   "unknown empty string versus omitted",
			local:  "version: 1.1\nfuture_field: \"\"\n",
			remote: "version: 1.1\n",
			want:   false,
		},
		{
			name:   "unknown trailing whitespace kept",
			local:  "version: 1.1\nfuture_field: \"a \"\n",
			remote: "version: 1.1\nfuture_field: a\n",
			want:   false,
		},
		{
			name:   "unknown column field empty value kept",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    future_field: []\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n",
			want:   false,
		},
		{
			name:   "unknown materialization field passes through",
			local:  "version: 1.1\nmaterialization:\n  future_feature:\n    every: 1 hour 30 minutes\n",
			remote: "version: 1.1\nmaterialization:\n  future_feature:\n    every: 1 hour 30 minutes\n",
			want:   true,
		},
		{
			name:   "unknown materialization field is not normalized",
			local:  "version: 1.1\nmaterialization:\n  future_feature:\n    every: 1 hour 30 minutes\n",
			remote: "version: 1.1\nmaterialization:\n  future_feature:\n    every: 90 MINUTES\n",
			want:   false,
		},
		{
			name:   "number in text field",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: 1\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: \"1\"\n",
			want:   true,
		},
		{
			name:   "boolean key spellings",
			local:  "version: 1.1\nfuture_field: {True: a}\n",
			remote: "version: 1.1\nfuture_field: {true: a}\n",
			want:   true,
		},
		{
			name:   "unknown key kept",
			local:  "version: 1.1\nsource: orders\nfuture: {a: 1}\n",
			remote: "version: 1.1\nsource: orders\nfuture: {a: 1}\n",
			want:   true,
		},
		{
			name:   "unknown key added",
			local:  "version: 1.1\nsource: orders\nfuture: {a: 1}\n",
			remote: "version: 1.1\nsource: orders\n",
			want:   false,
		},
		{
			name:   "unknown key changed",
			local:  "version: 1.1\nsource: orders\nfuture: {a: 1}\n",
			remote: "version: 1.1\nsource: orders\nfuture: {a: 2}\n",
			want:   false,
		},
		{
			name:   "unknown nested column key changed",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    new_option: [a, b]\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    new_option: [b, a]\n",
			want:   false,
		},
		{
			name:   "polymorphic future shape",
			local:  "version: \"2.0\"\nsource: {table: orders}\nmeasures: {m: {expr: x}}\n",
			remote: "version: \"2.0\"\nsource:\n  table: orders\nmeasures:\n  m:\n    expr: x\n",
			want:   true,
		},
		{
			name:   "polymorphic window is compared as written",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window: trailing\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window: TRAILING\n",
			want:   false,
		},
		{
			name:   "aliases resolved",
			local:  "version: 1.1\nbase: &e SUM(x)\nmeasures:\n  - name: m\n    expr: *e\n",
			remote: "version: 1.1\nbase: SUM(x)\nmeasures:\n  - name: m\n    expr: SUM(x)\n",
			want:   true,
		},
		{
			name:   "fields renamed to dimensions",
			local:  "version: 9.9\nfields:\n  - name: d\n    expr: d\n",
			remote: "version: 9.9\ndimensions:\n  - name: d\n    expr: d\n",
			want:   true,
		},
		{
			name:   "fields columns normalized",
			local:  "version: 9.9\nfields:\n  - name: d\n    expr: \"d  \"\n    synonyms: []\n",
			remote: "version: 9.9\ndimensions:\n  - name: d\n    expr: d\n",
			want:   true,
		},
		{
			name:   "empty fields dropped before the rename",
			local:  "version: 9.9\nfields: []\ndimensions:\n  - name: d\n    expr: d\n",
			remote: "version: 9.9\ndimensions:\n  - name: d\n    expr: d\n",
			want:   true,
		},
		{
			name:   "fields in materialized views",
			local:  "version: 9.9\nmaterialization:\n  materialized_views:\n    - name: mv\n      type: aggregated\n      fields: [d]\n",
			remote: "version: 9.9\nmaterialization:\n  materialized_views:\n    - name: mv\n      type: aggregated\n      dimensions: [d]\n",
			want:   true,
		},
		{
			name:   "top-level comment differs",
			local:  "version: 1.1\ncomment: a\n",
			remote: "version: 1.1\ncomment: b\n",
			want:   false,
		},
		{
			name:   "top-level comment ignored",
			local:  "version: 1.1\ncomment: a\n",
			remote: "version: 1.1\n",
			opts: EqualOptions{
				IgnoreTopLevelComment: true,
			},
			want: true,
		},
		{
			name:   "column comment ignored",
			local:  "version: 1.1\nfields:\n  - name: d\n    expr: d\n    comment: x\nmeasures:\n  - name: m\n    expr: y\n",
			remote: "version: 1.1\ndimensions:\n  - name: d\n    expr: d\nmeasures:\n  - name: m\n    expr: y\n    comment: z\n",
			opts: EqualOptions{
				IgnoreColumnComments: true,
			},
			want: true,
		},
		{
			name:   "column comment differs",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: y\n    comment: x\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: y\n",
			want:   false,
		},
		{
			name:   "trailing whitespace per line",
			local:  "version: 1.1\nsource: \"SELECT 1   \\nFROM t\\t\\n\\n\"\nmeasures:\n  - name: m\n    expr: |\n      SUM(x)\n\n",
			remote: "version: 1.1\nsource: \"SELECT 1\\nFROM t\"\nmeasures:\n  - name: m\n    expr: SUM(x)\n",
			want:   true,
		},
		{
			name:   "leading whitespace kept",
			local:  "version: 1.1\nsource: \"  orders\"\n",
			remote: "version: 1.1\nsource: orders\n",
			want:   false,
		},
		{
			name:   "non-ascii whitespace kept",
			local:  "version: 1.1\nsource: \"orders\u00a0\"\n",
			remote: "version: 1.1\nsource: orders\n",
			want:   false,
		},
		{
			name:   "parameter name is verbatim",
			local:  "version: 1.1\nparameters:\n  - name: \"p \"\n    data_type: INT\n",
			remote: "version: 1.1\nparameters:\n  - name: p\n    data_type: INT\n",
			want:   false,
		},
		{
			name:   "materialized view parameter name is verbatim",
			local:  "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      parameters:\n        - name: \"p \"\n          values: [1]\n",
			remote: "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      parameters:\n        - name: p\n          values: [1]\n",
			want:   false,
		},
		{
			name:   "empty values dropped",
			local:  "version: 1.1\nsource: orders\nfilter: \"\"\njoins: []\ncomment:\nmeasures:\n  - name: m\n    expr: x\n    synonyms: []\n    comment: \"  \"\n",
			remote: "version: 1.1\nsource: orders\nmeasures:\n  - name: m\n    expr: x\n",
			want:   true,
		},
		{
			name:   "empty mapping kept",
			local:  "version: 1.1\nsource: orders\nfuture: {}\n",
			remote: "version: 1.1\nsource: orders\n",
			want:   false,
		},
		{
			name:   "null list items kept",
			local:  "version: 1.1\nfuture: [a, null]\n",
			remote: "version: 1.1\nfuture: [a]\n",
			want:   false,
		},
		{
			name:   "boolean spelling",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    hidden: True\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    hidden: true\n",
			want:   true,
		},
		{
			name:   "window semiadditive defaults to last",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n        semiadditive: last\n",
			want:   true,
		},
		{
			name:   "window semiadditive lowercased",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n        semiadditive: FIRST\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n        semiadditive: first\n",
			want:   true,
		},
		{
			name:   "window semiadditive differs",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n        semiadditive: first\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n",
			want:   false,
		},
		{
			name:   "window range and offset",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: TRAILING  03 DAYS\n        offset: -01 MONTH\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: trailing 3 days\n        offset: -1 month\n        semiadditive: last\n",
			want:   true,
		},
		{
			name:   "window offset keeps parameter casing",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: trailing LookBack day\n        offset: LookBack DAY\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: trailing lookback day\n        offset: LookBack day\n",
			want:   true,
		},
		{
			name:   "window offset parameter casing differs",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n        offset: LookBack day\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    window:\n      - order: d\n        range: current\n        offset: lookback day\n",
			want:   false,
		},
		{
			name:   "format casing",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    format:\n      type: CURRENCY\n      currency_code: usd \n      abbreviation: COMPACT\n      decimal_places:\n        type: MAX\n        places: 2\n      hide_group_separator: false\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    format:\n      type: currency\n      currency_code: USD\n      abbreviation: compact\n      decimal_places:\n        type: max\n        places: 2\n      hide_group_separator: false\n",
			want:   true,
		},
		{
			name:   "format hide_group_separator false is kept",
			local:  "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    format:\n      type: number\n      hide_group_separator: false\n",
			remote: "version: 1.1\nmeasures:\n  - name: m\n    expr: x\n    format:\n      type: number\n",
			want:   false,
		},
		{
			name:   "date format casing",
			local:  "version: 1.1\ndimensions:\n  - name: d\n    expr: d\n    format:\n      type: date_time\n      date_format: YEAR_MONTH_DAY\n      time_format: LOCALE_SHORT_TIME\n",
			remote: "version: 1.1\ndimensions:\n  - name: d\n    expr: d\n    format:\n      type: date_time\n      date_format: year_month_day\n      time_format: locale_short_time\n",
			want:   true,
		},
		{
			name:   "format mapping null value kept",
			local:  "version: 1.1\ndimensions:\n  - name: d\n    expr: d\n    format:\n      type: display_value\n      mappings:\n        - value: null\n          display_value: None\n",
			remote: "version: 1.1\ndimensions:\n  - name: d\n    expr: d\n    format:\n      type: display_value\n      mappings:\n        - display_value: None\n",
			want:   false,
		},
		{
			name:   "join cardinality and rely",
			local:  "version: 1.1\njoins:\n  - name: a\n    source: t\n    on: x\n    cardinality: MANY_TO_ONE\n    rely:\n      at_most_one_match: false\n    joins:\n      - name: b\n        source: u\n        on: y\n        cardinality: ONE_TO_ONE\n        rely: {at_most_one_match: False}\n",
			remote: "version: 1.1\njoins:\n  - name: a\n    source: t\n    on: x\n    cardinality: many_to_one\n    joins:\n      - name: b\n        source: u\n        on: y\n        cardinality: one_to_one\n",
			want:   true,
		},
		{
			name:   "join rely true kept",
			local:  "version: 1.1\njoins:\n  - name: a\n    source: t\n    on: x\n    rely: {at_most_one_match: true}\n",
			remote: "version: 1.1\njoins:\n  - name: a\n    source: t\n    on: x\n",
			want:   false,
		},
		{
			name:   "materialization",
			local:  "version: 1.1\nmaterialization:\n  schedule: every 5 day\n  mode: RELAXED\n  dry_run: false\n  materialized_views:\n    - name: mv\n      type: AGGREGATED\n      refresh_policy: \"  INCREMENTAL   Or FULL \"\n      cluster_by:\n        auto: false\n",
			remote: "version: 1.1\nmaterialization:\n  schedule: EVERY 5 DAYS\n  mode: relaxed\n  materialized_views:\n    - name: mv\n      type: aggregated\n      refresh_policy: incremental or full\n",
			want:   true,
		},
		{
			name:   "materialization cluster_by columns kept",
			local:  "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      cluster_by:\n        auto: false\n        cols: [a]\n",
			remote: "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      cluster_by:\n        cols: [a]\n",
			want:   true,
		},
		{
			name:   "cron schedule",
			local:  "version: 1.1\nmaterialization:\n  schedule: \"cron   '0 0 * * *'  at  time  zone  America/Los_Angeles\"\n",
			remote: "version: 1.1\nmaterialization:\n  schedule: CRON '0 0 * * *' AT TIME ZONE America/Los_Angeles\n",
			want:   true,
		},
		{
			name:   "parameter default absent versus null",
			local:  "version: 1.1\nparameters:\n  - name: p\n    data_type: INT\n",
			remote: "version: 1.1\nparameters:\n  - name: p\n    data_type: INT\n    default: null\n",
			want:   false,
		},
		{
			name:   "parameter default null versus expression",
			local:  "version: 1.1\nparameters:\n  - name: p\n    data_type: STRING\n    default: null\n",
			remote: "version: 1.1\nparameters:\n  - name: p\n    data_type: STRING\n    default: \"null\"\n",
			want:   false,
		},
		{
			name:   "parameter default null kept",
			local:  "version: 1.1\nparameters:\n  - name: p\n    data_type: INT\n    default: ~\n",
			remote: "version: 1.1\nparameters:\n  - name: p\n    data_type: INT\n    default: null\n",
			want:   true,
		},
		{
			name:   "materialized view pinned null value kept",
			local:  "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      parameters:\n        - name: p\n          values: [null]\n",
			remote: "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      parameters:\n        - name: p\n          values: []\n",
			want:   false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Equal(tc.local, tc.remote, tc.opts)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			got, err = Equal(tc.remote, tc.local, tc.opts)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got, "comparison is not symmetric")
		})
	}
}

func TestEqualParameterDefaults(t *testing.T) {
	tests := []struct {
		local  string
		remote string
		want   bool
	}{
		{
			local:  "10.50",
			remote: "10.5",
			want:   true,
		},
		{
			local:  "1e5",
			remote: "100000.0",
			want:   true,
		},
		{
			local:  "-0.50",
			remote: "-0.5",
			want:   true,
		},
		{
			local:  ".5",
			remote: "0.5",
			want:   true,
		},
		{
			local:  "0.00",
			remote: "-0.0",
			want:   false,
		},
		{
			local:  `"'10.50'"`,
			remote: "10.5",
			want:   false,
		},
		{
			local:  "010",
			remote: "10",
			want:   false,
		},
		{
			local:  "10",
			remote: "10.0",
			want:   false,
		},
		{
			local:  "10",
			remote: "10",
			want:   true,
		},
		{
			local:  "current_date()",
			remote: "current_date()",
			want:   true,
		},
		{
			local:  "\"10.50\"",
			remote: "10.5",
			want:   true,
		},
		{
			local:  "1E+21",
			remote: "1e+21",
			want:   true,
		},
		{
			local:  "9007199254740993.0",
			remote: "9.007199254740992E15",
			want:   true,
		},
		{
			local:  "9007199254740992.0",
			remote: "9007199254740993.0",
			want:   false,
		},
		{
			local:  "0.10000000000000000001",
			remote: "0.10000000000000000002",
			want:   false,
		},
		{
			local:  "0.10000000000000000001",
			remote: "0.1",
			want:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.local+" vs "+tc.remote, func(t *testing.T) {
			local := "version: 1.1\nparameters:\n  - name: p\n    data_type: DOUBLE\n    default: " + tc.local + "\n"
			remote := "version: 1.1\nparameters:\n  - name: p\n    data_type: DOUBLE\n    default: " + tc.remote + "\n"
			got, err := Equal(local, remote, EqualOptions{})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// DESCRIBE writes a boolean parameter default back as a quoted string.
func TestEqualBooleanParameterDefaults(t *testing.T) {
	param := func(extra string) string {
		return "version: 1.1\nparameters:\n  - name: p\n    data_type: BOOLEAN\n" + extra
	}
	materializedView := func(value string) string {
		return "version: 1.1\nmaterialization:\n  materialized_views:\n    - name: mv\n      parameters:\n        - name: p\n          values: [" + value + "]\n"
	}
	tests := []struct {
		name   string
		local  string
		remote string
		want   bool
	}{
		{
			name:   "true versus quoted true",
			local:  param("    default: true\n"),
			remote: param("    default: \"true\"\n"),
			want:   true,
		},
		{
			name:   "false versus quoted false",
			local:  param("    default: false\n"),
			remote: param("    default: \"false\"\n"),
			want:   true,
		},
		{
			name:   "capitalized true versus quoted true",
			local:  param("    default: True\n"),
			remote: param("    default: \"true\"\n"),
			want:   true,
		},
		{
			name:   "true versus false",
			local:  param("    default: true\n"),
			remote: param("    default: false\n"),
			want:   false,
		},
		{
			name:   "true versus quoted false",
			local:  param("    default: true\n"),
			remote: param("    default: \"false\"\n"),
			want:   false,
		},
		{
			name:   "true versus null",
			local:  param("    default: true\n"),
			remote: param("    default: null\n"),
			want:   false,
		},
		{
			name:   "false versus absent",
			local:  param("    default: false\n"),
			remote: param(""),
			want:   false,
		},
		{
			name:   "unknown top-level field keeps its type",
			local:  "version: 1.1\nfuture_field: true\n",
			remote: "version: 1.1\nfuture_field: \"true\"\n",
			want:   false,
		},
		{
			name:   "unknown parameter field keeps its type",
			local:  param("    future_field: true\n"),
			remote: param("    future_field: \"true\"\n"),
			want:   false,
		},
		{
			name:   "materialized view parameter value keeps its type",
			local:  materializedView("true"),
			remote: materializedView("\"true\""),
			want:   false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Equal(tc.local, tc.remote, EqualOptions{})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			got, err = Equal(tc.remote, tc.local, EqualOptions{})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got, "comparison is not symmetric")
		})
	}
}

func TestEqualErrors(t *testing.T) {
	_, err := Equal("- a\n", "version: 1.1\n", EqualOptions{})
	assert.ErrorContains(t, err, "must be a mapping")
	_, err = Equal("version: 1.1\n", "a: 1\na: 2\n", EqualOptions{})
	assert.ErrorContains(t, err, `duplicate key "a"`)
}

func TestNormalizeSchedule(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{
			in:   "every 1 hours",
			want: "EVERY 1 HOUR",
		},
		{
			in:   "  Every 05 minute ",
			want: "EVERY 5 MINUTES",
		},
		{
			in:   "EVERY 2 WEEK",
			want: "EVERY 2 WEEKS",
		},
		{
			in:   "every 2 fortnights",
			want: "every 2 fortnights",
		},
		{
			in:   "cron '0 0 * * *'",
			want: "CRON '0 0 * * *'",
		},
		{
			in:   "CRON \"0  0 * * *\" at time zone UTC",
			want: "CRON \"0  0 * * *\" AT TIME ZONE UTC",
		},
		{
			in:   "cronjob",
			want: "cronjob",
		},
		{
			in:   "cron 0 0",
			want: "cron 0 0",
		},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, tc.want, normalizeSchedule(tc.in))
		})
	}
}

func TestParseDecimalDefault(t *testing.T) {
	tests := []struct {
		in   any
		want decimalDefault
		ok   bool
	}{
		{
			in: yamlNumber("10.50"),
			want: decimalDefault{
				text:  "10.50",
				value: 10.5,
			},
			ok: true,
		},
		{
			in: yamlString("1E+5"),
			want: decimalDefault{
				text:  "1E+5",
				value: 1e5,
			},
			ok: true,
		},
		{
			in: yamlNumber("10"),
		},
		{
			in: yamlNumber("1e999"),
		},
		{
			in: yamlString("0x1p3"),
		},
		{
			in: yamlString("NaN"),
		},
		{
			in: yamlBool(true),
		},
		{
			in: yamlNull{},
		},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprint(tc.in), func(t *testing.T) {
			got, ok := parseDecimalDefault(tc.in)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestJavaDoubleString(t *testing.T) {
	tests := []struct {
		in   float64
		want string
	}{
		{
			in:   0,
			want: "0.0",
		},
		{
			in:   math.Copysign(0, -1),
			want: "-0.0",
		},
		{
			in:   10,
			want: "10.0",
		},
		{
			in:   10.5,
			want: "10.5",
		},
		{
			in:   1e5,
			want: "100000.0",
		},
		{
			in:   0.001,
			want: "0.001",
		},
		{
			in:   0.0001,
			want: "1.0E-4",
		},
		{
			in:   1e7,
			want: "1.0E7",
		},
		{
			in:   -1.25e21,
			want: "-1.25E21",
		},
		{
			in:   9007199254740992,
			want: "9.007199254740992E15",
		},
	}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			assert.Equal(t, tc.want, javaDoubleString(tc.in))
		})
	}
}
