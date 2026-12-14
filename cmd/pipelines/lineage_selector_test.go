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
			arg:  "2+orders",
			want: lineageSelector{name: datasetName{bare("orders")}, upstream: true, upstreamDepth: 2},
		},
		{
			arg:  "orders+3",
			want: lineageSelector{name: datasetName{bare("orders")}, downstream: true, downstreamDepth: 3},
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
			arg:  "`my-table`",
			want: lineageSelector{name: datasetName{quoted("my-table")}},
		},
		{
			arg:  "`a+b`+",
			want: lineageSelector{name: datasetName{quoted("a+b")}, downstream: true},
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
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseLineageSelectorErrors(t *testing.T) {
	tests := []struct {
		arg     string
		wantErr string
	}{
		{
			arg:     "",
			wantErr: "DATASET must not be empty",
		},
		{
			arg:     "*",
			wantErr: `invalid DATASET "*": "*" is reserved; omit DATASET to show the whole pipeline`,
		},
		{
			arg:     "+*",
			wantErr: "invalid DATASET \"+*\": \"*\" is reserved; quote a name part that contains it in backticks, for example `my-table`",
		},
		{
			arg:     "@orders",
			wantErr: `invalid DATASET "@orders": "@" is reserved for a future operator`,
		},
		{
			arg:     "orders,payments",
			wantErr: `invalid DATASET "orders,payments": "," is reserved; name one dataset`,
		},
		{
			arg:     "orders payments",
			wantErr: "invalid DATASET \"orders payments\": whitespace is reserved; quote a name part that contains it in backticks, for example `my table`",
		},
		{
			arg:     "tag:finance",
			wantErr: "invalid DATASET \"tag:finance\": \":\" is reserved; quote a name part that contains it in backticks, for example `my-table`",
		},
		{
			arg:     "my-table",
			wantErr: "invalid DATASET \"my-table\": \"-\" is reserved; quote a name part that contains it in backticks, for example `my-table`",
		},
		{
			arg:     "a+b",
			wantErr: "invalid DATASET \"a+b\": \"+\" is reserved; quote a name part that contains it in backticks, for example `my-table`",
		},
		{
			arg:     "++orders",
			wantErr: "invalid DATASET \"++orders\": \"+\" is reserved; quote a name part that contains it in backticks, for example `my-table`",
		},
		{
			arg:     "0+orders",
			wantErr: `invalid DATASET "0+orders": the depth 0 must be a positive integer`,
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
			arg:     "2+",
			wantErr: `invalid DATASET "2+": a dataset name is missing`,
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
			arg:     ".orders",
			wantErr: `invalid DATASET ".orders": a name part is empty`,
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

func TestLineageSelectorWalks(t *testing.T) {
	tests := []struct {
		arg  string
		want []lineageWalk
	}{
		{
			arg:  "orders",
			want: []lineageWalk{{upstream: true}, {upstream: false}},
		},
		{
			arg:  "2+orders",
			want: []lineageWalk{{upstream: true, maxDepth: 2}},
		},
		{
			arg:  "orders+",
			want: []lineageWalk{{upstream: false}},
		},
		{
			arg:  "+orders+3",
			want: []lineageWalk{{upstream: true}, {upstream: false, maxDepth: 3}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			sel, err := parseLineageSelector(tt.arg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, sel.walks())
		})
	}
}

func TestDatasetNameString(t *testing.T) {
	name := datasetName{bare("sales"), quoted("my-table"), quoted("a`b")}
	assert.Equal(t, "sales.`my-table`.`a``b`", name.String())
}
