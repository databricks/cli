package decodebench

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/decodebench/gen"
	"github.com/databricks/cli/internal/decodebench/schema"
	"github.com/databricks/cli/internal/decodebench/table"
)

// TestGeneratedUpToDate fails when the config or SDK structs changed since
// the last `go run ./internal/decodebench/cmd/codegen`. Without it a new SDK
// field is reported as unknown by gen and table_*, and a changed field type
// makes table_unsafe write the wrong kind into memory.
func TestGeneratedUpToDate(t *testing.T) {
	want := schema.Build(reflect.TypeFor[config.Root]()).Fingerprint()
	if gen.SchemaFingerprint != want {
		t.Errorf("gen is stale: %s != %s", gen.SchemaFingerprint, want)
	}
	if table.SchemaFingerprint != want {
		t.Errorf("table is stale: %s != %s", table.SchemaFingerprint, want)
	}
}
