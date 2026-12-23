package internal

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// filteredEnvMatrix returns a copy of matrix with values removed by exclude rules whose
// conditions all name one key: such a rule drops each value of that key it matches.
// Rules naming several keys (pruning specific combinations) are left for runtime and
// do not affect the per-key value lists.
// Keys with an empty value list are preserved as-is: an empty list signals
// an intentional override that clears an inherited matrix variable.
func filteredEnvMatrix(matrix, exclude map[string][]string) map[string][]string {
	if len(exclude) == 0 {
		return matrix
	}
	result := maps.Clone(matrix)
	for _, conditions := range exclude {
		k, ok := singleKey(conditions)
		if !ok {
			continue
		}
		if vals, exists := result[k]; exists && len(vals) > 0 {
			result[k] = slices.DeleteFunc(slices.Clone(vals), func(v string) bool {
				return matchesExclusionRule([]string{k + "=" + v}, conditions)
			})
		}
	}
	return result
}

// singleKey returns the key all conditions name, if they name exactly one.
func singleKey(conditions []string) (string, bool) {
	key := ""
	for _, c := range conditions {
		k, _, ok := strings.Cut(c, "=")
		if !ok || (key != "" && k != key) {
			return "", false
		}
		key = k
	}
	return key, key != ""
}

const MaterializedConfigFile = "out.test.toml"

// GenerateMaterializedConfig creates a TOML representation of the configuration fields
// that determine where and how a test is executed.
func GenerateMaterializedConfig(config *TestConfig) string {
	var buf strings.Builder

	writeBool(&buf, "Cloud", config.Cloud)
	writeBool(&buf, "CloudSlow", config.CloudSlow)
	writeBool(&buf, "Litebox", config.Litebox)
	writeBool(&buf, "RunsOnDbr", config.RunsOnDbr)
	writeBool(&buf, "JobTaskRuntime", config.JobTaskRuntime)
	if config.Phase != 0 {
		fmt.Fprintf(&buf, "Phase = %d\n", config.Phase)
	}

	for _, k := range slices.Sorted(maps.Keys(config.GOOS)) {
		fmt.Fprintf(&buf, "GOOS.%s = %v\n", k, config.GOOS[k])
	}
	for _, k := range slices.Sorted(maps.Keys(config.CloudEnvs)) {
		fmt.Fprintf(&buf, "CloudEnvs.%s = %v\n", k, config.CloudEnvs[k])
	}
	envMatrix := filteredEnvMatrix(config.EnvMatrix, config.EnvMatrixExclude)
	for _, k := range slices.Sorted(maps.Keys(envMatrix)) {
		writeTomlStringArray(&buf, "EnvMatrix."+k, envMatrix[k])
	}

	return buf.String()
}

func writeBool(buf *strings.Builder, key string, v *bool) {
	if v != nil {
		fmt.Fprintf(buf, "%s = %v\n", key, *v)
	}
}

// writeTomlStringArray writes a TOML string array. Arrays with more than 3 elements
// use one element per line for readability.
func writeTomlStringArray(buf *strings.Builder, key string, vals []string) {
	if len(vals) > 3 {
		fmt.Fprintf(buf, "%s = [\n", key)
		for i, v := range vals {
			if i < len(vals)-1 {
				fmt.Fprintf(buf, "  %s,\n", tomlQuote(v))
			} else {
				fmt.Fprintf(buf, "  %s\n", tomlQuote(v))
			}
		}
		buf.WriteString("]\n")
		return
	}
	fmt.Fprintf(buf, "%s = [", key)
	for i, v := range vals {
		if i > 0 {
			buf.WriteString(", ")
		}
		buf.WriteString(tomlQuote(v))
	}
	buf.WriteString("]\n")
}

// tomlQuote returns a TOML basic string literal for s using JSON encoding,
// whose escape sequences (\", \\, \n, \r, \t, \uXXXX) are all valid in TOML.
func tomlQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
