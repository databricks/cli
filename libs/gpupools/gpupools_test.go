package gpupools

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIInt64Unmarshal(t *testing.T) {
	var s struct {
		N apiInt64 `json:"n"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"n": 42}`), &s))
	assert.EqualValues(t, 42, s.N)

	// proto3 JSON encodes int64 as a string; accept it too.
	require.NoError(t, json.Unmarshal([]byte(`{"n": "64"}`), &s))
	assert.EqualValues(t, 64, s.N)

	// A null (or absent) field leaves the zero value in place: encoding/json
	// treats UnmarshalJSON("null") as a no-op, so a fresh struct stays 0.
	var fresh struct {
		N apiInt64 `json:"n"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"n": null}`), &fresh))
	assert.EqualValues(t, 0, fresh.N)
}
