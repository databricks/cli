package flags

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/spf13/pflag"
)

// Base64 is a [pflag.Value] that sets a bytes field of a request of the modular Go SDK
// (github.com/databricks/sdk-go) from the base64 text that the classic SDK's string
// field takes. Its type is the classic flag's, so its help is the same.
type Base64 struct {
	p      *[]byte
	decode func(string) ([]byte, error)
}

// Base64Var defines a flag that sets *p to the bytes that decode returns for its value,
// as fs.StringVar defines one that sets the classic SDK's string field to the text.
// decode takes the text that the field's server takes, such as DecodeJacksonBase64.
func Base64Var(
	fs *pflag.FlagSet, p *[]byte, name, usage string, decode func(string) ([]byte, error),
) {
	fs.Var(&Base64{p: p, decode: decode}, name, usage)
}

func (v *Base64) String() string {
	// Read the field each time, as the classic flag does, since --json can set it too.
	return base64.StdEncoding.EncodeToString(*v.p)
}

func (v *Base64) Set(s string) error {
	b, err := v.decode(s)
	if err != nil {
		return err
	}
	*v.p = b
	return nil
}

func (v *Base64) Type() string {
	return "string"
}

var errNotBase64OrBase64URL = errors.New("must be standard or URL-safe base64")

// DecodeBase64OrBase64URL returns the bytes of s in standard or URL-safe base64 (RFC
// 4648 sections 4 and 5), with or without padding, as java.util.Base64's basic and URL
// decoders take it: padding, when s has it, completes the last group of 4 characters,
// and s holds no other character outside the alphabet, such as a line break. The bits
// that padding discards may be nonzero. An empty s gives nil, which sdk-go leaves out of
// the request, as the classic command leaves out an empty etag.
func DecodeBase64OrBase64URL(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	// Go's decoders skip line breaks, which java.util.Base64 refuses.
	if strings.ContainsAny(s, "\r\n") {
		return nil, errNotBase64OrBase64URL
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		if !strings.HasSuffix(s, "=") {
			enc = enc.WithPadding(base64.NoPadding)
		}
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errNotBase64OrBase64URL
}

// DecodeProtoJSONBase64 returns the bytes of s in standard or URL-safe base64 (RFC 4648
// sections 4 and 5), as protobuf-java's JsonFormat decodes a bytes field: it tries
// Guava's base64() and then its base64Url(), each of which drops every trailing "=" and
// then refuses a last group of 4 characters that holds one character, and any other
// character outside its alphabet, such as a line break. The bits that the last group
// discards may be nonzero.
func DecodeProtoJSONBase64(s string) ([]byte, error) {
	// Go's decoders skip line breaks, which Guava refuses.
	if strings.ContainsAny(s, "\r\n") {
		return nil, errNotBase64OrBase64URL
	}
	s = strings.TrimRight(s, "=")
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errNotBase64OrBase64URL
}

var errNotJacksonBase64 = errors.New("must be standard base64 with padding")

// DecodeJacksonBase64 returns the bytes of s in standard base64 with padding, as the
// default Base64Variant of Jackson, MIME-NO-LINEFEEDS, decodes a JSON string: s is
// groups of 4 characters, any of which can end in padding, and characters up to U+0020,
// such as line breaks and spaces, can come before each group and after the last one.
// The bits that padding discards may be nonzero.
func DecodeJacksonBase64(s string) ([]byte, error) {
	var b []byte
	for {
		for s != "" && s[0] <= ' ' {
			s = s[1:]
		}
		if s == "" {
			return b, nil
		}
		if len(s) < 4 {
			return nil, errNotJacksonBase64
		}
		// A line break inside the group leaves DecodeString fewer than 4 characters, which
		// it refuses.
		group, err := base64.StdEncoding.DecodeString(s[:4])
		if err != nil {
			return nil, errNotJacksonBase64
		}
		b = append(b, group...)
		s = s[4:]
	}
}
