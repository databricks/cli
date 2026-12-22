package acceptance_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// invariantPortedHelpersHash pins the helpers in bin/ that TestInvariant ports to Go. See
// TestInvariantPortedHelpersPinned.
const invariantPortedHelpersHash = "1a6e50f385b4a60dfa06ec2b8ecf8943c85cfc74b44de676bbced896c34fb221"

// TestInvariantPortedHelpersPinned fails when a helper in bin/ that TestInvariant ports to Go
// changes, so the change is ported too: other tests still run the helpers, and TestInvariant
// would keep passing on the old behavior. The ports: replayTFState
// (invariant_tfstate_test.go) of replay_tfstate.py, envsubstString of envsubst.py, and the
// feature_spec init hook (runConfigInitHook) of create_feature_spec_fixtures.py.
func TestInvariantPortedHelpersPinned(t *testing.T) {
	h := sha256.New()
	for _, name := range []string{"create_feature_spec_fixtures.py", "envsubst.py", "replay_tfstate.py"} {
		path := filepath.Join("bin", name)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		// Line endings differ between checkouts, not between versions of a helper.
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
		h.Write(data)
	}
	got := hex.EncodeToString(h.Sum(nil))
	assert.Equalf(t, invariantPortedHelpersHash, got, "A helper in acceptance/bin that TestInvariant ports to Go changed. Port the change (see TestInvariantPortedHelpersPinned), then set invariantPortedHelpersHash to %q.", got)
}

// envsubstString mirrors acceptance/bin/envsubst.py: expands $VAR and ${VAR}
// while leaving $$VAR and $${VAR} untouched.
func envsubstString(text string, lookup func(string) string) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] != '$' || (i > 0 && text[i-1] == '$') {
			out.WriteByte(text[i])
			i++
			continue
		}
		if i+1 < len(text) && text[i+1] == '{' {
			end := strings.IndexByte(text[i+2:], '}')
			if end > 0 && isEnvIdentifier(text[i+2:i+2+end]) {
				name := text[i+2 : i+2+end]
				out.WriteString(lookup(name))
				i = i + 2 + end + 1
				continue
			}
		} else if i+1 < len(text) && isEnvIdentStart(text[i+1]) {
			j := i + 2
			for j < len(text) && isEnvIdentCont(text[j]) {
				j++
			}
			out.WriteString(lookup(text[i+1 : j]))
			i = j
			continue
		}
		out.WriteByte(text[i])
		i++
	}
	return out.String()
}

func isEnvIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isEnvIdentCont(b byte) bool {
	return isEnvIdentStart(b) || (b >= '0' && b <= '9')
}

func isEnvIdentifier(s string) bool {
	if s == "" || !isEnvIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isEnvIdentCont(s[i]) {
			return false
		}
	}
	return true
}

func mapToEnvSlice(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// --- replay_tfstate.py port ---
