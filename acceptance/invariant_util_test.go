// Small helpers for TestInvariant: $VAR expansion of config templates and env map conversion.

package acceptance_test

import (
	"slices"
	"strings"
)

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
