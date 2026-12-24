package internal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRewriteTraceLines(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "pipeline and comment",
			in:   `trace $CLI jobs get "$job_id" | jq '.name' # why`,
			want: `_trace_line "${CLI-\$CLI} jobs get \"${job_id-\$job_id}\" | jq '.name' # why" $CLI jobs get "$job_id" | jq '.name' # why`,
		},
		{
			name: "&&, |&, \\& and & in a comment are not background jobs",
			in:   "trace true && echo a \\& # a & b\ntrace echo b |&\n  cat",
			want: "_trace_line \"true && echo a \\\\& # a & b\" true && echo a \\& # a & b\n_trace_line \"echo b |&\"$'\\n'\"  cat\" echo b |&\n  cat",
		},
		{
			name: "variables in single quotes and command substitutions are printed as written",
			in:   `  trace jq --arg x "$(uuid)" '$x | .a'`,
			want: `  _trace_line "jq --arg x \"\$(uuid)\" '\$x | .a'" jq --arg x "$(uuid)" '$x | .a'`,
		},
		{
			name: "braces, positional and special parameters",
			in:   `trace echo ${name} $1 "$@" "${list[@]}"`,
			want: `_trace_line "echo ${name-\$name} ${1-\$1} \"${*-\$@}\" \"${list[*]}\"" echo ${name} $1 "$@" "${list[@]}"`,
		},
		{
			name: "UTF-8 text keeps its bytes in quotes, $'...' and comments",
			in:   `trace echo "café" 'café' $'café' # café`,
			want: `_trace_line "echo \"café\" 'café' \$'café' # café" echo "café" 'café' $'café' # café`,
		},
		{
			name: "$? is printed as written, since the header prints before the command runs",
			in:   "trace false || code=$?",
			want: "_trace_line \"false || code=\\$?\" false || code=$?",
		},
		{
			name: "other ${...} forms, dynamic variables and arithmetic are printed as written",
			in:   `trace echo ${#list} ${x:-d} ${x/a/b} $RANDOM ${SECONDS} $((i++)) $'it\'s'`,
			want: `_trace_line "echo \${#list} \${x:-d} \${x/a/b} \$RANDOM \${SECONDS} \$((i++)) \$'it\\'s'" echo ${#list} ${x:-d} ${x/a/b} $RANDOM ${SECONDS} $((i++)) $'it\'s'`,
		},
		{
			name: "CRLF line endings are kept, and a \\ before one continues the line",
			in:   "trace echo a \\\r\n  | cat\r\n",
			want: "_trace_line \"echo a \\\\\"$'\\n'\"  | cat\" echo a \\\r\n  | cat\r\n",
		},
		{
			name: "a $'...' string that spans lines",
			in:   "echo $'a\\'\ntrace foo\nb'\ntrace echo x",
			want: "echo $'a\\'\ntrace foo\nb'\n_trace_line \"echo x\" echo x",
		},
		{
			name: "a pipeline that ends in data or escaped operators does not take the next line",
			in:   "trace echo a | ${f:-cat}\ntrace echo b \\|\ntrace echo c\\\\\ntrace echo d",
			want: "_trace_line \"echo a | \\${f:-cat}\" echo a | ${f:-cat}\n_trace_line \"echo b \\\\|\" echo b \\|\n_trace_line \"echo c\\\\\\\\\" echo c\\\\\n_trace_line \"echo d\" echo d",
		},
		{
			name: "heredoc delimiters",
			in:   "cat <<\\EOF\ntrace a\nEOF\ncat <<END.X\ntrace b\nEND.X\ncat <<\"END-1\"\ntrace c\n  END-1\ntrace f\nEND-1\ncat <<-EOF\n\ttrace d\n\tEOF\ntrace e",
			want: "cat <<\\EOF\ntrace a\nEOF\ncat <<END.X\ntrace b\nEND.X\ncat <<\"END-1\"\ntrace c\n  END-1\ntrace f\nEND-1\ncat <<-EOF\n\ttrace d\n\tEOF\n_trace_line \"e\" e",
		},
		{
			name: "empty quoted heredoc delimiter ends at the first empty line",
			in:   "cat <<'' >x\ntrace a\n\ntrace b\ncat <<\"\"\ntrace c\n\ntrace d",
			want: "cat <<'' >x\ntrace a\n\n_trace_line \"b\" b\ncat <<\"\"\ntrace c\n\n_trace_line \"d\" d",
		},
		{
			name: "carriage returns inside strings are kept",
			in:   "echo \"a\r\nb\"\r\ntrace echo c\r\n",
			want: "echo \"a\r\nb\"\r\n_trace_line \"echo c\" echo c\r\n",
		},
		{
			name: "only bash -c, sh -c, trap and eval strings run as code",
			in:   "grep -c 'trace x' f",
			want: "grep -c 'trace x' f",
		},
		{
			name: "data that mentions trace",
			in:   "echo \"see trace here\" 'trace x' $'trace y'\necho a \\\ntrace b\necho $((1 << 2))\n(( x = 1 << 2 ))\ncat <<EOF\ntrace c\nEOF",
			want: "echo \"see trace here\" 'trace x' $'trace y'\necho a \\\ntrace b\necho $((1 << 2))\n(( x = 1 << 2 ))\ncat <<EOF\ntrace c\nEOF",
		},
		{
			name: "continued lines keep their line numbers",
			in:   "trace echo a \\\n  | cat\necho done",
			want: "_trace_line \"echo a \\\\\"$'\\n'\"  | cat\" echo a \\\n  | cat\necho done",
		},
		{
			name: "multi-line quote",
			in:   "trace jq '.a\n  | .b' x.json",
			want: "_trace_line \"jq '.a\"$'\\n'\"  | .b' x.json\" jq '.a\n  | .b' x.json",
		},
		{
			name: "heredoc body is not checked",
			in:   "trace cat <<EOF | tr a-z A-Z\nsome trace here\nEOF\n",
			want: "_trace_line \"cat <<EOF | tr a-z A-Z\" cat <<EOF | tr a-z A-Z\nsome trace here\nEOF\n",
		},
		{
			name: "quotes inside $(...) start afresh",
			in:   "id=\"$(read_id.py \"job's\\\"q\")\"\ntrace echo $id",
			want: "id=\"$(read_id.py \"job's\\\"q\")\"\n_trace_line \"echo ${id-\\$id}\" echo $id",
		},
		{
			name: "first on its line inside $(...)",
			in:   "id=$(\n    trace $CLI jobs create | jq -r .job_id\n)\ntrace echo $id",
			want: "id=$(\n    _trace_line \"${CLI-\\$CLI} jobs create | jq -r .job_id\" $CLI jobs create | jq -r .job_id\n)\n_trace_line \"echo ${id-\\$id}\" echo $id",
		},
		{
			name: "here-string is not a heredoc",
			in:   "x=$(cat <<< \"$(free_port.py 1)\")\ntrace echo $x",
			want: "x=$(cat <<< \"$(free_port.py 1)\")\n_trace_line \"echo ${x-\\$x}\" echo $x",
		},
		{
			name: "group with headers kept in its output, piped, or without trace",
			in:   "(\n    trace echo a\n) > LOG.a 2>&1 9>&2 &\n{\n    trace echo b\n} 2>&1 | contains.py x\n{\n    echo c\n} > out.txt",
			want: "(\n    _trace_line \"echo a\" echo a\n) > LOG.a 2>&1 9>&2 &\n{\n    _trace_line \"echo b\" echo b\n} 2>&1 | contains.py x\n{\n    echo c\n} > out.txt",
		},
		{
			name: "comments and other words are not trace calls",
			in:   "# use trace here\necho --trace x.trace\nfoo() {\n  trace echo in function\n}",
			want: "# use trace here\necho --trace x.trace\nfoo() {\n  _trace_line \"echo in function\" echo in function\n}",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RewriteTraceLines("script", tc.in)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRewriteTraceLinesRejects(t *testing.T) {
	tests := []struct {
		name string
		in   string
		err  string
	}{
		{
			name: "after musterr",
			in:   "echo ok\nmusterr trace $CLI x",
			err:  "script:2: trace must be the first word on its line",
		},
		{
			name: "after an assignment",
			in:   "MSYS_NO_PATHCONV=1 trace $CLI x",
			err:  "trace must be the first word on its line",
		},
		{
			name: "after a pipe",
			in:   "echo x | trace cat",
			err:  "trace must be the first word on its line",
		},
		{
			name: "in a command substitution",
			in:   "id=$(trace $CLI x)",
			err:  "trace must be the first word on its line",
		},
		{
			name: "background job in the middle of the line",
			in:   `trace echo a & echo b`,
			err:  "a background job prints its trace header",
		},
		{
			name: "background job after an escaped backslash",
			in:   `trace echo a \\&`,
			err:  "a background job prints its trace header",
		},
		{
			name: "background job on a continued line",
			in:   "trace echo a &&\n  sleep 1 &",
			err:  "a background job prints its trace header",
		},
		{
			name: "in a bash -c string",
			in:   `bash -c 'trace x'`,
			err:  "trace must be the first word on its line",
		},
		{
			name: "background job",
			in:   `trace $CLI apps run-local &> LOG.run &`,
			err:  "a background job prints its trace header whenever it gets to run",
		},
		{
			name: "in an eval string",
			in:   `eval "trace $CLI x"`,
			err:  "trace must be the first word on its line",
		},
		{
			name: "in a trap string",
			in:   `trap "trace $CLI destroy" EXIT`,
			err:  "trace must be the first word on its line",
		},
		{
			name: "group redirected to a file",
			in:   "{\n    trace echo a\n} &> out.txt",
			err:  "script:3: the trace headers in this group would not follow its redirect",
		},
		{
			name: "group in the background",
			in:   "(\n    trace echo a\n) > LOG.a 2>&1 &",
			err:  "the trace headers in this group would not follow its redirect",
		},
		{
			name: "two calls",
			in:   "trace echo a; trace echo b",
			err:  "only one trace call per command is allowed",
		},
		{
			name: "backticks",
			in:   "trace echo `date`",
			err:  "backticks",
		},
		{
			name: "${...} that assigns",
			in:   `trace false && echo "${x:=5}"`,
			err:  "${...} that assigns or aborts",
		},
		{
			name: "${...} that aborts",
			in:   `trace false || echo "${x:?unset}"`,
			err:  "${...} that assigns or aborts",
		},
		{
			name: "${...} that assigns if unset",
			in:   `trace echo "${x=5}"`,
			err:  "${...} that assigns or aborts",
		},
		{
			name: "${...} that aborts if unset",
			in:   `trace echo "${x?unset}"`,
			err:  "${...} that assigns or aborts",
		},
		{
			name: "${...} that assigns an array element",
			in:   `trace echo "${a[0]:=v}"`,
			err:  "${...} that assigns or aborts",
		},
		{
			name: "command substitution inside ${...}",
			in:   `trace echo "${x:-$(date)}"`,
			err:  "complex ${...} expansion",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RewriteTraceLines("script", tc.in)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.err)
		})
	}
}
