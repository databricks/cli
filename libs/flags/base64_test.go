package flags

import (
	"fmt"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBase64VarHasTheHelpOfAStringFlag(t *testing.T) {
	classic := pflag.NewFlagSet("classic", pflag.ContinueOnError)
	var text string
	classic.StringVar(&text, "etag", text, "Usage of the field.")
	modular := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	var field []byte
	Base64Var(modular, &field, "etag", "Usage of the field.")
	assert.Equal(t, classic.FlagUsages(), modular.FlagUsages())
}

func TestBase64VarDecodesCanonicalBase64(t *testing.T) {
	testCases := []struct {
		name  string
		value string
		want  []byte
	}{
		{
			name:  "padded",
			value: "aGk=",
			want:  []byte("hi"),
		},
		{
			name:  "a length that needs no padding",
			value: "aGV5",
			want:  []byte("hey"),
		},
		{
			name:  "bytes that aren't UTF-8",
			value: "/+8=",
			want:  []byte{0xff, 0xef},
		},
		{
			// The classic SDK leaves out an empty string, and sdk-go a nil field.
			name:  "empty",
			value: "",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var field []byte
			fs := pflag.NewFlagSet("modular", pflag.ContinueOnError)
			Base64Var(fs, &field, "etag", "")
			require.NoError(t, fs.Parse([]string{"--etag", tc.value}))
			assert.Equal(t, tc.want, field)
			// The flag prints the text that the classic flag holds.
			assert.Equal(t, tc.value, fs.Lookup("etag").Value.String())
		})
	}
}

// The classic SDK sends each of these as it is, and sdk-go would send other text.
func TestBase64VarRefusesOtherText(t *testing.T) {
	testCases := []struct {
		name  string
		value string
	}{
		{
			name:  "not base64",
			value: "etag-1",
		},
		{
			name:  "unpadded",
			value: "aGk",
		},
		{
			name:  "URL-safe",
			value: "_-8=",
		},
		{
			name:  "a line break",
			value: "aGV5\naGk=",
		},
		{
			name:  "a trailing line break",
			value: "aGk=\n",
		},
		{
			name:  "nonzero padding bits",
			value: "aGl=",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var field []byte
			fs := pflag.NewFlagSet("modular", pflag.ContinueOnError)
			Base64Var(fs, &field, "etag", "")
			err := fs.Parse([]string{"--etag", tc.value})
			assert.EqualError(t, err, fmt.Sprintf(`invalid argument %q for "--etag" flag: `+
				"must be standard base64 with padding and without line breaks", tc.value))
			assert.Nil(t, field)
		})
	}
}

func TestDecodeBase64(t *testing.T) {
	b, err := DecodeBase64("aGk=")
	require.NoError(t, err)
	assert.Equal(t, []byte("hi"), b)

	b, err = DecodeBase64("")
	require.NoError(t, err)
	assert.Nil(t, b)

	_, err = DecodeBase64("aGk")
	assert.EqualError(t, err, "must be standard base64 with padding and without line breaks")
}
