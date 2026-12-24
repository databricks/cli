package flags

import (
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
	Base64Var(modular, &field, "etag", "Usage of the field.", DecodeBase64OrBase64URL)
	assert.Equal(t, classic.FlagUsages(), modular.FlagUsages())
}

func TestBase64VarSetsTheBytesOfItsDecoder(t *testing.T) {
	var field []byte
	fs := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	Base64Var(fs, &field, "etag", "", DecodeBase64OrBase64URL)
	require.NoError(t, fs.Parse([]string{"--etag", "ZWNobyB-Pn4_"}))
	assert.Equal(t, []byte("echo ~>~?"), field)
	// The flag prints the canonical base64 that sdk-go sends.
	assert.Equal(t, "ZWNobyB+Pn4/", fs.Lookup("etag").Value.String())
}

func TestBase64VarRefusesWhatItsDecoderRefuses(t *testing.T) {
	var field []byte
	fs := pflag.NewFlagSet("modular", pflag.ContinueOnError)
	Base64Var(fs, &field, "etag", "", DecodeBase64OrBase64URL)
	err := fs.Parse([]string{"--etag", "ZWNo\nbyBoaQ=="})
	assert.EqualError(t, err, `invalid argument "ZWNo\nbyBoaQ==" for "--etag" flag: `+
		"must be standard or URL-safe base64")
	assert.Nil(t, field)
}

// The cases named after a probe are what the AI Gateway server answered for an etag
// query parameter of `ai-gateway delete-mcp-service --etag` on the classic command
// (databricks/cli#8853): it takes each of them but the line break.
func TestDecodeBase64OrBase64URL(t *testing.T) {
	testCases := []struct {
		name  string
		value string
		want  []byte
	}{
		{
			name:  "probe: canonical",
			value: "ZWNobyBoaQ==",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: unpadded",
			value: "ZWNobyBoaQ",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: URL-safe",
			value: "ZWNobyB-Pn4_",
			want:  []byte("echo ~>~?"),
		},
		{
			name:  "probe: plain text that is URL-safe base64",
			value: "etag-1",
			want:  []byte{0x7a, 0xd6, 0xa0, 0xfb},
		},
		{
			name:  "probe: nonzero padding bits",
			value: "ZWNobyBoaR==",
			want:  []byte("echo hi"),
		},
		{
			name:  "URL-safe with padding",
			value: "ZWNobyB-Pg==",
			want:  []byte("echo ~>"),
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := DecodeBase64OrBase64URL(tc.value)
			require.NoError(t, err)
			assert.Equal(t, tc.want, b)
		})
	}
}

// An empty etag decodes to nil, which sdk-go leaves out of the query, where it sends an
// empty slice as an empty etag. assert.Equal can't tell the two apart.
func TestDecodeBase64OrBase64URLGivesNilForEmpty(t *testing.T) {
	b, err := DecodeBase64OrBase64URL("")
	require.NoError(t, err)
	assert.Nil(t, b)
}

// java.util.Base64's basic and URL decoders refuse each of these.
func TestDecodeBase64OrBase64URLRefuses(t *testing.T) {
	testCases := []struct {
		name  string
		value string
	}{
		{
			name:  "probe: a line break",
			value: "ZWNo\nbyBoaQ==",
		},
		{
			name:  "a trailing line break",
			value: "ZWNobyBoaQ==\n",
		},
		{
			name:  "a space",
			value: "ZWNo byBoaQ==",
		},
		{
			name:  "padding that doesn't complete the last group",
			value: "ZWNobyBoaQ=",
		},
		{
			name:  "padding past the last group",
			value: "ZWNobyBoaQ===",
		},
		{
			name:  "padding before the last group",
			value: "aQ==aQ==",
		},
		{
			name:  "one character in the last group",
			value: "ZWNob",
		},
		{
			name:  "standard and URL-safe characters together",
			value: "ZWNobyB+Pn4_",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeBase64OrBase64URL(tc.value)
			assert.EqualError(t, err, "must be standard or URL-safe base64")
		})
	}
}

// The cases named after a probe are etags in the body of `ai-gateway create-skill --json`
// on the classic command that the AI Gateway server on dogfood took: it answered 404 for
// the missing schema instead of a 400 from its JSON parser. `create-mcp-service`,
// `create-model-provider-service` and `create-model-service` took the same ones.
func TestDecodeProtoJSONBase64(t *testing.T) {
	testCases := []struct {
		name  string
		value string
		want  []byte
	}{
		{
			name:  "probe: canonical",
			value: "ZWNobyBoaQ==",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: unpadded",
			value: "ZWNobyBoaQ",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: padding that doesn't complete the last group",
			value: "ZWNobyBoaQ=",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: padding past the last group",
			value: "ZWNobyBoaQ===",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: padding after a whole group",
			value: "ZWNobyBo====",
			want:  []byte("echo h"),
		},
		{
			name:  "probe: URL-safe",
			value: "ZWNobyB-Pn4_",
			want:  []byte("echo ~>~?"),
		},
		{
			name:  "probe: standard characters that aren't URL-safe",
			value: "ZWNobyB+Pn4/",
			want:  []byte("echo ~>~?"),
		},
		{
			name:  "probe: URL-safe with short padding",
			value: "ZWNobyB-Pg=",
			want:  []byte("echo ~>"),
		},
		{
			name:  "probe: plain text that is URL-safe base64",
			value: "etag-1",
			want:  []byte{0x7a, 0xd6, 0xa0, 0xfb},
		},
		{
			name:  "probe: nonzero padding bits",
			value: "ZWNobyBoaR==",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: empty",
			value: "",
			want:  []byte{},
		},
		{
			name:  "probe: only padding",
			value: "==",
			want:  []byte{},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := DecodeProtoJSONBase64(tc.value)
			require.NoError(t, err)
			assert.Equal(t, tc.want, b)
		})
	}
}

// Each case is an etag in the body of `ai-gateway create-skill --json` on the classic
// command that the AI Gateway server on dogfood refused with 400 MALFORMED_REQUEST and a
// Guava BaseEncoding$DecodingException.
func TestDecodeProtoJSONBase64Refuses(t *testing.T) {
	testCases := []struct {
		name  string
		value string
	}{
		{
			name:  "probe: a line break",
			value: "ZWNo\nbyBoaQ==",
		},
		{
			name:  "probe: a carriage return",
			value: "ZWNo\rbyBoaQ==",
		},
		{
			name:  "probe: a trailing line break",
			value: "ZWNobyBoaQ==\n",
		},
		{
			name:  "probe: a leading tab",
			value: "\tZWNobyBoaQ==",
		},
		{
			name:  "probe: plain text with a space",
			value: "echo hi",
		},
		{
			name:  "probe: padding before the last group",
			value: "aQ==aQ==",
		},
		{
			name:  "probe: one character in the last group",
			value: "ZWNob",
		},
		{
			name:  "probe: one character in the last group before padding",
			value: "ZWNobyBoa===",
		},
		{
			name:  "probe: one character after the padding",
			value: "ZWNobyBoaQ==a",
		},
		{
			name:  "probe: standard and URL-safe characters together",
			value: "ZWNobyB-Pn4/",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeProtoJSONBase64(tc.value)
			assert.EqualError(t, err, "must be standard or URL-safe base64")
		})
	}
}

// The cases named after a probe are what the global init scripts server answered for
// the script of `global-init-scripts create` on the classic command
// (databricks/cli#8853): it takes each of them. The apps server on dogfood takes each case
// as the thumbnail of `apps update-app-thumbnail --json` on the classic command: its JSON
// parser took them, and it answered 404 for the missing app, or 400 `Thumbnail bytes
// cannot be empty` for the empty and the whitespace-only one.
func TestDecodeJacksonBase64(t *testing.T) {
	testCases := []struct {
		name  string
		value string
		want  []byte
	}{
		{
			name:  "probe: canonical",
			value: "ZWNobyBoaQ==",
			want:  []byte("echo hi"),
		},
		{
			name:  "probe: a line break between groups",
			value: "ZWNobyBmaXJz\ndCBsaW5l",
			want:  []byte("echo first line"),
		},
		{
			name:  "probe: nonzero padding bits",
			value: "ZWNobyBoaR==",
			want:  []byte("echo hi"),
		},
		{
			name: "probe: empty",
		},
		{
			name:  "spaces, tabs and line breaks around the groups",
			value: " \tZWNo\r\n byBo aQ==\n",
			want:  []byte("echo hi"),
		},
		{
			name:  "padding before the last group",
			value: "aQ==aQ==",
			want:  []byte("ii"),
		},
		{
			name:  "only whitespace",
			value: " \n",
		},
		{
			name:  "standard characters that aren't URL-safe",
			value: "ZWNobyB+Pn4/",
			want:  []byte("echo ~>~?"),
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := DecodeJacksonBase64(tc.value)
			require.NoError(t, err)
			assert.Equal(t, tc.want, b)
		})
	}
}

// The cases named after a probe are scripts that the global init scripts server refused
// with 400 MALFORMED_REQUEST (databricks/cli#8853); Jackson refuses each of the others.
// The apps server on dogfood refused each case as the thumbnail of `apps
// update-app-thumbnail --json` on the classic command with 400 MALFORMED_REQUEST.
func TestDecodeJacksonBase64Refuses(t *testing.T) {
	testCases := []struct {
		name  string
		value string
	}{
		{
			name:  "probe: unpadded",
			value: "ZWNobyBoaQ",
		},
		{
			name:  "probe: URL-safe",
			value: "ZWNobyB-Pn4_",
		},
		{
			name:  "probe: plain text",
			value: "echo hi",
		},
		{
			name:  "a line break inside a group",
			value: "ZWN\nobyBoaQ==",
		},
		{
			name:  "a space inside a group",
			value: "ZWN obyBoaQ==",
		},
		{
			name:  "padding that doesn't complete the group",
			value: "ZWNobyBoaQ=",
		},
		{
			name:  "padding past the last group",
			value: "ZWNobyBoaQ===",
		},
		{
			name:  "only padding",
			value: "=",
		},
		{
			name:  "padding at the start of a group",
			value: "ZWNo=yBoaQ==",
		},
		{
			name:  "one character after the last group",
			value: "ZWNobyBoaQ==a",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeJacksonBase64(tc.value)
			assert.EqualError(t, err, "must be standard base64 with padding")
		})
	}
}
