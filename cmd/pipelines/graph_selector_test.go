package pipelines

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bare(text string) namePart {
	return namePart{text: text}
}

func quoted(text string) namePart {
	return namePart{text: text, quoted: true}
}

// The operator text kept for error hints is not compared.
func withoutOperatorText(s graphSelector) graphSelector {
	s.leadingOperator, s.trailingOperator = "", ""
	return s
}

func TestParseGraphSelector(t *testing.T) {
	tests := []struct {
		arg  string
		want graphSelector
	}{
		{
			arg:  "orders",
			want: graphSelector{name: datasetName{bare("orders")}},
		},
		{
			arg:  "+orders",
			want: graphSelector{name: datasetName{bare("orders")}, upstream: true},
		},
		{
			arg:  "orders+",
			want: graphSelector{name: datasetName{bare("orders")}, downstream: true},
		},
		{
			arg:  "+orders+",
			want: graphSelector{name: datasetName{bare("orders")}, upstream: true, downstream: true},
		},
		{
			arg: "2+orders+3",
			want: graphSelector{
				name:            datasetName{bare("orders")},
				upstream:        true,
				upstreamDepth:   2,
				downstream:      true,
				downstreamDepth: 3,
			},
		},
		{
			arg:  "10+main.sales.orders",
			want: graphSelector{name: datasetName{bare("main"), bare("sales"), bare("orders")}, upstream: true, upstreamDepth: 10},
		},
		{
			// Digits that no "+" follows are part of the name.
			arg:  "2024_orders2",
			want: graphSelector{name: datasetName{bare("2024_orders2")}},
		},
		{
			arg:  "bestellungen_für_köln",
			want: graphSelector{name: datasetName{bare("bestellungen_für_köln")}},
		},
		{
			arg:  "`+orders`",
			want: graphSelector{name: datasetName{quoted("+orders")}},
		},
		{
			arg:  "+`I_Like_Turtles+`",
			want: graphSelector{name: datasetName{quoted("I_Like_Turtles+")}, upstream: true},
		},
		{
			arg:  "sales.`orders.v2`",
			want: graphSelector{name: datasetName{bare("sales"), quoted("orders.v2")}},
		},
		{
			arg:  "`a``b`",
			want: graphSelector{name: datasetName{quoted("a`b")}},
		},
		{
			arg:  "`123`",
			want: graphSelector{name: datasetName{quoted("123")}},
		},
		{
			arg:  "`*`",
			want: graphSelector{name: datasetName{quoted("*")}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			got, err := parseGraphSelector(tt.arg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, withoutOperatorText(got))
		})
	}
}

// The reserved forms that the acceptance goldens show (@, *, a comma, -,
// 0+ and an empty SELECTOR) are not repeated here.
func TestParseGraphSelectorErrors(t *testing.T) {
	tests := []struct {
		arg     string
		wantErr string
	}{
		{
			arg:     "+*",
			wantErr: "invalid SELECTOR \"+*\": \"*\" is reserved; quote the name part in backticks: '`*`'",
		},
		{
			arg:     "orders payments",
			wantErr: "invalid SELECTOR \"orders payments\": whitespace is reserved; quote the name part in backticks: '`orders payments`'",
		},
		{
			// "+" is an operator only at either end.
			arg:     "a+b",
			wantErr: "invalid SELECTOR \"a+b\": \"+\" is reserved; quote the name part in backticks: '`a+b`'",
		},
		{
			arg:     "++orders",
			wantErr: "invalid SELECTOR \"++orders\": \"+\" is reserved; quote the name part in backticks: '`+orders`'",
		},
		{
			// Only ASCII digits are digits, in a depth and in a name.
			arg:     "+١٢",
			wantErr: "invalid SELECTOR \"+١٢\": \"١\" is reserved; quote the name part in backticks: '`١٢`'",
		},
		{
			arg:     "１２３+",
			wantErr: "invalid SELECTOR \"１２３+\": \"１\" is reserved; quote the name part in backticks: '`１２３`'",
		},
		{
			arg:     "1２",
			wantErr: "invalid SELECTOR \"1２\": \"２\" is reserved; quote the name part in backticks: '`1２`'",
		},
		{
			arg:     "orders+0",
			wantErr: `invalid SELECTOR "orders+0": the depth 0 must be a positive integer`,
		},
		{
			arg:     "99999999999+orders",
			wantErr: `invalid SELECTOR "99999999999+orders": the depth 99999999999 must be a positive integer`,
		},
		{
			arg:     "+",
			wantErr: `invalid SELECTOR "+": a dataset name is missing`,
		},
		{
			arg:     "123",
			wantErr: "invalid SELECTOR \"123\": the name part 123 is all digits; quote it in backticks: '`123`'",
		},
		{
			arg:     "sales..orders",
			wantErr: `invalid SELECTOR "sales..orders": a name part is empty`,
		},
		{
			arg:     "sales.",
			wantErr: `invalid SELECTOR "sales.": a name part is empty`,
		},
		{
			arg:     "a.b.c.d",
			wantErr: `invalid SELECTOR "a.b.c.d": a name has at most 3 parts: table, schema.table or catalog.schema.table`,
		},
		{
			arg:     "`orders",
			wantErr: "invalid SELECTOR \"`orders\": a backtick is not closed",
		},
		{
			arg:     "``",
			wantErr: "invalid SELECTOR \"``\": a quoted name part is empty",
		},
		{
			arg:     "`a`b",
			wantErr: "invalid SELECTOR \"`a`b\": expected \".\" after the quoted part `a`",
		},
		{
			arg:     "a`b`",
			wantErr: "invalid SELECTOR \"a`b`\": a backtick can only start a name part",
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			_, err := parseGraphSelector(tt.arg)
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}
