package deployplan

import "strings"

// IsPlaintextCredential reports whether the field at path holds a credential
// given in plain text, which the planner does not redact: the API key of an
// external model of a serving endpoint (openai_api_key_plaintext), the
// plaintext of a model provider service's key (api_key.plaintext), a Docker
// registry password, an Azure Log Analytics key. A field is matched by its own
// name, and inside a block by its key; TestPlaintextCredentialsCoverSchema
// checks the rule against the bundle schema. Fields that hold a reference to a
// Databricks secret instead, such as openai_api_key, do not match.
//
// Anything that prints or stores the values of PlanEntry.Changes must leave
// these fields out.
func IsPlaintextCredential(path string) bool {
	last := path[strings.LastIndex(path, ".")+1:]
	return last == "plaintext" || strings.HasSuffix(last, "_plaintext") || plaintextCredentialNames[last]
}

// plaintextCredentialNames are the other fields that hold a credential in
// plain text.
var plaintextCredentialNames = map[string]bool{
	"password":                  true,
	"log_analytics_primary_key": true,
}

// RedactedValue is what the planner puts in place of the value of a field the
// resource declares as sensitive.
const RedactedValue = "[redacted]"

// IsRedacted reports whether the planner replaced a value with RedactedValue.
func IsRedacted(raw any) bool {
	return raw == RedactedValue
}
