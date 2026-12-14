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
func withoutOperatorText(s lineageSelector) lineageSelector {
	s.leadingOperator, s.trailingOperator = "", ""
	return s
}

func TestParseLineageSelector(t *testing.T) {
	tests := []struct {
		arg  string
		want lineageSelector
	}{
		{
			arg:  "orders",
			want: lineageSelector{name: datasetName{bare("orders")}},
		},
		{
			arg:  "+orders",
			want: lineageSelector{name: datasetName{bare("orders")}, upstream: true},
		},
		{
			arg:  "orders+",
			want: lineageSelector{name: datasetName{bare("orders")}, downstream: true},
		},
		{
			arg:  "+orders+",
			want: lineageSelector{name: datasetName{bare("orders")}, upstream: true, downstream: true},
		},
		{
			arg: "2+orders+3",
			want: lineageSelector{
				name:            datasetName{bare("orders")},
				upstream:        true,
				upstreamDepth:   2,
				downstream:      true,
				downstreamDepth: 3,
			},
		},
		{
			arg:  "10+main.sales.orders",
			want: lineageSelector{name: datasetName{bare("main"), bare("sales"), bare("orders")}, upstream: true, upstreamDepth: 10},
		},
		{
			// Digits that no "+" follows are part of the name.
			arg:  "2024_orders2",
			want: lineageSelector{name: datasetName{bare("2024_orders2")}},
		},
		{
			arg:  "bestellungen_für_köln",
			want: lineageSelector{name: datasetName{bare("bestellungen_für_köln")}},
		},
		{
			arg:  "`+orders`",
			want: lineageSelector{name: datasetName{quoted("+orders")}},
		},
		{
			arg:  "+`I_Like_Turtles+`",
			want: lineageSelector{name: datasetName{quoted("I_Like_Turtles+")}, upstream: true},
		},
		{
			arg:  "sales.`orders.v2`",
			want: lineageSelector{name: datasetName{bare("sales"), quoted("orders.v2")}},
		},
		{
			arg:  "`a``b`",
			want: lineageSelector{name: datasetName{quoted("a`b")}},
		},
		{
			arg:  "`123`",
			want: lineageSelector{name: datasetName{quoted("123")}},
		},
		{
			arg:  "`*`",
			want: lineageSelector{name: datasetName{quoted("*")}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			got, err := parseLineageSelector(tt.arg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, withoutOperatorText(got))
		})
	}
}

// The reserved forms that the acceptance goldens show (@, *, a comma, -,
// 0+ and an empty DATASET) are not repeated here.
func TestParseLineageSelectorErrors(t *testing.T) {
	tests := []struct {
		arg     string
		wantErr string
	}{
		{
			arg:     "+*",
			wantErr: "invalid DATASET \"+*\": \"*\" is reserved; quote the name part in backticks: `*`",
		},
		{
			arg:     "orders payments",
			wantErr: "invalid DATASET \"orders payments\": whitespace is reserved; quote the name part in backticks: `orders payments`",
		},
		{
			// "+" is an operator only at either end.
			arg:     "a+b",
			wantErr: "invalid DATASET \"a+b\": \"+\" is reserved; quote the name part in backticks: `a+b`",
		},
		{
			arg:     "++orders",
			wantErr: "invalid DATASET \"++orders\": \"+\" is reserved; quote the name part in backticks: `+orders`",
		},
		{
			// Only ASCII digits are digits, in a depth and in a name.
			arg:     "+١٢",
			wantErr: "invalid DATASET \"+١٢\": \"١\" is reserved; quote the name part in backticks: `١٢`",
		},
		{
			arg:     "１２３+",
			wantErr: "invalid DATASET \"１２３+\": \"１\" is reserved; quote the name part in backticks: `１２３`",
		},
		{
			arg:     "1２",
			wantErr: "invalid DATASET \"1２\": \"２\" is reserved; quote the name part in backticks: `1２`",
		},
		{
			arg:     "orders+0",
			wantErr: `invalid DATASET "orders+0": the depth 0 must be a positive integer`,
		},
		{
			arg:     "99999999999+orders",
			wantErr: `invalid DATASET "99999999999+orders": the depth 99999999999 must be a positive integer`,
		},
		{
			arg:     "+",
			wantErr: `invalid DATASET "+": a dataset name is missing`,
		},
		{
			arg:     "123",
			wantErr: "invalid DATASET \"123\": the name part 123 is all digits; quote it in backticks: `123`",
		},
		{
			arg:     "sales..orders",
			wantErr: `invalid DATASET "sales..orders": a name part is empty`,
		},
		{
			arg:     "sales.",
			wantErr: `invalid DATASET "sales.": a name part is empty`,
		},
		{
			arg:     "a.b.c.d",
			wantErr: `invalid DATASET "a.b.c.d": a name has at most 3 parts: table, schema.table or catalog.schema.table`,
		},
		{
			arg:     "`orders",
			wantErr: "invalid DATASET \"`orders\": a backtick is not closed",
		},
		{
			arg:     "``",
			wantErr: "invalid DATASET \"``\": a quoted name part is empty",
		},
		{
			arg:     "`a`b",
			wantErr: "invalid DATASET \"`a`b\": expected \".\" after the quoted part `a`",
		},
		{
			arg:     "a`b`",
			wantErr: "invalid DATASET \"a`b`\": a backtick can only start a name part",
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			_, err := parseLineageSelector(tt.arg)
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}
