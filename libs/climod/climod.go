// Package climod holds the mapping in .codegen/climod/.codegen/cli.json, which
// genkit's cli-mod mode generates from the API model of the modular Go SDK
// (github.com/databricks/sdk-go). Its structs have no JSON tags, so the CLI
// reads each field's JSON name and JSON type from this mapping instead.
//
// The JSON tags and the Type values below are the contract with genkit
// (deco/genkit/rendering/climod/types.go in Universe).
package climod

// Mapping is the root document of cli.json.
type Mapping struct {
	// Schemas holds every message that MarshalJSON writes, keyed by
	// "<package path>.<Go type>", for example "postgres/v1.BranchSpec".
	Schemas map[string]*Schema `json:"schemas"`

	// Enums holds every enum, keyed like Schemas.
	Enums map[string]*Enum `json:"enums"`
}

// Schema is one message.
type Schema struct {
	// Fields are keyed by the JSON name that MarshalJSON writes. A oneof member
	// is a field of its own, as MarshalJSON writes it.
	Fields map[string]*Field `json:"fields"`
}

// Field is one JSON field of a message.
type Field struct {
	// Go is the field's path in the Go struct. A oneof member's path goes
	// through its oneof field, for example "Expiration.Ttl".
	Go string `json:"go"`

	// Pointer reports whether the Go field is a pointer.
	Pointer bool `json:"pointer,omitempty"`

	// OneofVariant is the Go type that the oneof field holds when this member
	// is set, for example "BranchSpec_Expiration_Ttl".
	OneofVariant string `json:"oneof_variant,omitempty"`

	// Type is the field's JSON type. Items is the type of each element of an
	// array and of each value of a map.
	Type  Type `json:"type"`
	Items Type `json:"items,omitempty"`

	// Int64 and Float32 give the Go size of an integer or a number, or of the
	// items of one.
	Int64   bool `json:"int64,omitempty"`
	Float32 bool `json:"float32,omitempty"`

	// Ref is the Schemas key of an object, or of the items of an array or map. An
	// object without one is a Struct, a map of any JSON values.
	Ref string `json:"ref,omitempty"`

	// Enum is the Enums key of a string that holds an enum, or of the items of
	// an array or map.
	Enum string `json:"enum,omitempty"`
}

// Type is a JSON type in the mapping.
type Type string

const (
	TypeString  Type = "string"
	TypeInteger Type = "integer"
	TypeNumber  Type = "number"
	TypeBoolean Type = "boolean"
	TypeObject  Type = "object"
	TypeArray   Type = "array"
	TypeMap     Type = "map"

	// TypeAny is any JSON value.
	TypeAny Type = "any"

	// Well-known types and bytes, each written as one JSON string.
	TypeTimestamp Type = "timestamp"
	TypeDuration  Type = "duration"
	TypeFieldMask Type = "field_mask"
	TypeBytes     Type = "bytes"
)

// Enum is one enum.
type Enum struct {
	// Go is the enum's Go type, for example "EndpointType".
	Go string `json:"go"`

	// Values are in the order of the proto, without its zero value.
	Values []EnumValue `json:"values"`
}

// EnumValue is one value of an enum.
type EnumValue struct {
	// Wire is the value that MarshalJSON writes, for example
	// "ENDPOINT_TYPE_READ_WRITE".
	Wire string `json:"wire"`

	// Go is the Go constant, for example "EndpointType_EndpointTypeReadWrite".
	Go string `json:"go"`
}
