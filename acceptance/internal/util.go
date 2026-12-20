package internal

import (
	"regexp"
	"strings"
	"sync"
)

// envVarRegexps caches the regexp of each variable SubstituteEnv replaces: every test and
// variant substitutes the same few names.
var envVarRegexps sync.Map // map[string]*regexp.Regexp

func envVarRegexp(key string) *regexp.Regexp {
	if re, ok := envVarRegexps.Load(key); ok {
		return re.(*regexp.Regexp)
	}
	re, _ := envVarRegexps.LoadOrStore(key, regexp.MustCompile(`\$`+key+`\b`))
	return re.(*regexp.Regexp)
}

func SubstituteEnv(value string, env []string) (actual, placeholder string) {
	actual = value
	placeholder = value

	for _, e := range env {
		parts := strings.SplitN(e, "=", 2)
		if len(parts) == 2 {
			key, val := parts[0], parts[1]
			re := envVarRegexp(key)
			actual = re.ReplaceAllString(actual, val)
			placeholder = re.ReplaceAllString(placeholder, "["+key+"]")
		}
	}

	return actual, placeholder
}
