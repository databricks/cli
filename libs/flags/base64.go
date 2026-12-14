package flags

import (
	"encoding/base64"
	"errors"

	"github.com/spf13/pflag"
)

// Base64 is a [pflag.Value] that sets a bytes field of a request of the modular Go SDK
// (github.com/databricks/sdk-go) from the base64 text that the classic SDK's string
// field takes. Its type is the classic flag's, so its help is the same.
type Base64 struct {
	p *[]byte
}

// Base64Var defines a flag that sets *p to the bytes that its base64 value encodes, as
// fs.StringVar defines one that sets the classic SDK's string field to the text.
func Base64Var(fs *pflag.FlagSet, p *[]byte, name, usage string) {
	fs.Var(&Base64{p: p}, name, usage)
}

// errNotCanonicalBase64 is the error of a value that DecodeBase64 refuses.
var errNotCanonicalBase64 = errors.New(
	"must be standard base64 with padding and without line breaks")

// DecodeBase64 returns the bytes that s encodes, or nil for "". It accepts only the
// canonical text, which sdk-go encodes the bytes back to, so that the request holds the
// text that the classic SDK sends. It refuses any other text, which the classic SDK
// sends as it is: text that isn't standard base64, such as unpadded or URL-safe base64,
// and base64 whose bytes encode back to other text, such as one with line breaks. nil
// leaves the field out of the request, as the classic SDK leaves out "".
func DecodeBase64(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || base64.StdEncoding.EncodeToString(b) != s {
		return nil, errNotCanonicalBase64
	}
	if len(b) == 0 {
		return nil, nil
	}
	return b, nil
}

func (v *Base64) String() string {
	// Read the field each time, as the classic flag does, since --json can set it too.
	return base64.StdEncoding.EncodeToString(*v.p)
}

func (v *Base64) Set(s string) error {
	b, err := DecodeBase64(s)
	if err != nil {
		return err
	}
	*v.p = b
	return nil
}

func (v *Base64) Type() string {
	return "string"
}
