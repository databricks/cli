package deployplan

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsPlaintextCredential(t *testing.T) {
	for _, name := range []string{
		"openai_api_key_plaintext",
		"config.served_entities[0].external_model.openai_config.openai_api_key_plaintext",
		"token_plaintext",
		"plaintext",
		"api_key.plaintext",
		"providers[0].client_secret.plaintext",
		"password",
		"docker_image.basic_auth.password",
		"log_analytics_primary_key",
		"cluster_log_conf.log_analytics_info.log_analytics_primary_key",
	} {
		assert.True(t, IsPlaintextCredential(name), name)
	}
	for _, name := range []string{
		"openai_api_key",
		"token",
		"secret",
		"primary_key",
		"plaintext_suffix",
		"description",
		"api_key_name",
	} {
		assert.False(t, IsPlaintextCredential(name), name)
	}
}

// Every field of the bundle schema whose description says it holds a
// credential in plain text, or that is a password, matches
// IsPlaintextCredential. A field added to the schema later fails this test
// until the rule covers it.
func TestPlaintextCredentialsCoverSchema(t *testing.T) {
	data, err := os.ReadFile("../schema/jsonschema.json")
	require.NoError(t, err)
	var schema any
	require.NoError(t, json.Unmarshal(data, &schema))

	credential := regexp.MustCompile(`(?i)plaintext|password|primary key for the azure log analytics`)
	reference := regexp.MustCompile(`(?i)secret key reference|reference your|name of|header name`)
	found := 0
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if props, ok := v["properties"].(map[string]any); ok {
				for name, prop := range props {
					p, _ := prop.(map[string]any)
					description, _ := p["description"].(string)
					first := firstSentence(description)
					// A block that holds a credential prints it under its own
					// key, which matches the rule; only string fields hold one.
					holds := credential.MatchString(name) || credential.MatchString(first)
					if holds && isString(p) && !reference.MatchString(first) {
						found++
						assert.True(t, IsPlaintextCredential(name), "%s: %s", name, firstSentence(description))
					}
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(schema)
	assert.Positive(t, found)
}

// isString reports whether a property of the bundle schema is a string.
func isString(prop map[string]any) bool {
	return prop["$ref"] == "#/$defs/string"
}

func firstSentence(s string) string {
	if before, _, ok := strings.Cut(s, "."); ok {
		return before
	}
	return s
}
