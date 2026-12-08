package jsonschema

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidatorString(t *testing.T) {
	err := validateString("abc")
	assert.NoError(t, err)

	err = validateString(1)
	assert.ErrorContains(t, err, "expected type string, but value is 1")

	err = validateString(true)
	assert.ErrorContains(t, err, "expected type string, but value is true")

	err = validateString("false")
	assert.NoError(t, err)
}

func TestValidatorBoolean(t *testing.T) {
	err := validateBoolean(true)
	assert.NoError(t, err)

	err = validateBoolean(1)
	assert.ErrorContains(t, err, "expected type boolean, but value is 1")

	err = validateBoolean("abc")
	assert.ErrorContains(t, err, "expected type boolean, but value is \"abc\"")

	err = validateBoolean("false")
	assert.ErrorContains(t, err, "expected type boolean, but value is \"false\"")
}

func TestValidatorNumber(t *testing.T) {
	err := validateNumber(true)
	assert.ErrorContains(t, err, "expected type float, but value is true")

	err = validateNumber(int32(1))
	assert.NoError(t, err)

	err = validateNumber(int64(2))
	assert.NoError(t, err)

	err = validateNumber(float32(1))
	assert.NoError(t, err)

	err = validateNumber(float64(1))
	assert.NoError(t, err)

	err = validateNumber(math.NaN())
	assert.NoError(t, err)

	err = validateNumber("abc")
	assert.ErrorContains(t, err, "expected type float, but value is \"abc\"")

	err = validateNumber(nil)
	assert.EqualError(t, err, "expected type float, but value is <nil>")
}

func TestValidatorInt(t *testing.T) {
	err := validateInteger(true)
	assert.ErrorContains(t, err, "expected type integer, but value is true")

	err = validateInteger(int32(1))
	assert.NoError(t, err)

	err = validateInteger(int64(1))
	assert.NoError(t, err)

	err = validateInteger(float32(1))
	assert.NoError(t, err)

	err = validateInteger(float64(1))
	assert.NoError(t, err)

	err = validateInteger(float64(1e20))
	assert.EqualError(t, err, "expected type integer, but value is 1e+20")

	err = validateInteger(float64(1.5))
	assert.EqualError(t, err, "expected type integer, but value is 1.5")

	err = validateInteger("abc")
	assert.ErrorContains(t, err, "expected type integer, but value is \"abc\"")

	err = validateInteger(nil)
	assert.EqualError(t, err, "expected type integer, but value is <nil>")
}

func TestTemplateValidateType(t *testing.T) {
	// assert validation passing
	err := validateType(int(0), IntegerType)
	assert.NoError(t, err)
	err = validateType(int32(1), IntegerType)
	assert.NoError(t, err)
	err = validateType(int64(1), IntegerType)
	assert.NoError(t, err)

	err = validateType(float32(1.1), NumberType)
	assert.NoError(t, err)
	err = validateType(float64(1.2), NumberType)
	assert.NoError(t, err)

	err = validateType(false, BooleanType)
	assert.NoError(t, err)

	err = validateType("abc", StringType)
	assert.NoError(t, err)

	// assert validation failing for integers
	err = validateType(float64(1.2), IntegerType)
	assert.ErrorContains(t, err, "expected type integer, but value is 1.2")
	err = validateType(true, IntegerType)
	assert.ErrorContains(t, err, "expected type integer, but value is true")
	err = validateType("abc", IntegerType)
	assert.ErrorContains(t, err, "expected type integer, but value is \"abc\"")

	// assert validation failing for floats
	err = validateType(true, NumberType)
	assert.ErrorContains(t, err, "expected type float, but value is true")
	err = validateType("abc", NumberType)
	assert.ErrorContains(t, err, "expected type float, but value is \"abc\"")
	err = validateType(int(1), NumberType)
	assert.NoError(t, err)

	// assert validation failing for boolean
	err = validateType(int(1), BooleanType)
	assert.ErrorContains(t, err, "expected type boolean, but value is 1")
	err = validateType(float64(1), BooleanType)
	assert.ErrorContains(t, err, "expected type boolean, but value is 1")
	err = validateType("abc", BooleanType)
	assert.ErrorContains(t, err, "expected type boolean, but value is \"abc\"")

	// assert validation failing for string
	err = validateType(int(1), StringType)
	assert.ErrorContains(t, err, "expected type string, but value is 1")
	err = validateType(float64(1), StringType)
	assert.ErrorContains(t, err, "expected type string, but value is 1")
	err = validateType(false, StringType)
	assert.ErrorContains(t, err, "expected type string, but value is false")
}

func TestValuesEqual(t *testing.T) {
	assert.True(t, valuesEqual(float64(3), int64(3)))
	assert.True(t, valuesEqual(int(3), float32(3)))
	assert.True(t, valuesEqual(int64(1<<62+1), int64(1<<62+1)))
	assert.True(t, valuesEqual(float64(1.5), float64(1.5)))
	assert.True(t, valuesEqual("abc", "abc"))
	assert.True(t, valuesEqual(nil, nil))

	assert.True(t, valuesEqual(uint64(1<<63), 0x1p63))
	assert.True(t, valuesEqual([]any{"a"}, []any{"a"}))

	assert.False(t, valuesEqual(int64(1<<62+1), int64(1<<62)))
	assert.False(t, valuesEqual(float64(1<<53), int64(1<<53+1)))
	assert.False(t, valuesEqual(0x1p63, int64(math.MaxInt64)))
	assert.False(t, valuesEqual(int64(1<<62+1), uint64(1<<62)))
	assert.False(t, valuesEqual(math.NaN(), math.NaN()))
	assert.False(t, valuesEqual([]any{"a"}, []any{"b"}))
	assert.False(t, valuesEqual(float64(3.5), int64(3)))
	assert.False(t, valuesEqual("3", int64(3)))
	assert.False(t, valuesEqual(true, int64(1)))
	assert.False(t, valuesEqual(nil, int64(0)))
}
