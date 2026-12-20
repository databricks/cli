package streammerge

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// resolvePlain is go-yaml's implicit tag of a plain scalar (go.yaml.in/yaml/v4 internal/libyaml
// resolver.go). The library does not export its resolver, so this is the same table and the same
// checks; the differential test against the library on the whole corpus keeps them in step.
func resolvePlain(s []byte) Tag {
	if len(s) == 0 {
		return TagNull
	}
	switch s[0] {
	case 'y', 'Y', 'n', 'N', 't', 'T', 'f', 'F', 'o', 'O', '~', '<':
		switch string(s) {
		case "true", "True", "TRUE", "false", "False", "FALSE":
			return TagBool
		case "~", "null", "Null", "NULL":
			return TagNull
		case "<<":
			return TagMerge
		}
		return TagStr
	case '.':
		switch string(s) {
		case ".nan", ".NaN", ".NAN", ".inf", ".Inf", ".INF":
			return TagFloat
		}
		if _, err := strconv.ParseFloat(string(s), 64); err == nil {
			return TagFloat
		}
		return TagStr
	case '+', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return resolveNumber(string(s))
	}
	return TagStr
}

func resolveNumber(s string) Tag {
	switch s {
	case "+.inf", "+.Inf", "+.INF", "-.inf", "-.Inf", "-.INF", "-0", "-0.0":
		return TagFloat
	}
	if isTimestamp(s) {
		return TagTimestamp
	}
	plain := strings.ReplaceAll(s, "_", "")
	if _, err := strconv.ParseInt(plain, 0, 64); err == nil {
		return TagInt
	}
	if _, err := strconv.ParseUint(strings.TrimPrefix(plain, "+"), 0, 64); err == nil {
		return TagInt
	}
	if isYAMLFloat(plain) {
		if _, err := strconv.ParseFloat(plain, 64); err == nil {
			return TagFloat
		}
	}
	return TagStr
}

var timestampFormats = []string{
	"2006-1-2T15:4:5.999999999Z07:00",
	"2006-1-2t15:4:5.999999999Z07:00",
	"2006-1-2 15:4:5.999999999",
	"2006-1-2",
}

func isTimestamp(s string) bool {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i != 4 || i == len(s) || s[i] != '-' {
		return false
	}
	for _, f := range timestampFormats {
		if _, err := time.Parse(f, s); err == nil {
			return true
		}
	}
	return false
}

// isYAMLFloat matches ^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$.
func isYAMLFloat(s string) bool {
	i := skipSign(s, 0)
	var n int
	if i < len(s) && s[i] == '.' {
		if i, n = skipDigits(s, i+1); n == 0 {
			return false
		}
	} else {
		if i, n = skipDigits(s, i); n == 0 {
			return false
		}
		if i < len(s) && s[i] == '.' {
			i, _ = skipDigits(s, i+1)
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		if i, n = skipDigits(s, skipSign(s, i+1)); n == 0 {
			return false
		}
	}
	return i == len(s)
}

func skipSign(s string, i int) int {
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		return i + 1
	}
	return i
}

// skipDigits returns the index after the digits at i and how many there were.
func skipDigits(s string, i int) (int, int) {
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i, i - start
}

// yamlFloat is a YAML float as the interpreter reads one: a number, or an infinity or a NaN.
func yamlFloat(s string) (float64, bool) {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, true
	}
	low := strings.ToLower(s)
	inf := math.Inf(1)
	if rest, ok := strings.CutPrefix(low, "-"); ok {
		low, inf = rest, math.Inf(-1)
	} else {
		low = strings.TrimPrefix(low, "+")
	}
	switch low {
	case ".inf":
		return inf, true
	case ".nan":
		return math.NaN(), true
	}
	return 0, false
}
