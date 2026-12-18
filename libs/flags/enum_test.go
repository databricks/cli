package flags

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sortColumn stands in for an enum of the modular Go SDK, a string type without methods.
type sortColumn string

// newEnumFlags returns a flag set with the classic SDK's compute.ListSortColumn flag and
// one with EnumVar's flag for the same values.
func newEnumFlags(
	classicField *compute.ListSortColumn,
	modularField *sortColumn,
) (*pflag.FlagSet, *pflag.FlagSet) {
	classic := pflag.NewFlagSet("classic", pflag.ContinueOnError)
	classic.Var(classicField, "sort-column", "The attribute to sort by.")
	modular := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	EnumVar(
		modular,
		modularField,
		"sort-column",
		"ListSortColumn",
		"The attribute to sort by.",
		"POLICY_CREATION_TIME",
		"POLICY_NAME",
	)
	return classic, modular
}

func TestEnumHasTheClassicHelp(t *testing.T) {
	var classicField compute.ListSortColumn
	var modularField sortColumn
	classic, modular := newEnumFlags(&classicField, &modularField)
	assert.Equal(t, classic.FlagUsages(), modular.FlagUsages())
}

func TestEnumSetsAValue(t *testing.T) {
	var classicField compute.ListSortColumn
	var modularField sortColumn
	classic, modular := newEnumFlags(&classicField, &modularField)
	args := []string{"--sort-column", "POLICY_NAME"}
	require.NoError(t, classic.Parse(args))
	require.NoError(t, modular.Parse(args))
	assert.Equal(t, string(classicField), string(modularField))
	assert.Equal(t, sortColumn("POLICY_NAME"), modularField)
}

func TestEnumFailsAsTheClassicEnum(t *testing.T) {
	var classicField compute.ListSortColumn
	var modularField sortColumn
	classic, modular := newEnumFlags(&classicField, &modularField)
	args := []string{"--sort-column", "NAME"}
	classicErr := classic.Parse(args)
	require.Error(t, classicErr)
	assert.EqualError(t, modular.Parse(args), classicErr.Error())
	assert.Empty(t, modularField)
}
