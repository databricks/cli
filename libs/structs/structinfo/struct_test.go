package structinfo_test

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structinfo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type inner struct {
	A               string   `json:"a,omitempty"`
	B               string   `json:"b"`
	ForceSendFields []string `json:"-"`
}

type Named struct {
	C string `json:"c"`
}

type outer struct {
	*inner
	Named           `json:"named"`
	A               string   `json:"a,omitempty" bundle:"internal"`
	D               string   `json:"d,omitempty"`
	E               string   `json:"-"`
	f               string   `json:"f"`
	ForceSendFields []string `json:"-"`
}

type self struct {
	*self
	X int `json:"x"`
}

func keys(s *structinfo.Struct) []string {
	var out []string
	for _, f := range s.List {
		out = append(out, f.Key)
	}
	return out
}

func TestStructOfFields(t *testing.T) {
	s := structinfo.StructOf(reflect.TypeFor[outer]())
	// The outer struct's own fields come first; an anonymous field with a JSON name is a
	// named field, and unexported and skipped fields are left out.
	assert.Equal(t, []string{"named", "a", "d", "b"}, keys(s))

	a := s.Field("a")
	require.NotNil(t, a)
	assert.True(t, a.Hidden)
	assert.Equal(t, []int{2}, a.Index)

	// The embedded field hidden by a is kept for structaccess, governed by the
	// ForceSendFields of the struct that declares it.
	shadowed := s.Shadowed["a"]
	require.NotNil(t, shadowed)
	assert.Equal(t, []int{0, 0}, shadowed.Index)
	assert.Equal(t, []int{0, 2}, s.ForceSendGroups[shadowed.ForceSendGroup])

	d := s.Field("d")
	assert.False(t, d.ForceEmpty)
	index, ok := s.ForceSendIndex("d")
	assert.True(t, ok)
	assert.Equal(t, []int{6}, index)
	assert.True(t, s.Field("b").ForceEmpty)
	assert.Nil(t, s.Field("f"))
}

func TestStructOfAStructThatEmbedsItself(t *testing.T) {
	s := structinfo.StructOf(reflect.TypeFor[self]())
	assert.Equal(t, []string{"x"}, keys(s))
}
