package main

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOmitZeroIsOptional(t *testing.T) {
	type config struct {
		Required string   `json:"required"`
		Optional []string `json:"optional,omitzero"`
	}
	patterns, err := extractRequiredFields(reflect.TypeFor[config]())
	require.NoError(t, err)
	require.Equal(t, []RequiredPatternInfo{{Parent: "", RequiredFields: `{"required"}`}}, patterns)
}
