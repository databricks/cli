package flags

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/databricks-sdk-go/marshal"
)

type JsonFlag struct {
	raw    []byte
	source string

	// "@-" defers reading stdin to the first use of the value, so flag
	// parsing for --help and shell completion does not wait for EOF.
	pendingStdin bool
	stdinErr     error
	// stdin is the stream "@-" reads; the root command sets it to the
	// command's input stream. Nil means os.Stdin.
	stdin io.Reader
}

// SetStdin sets the stream that "@-" reads.
func (j *JsonFlag) SetStdin(r io.Reader) {
	j.stdin = r
}

func (j *JsonFlag) String() string {
	return fmt.Sprintf("JSON (%d bytes)", len(j.raw))
}

// TODO: Command.MarkFlagFilename()
func (j *JsonFlag) Set(v string) error {
	if v == "" {
		return errors.New("expected inline JSON or @path/to/file, got an empty string")
	}
	// A later --json replaces an earlier "@-" that was not read yet.
	j.pendingStdin = false
	j.stdinErr = nil
	// Load request from file if it starts with '@' (like curl).
	if v[0] != '@' {
		j.raw = []byte(v)
		j.source = "(inline)"
		return nil
	}
	filePath := v[1:]
	// "@-" reads standard input, as in curl. A file named "-" is still
	// reachable as "@./-".
	if filePath == "-" {
		j.raw = nil
		j.source = "(stdin)"
		j.pendingStdin = true
		return nil
	}
	buf, err := os.ReadFile(filePath)
	j.source = filePath
	if err != nil {
		return fmt.Errorf("read %s: %w", filePath, err)
	}
	j.raw = buf
	return nil
}

// readStdin reads the value of "@-" once and returns the read error, if any.
func (j *JsonFlag) readStdin() error {
	if j.pendingStdin {
		j.pendingStdin = false
		in := j.stdin
		if in == nil {
			in = os.Stdin
		}
		buf, err := io.ReadAll(in)
		if err != nil {
			j.stdinErr = fmt.Errorf("read stdin: %w", err)
		} else {
			j.raw = buf
		}
	}
	return j.stdinErr
}

func (j *JsonFlag) Unmarshal(v any) diag.Diagnostics {
	if err := j.readStdin(); err != nil {
		return diag.FromErr(err)
	}
	if j.raw == nil {
		return nil
	}

	dv, err := jsonloader.LoadJSON(j.raw, j.source)
	if err != nil {
		return diag.FromErr(err)
	}

	// First normalize the input data.
	// It will convert all the values to the correct types.
	// For example string literals for booleans and integers will be converted to the correct types.
	nv, diags := convert.Normalize(v, dv)
	if diags.HasError() {
		return diags
	}

	if !nv.IsValid() {
		kind := reflect.TypeOf(v).Kind()
		if kind == reflect.Pointer {
			kind = reflect.TypeOf(v).Elem().Kind()
		}

		var expectedJsonType string
		switch kind {
		case reflect.Struct, reflect.Map:
			expectedJsonType = "object"
		case reflect.Slice:
			expectedJsonType = "array"
		default:
			expectedJsonType = "string"
		}

		return diags.Append(diag.Diagnostic{
			Severity: diag.Error,
			Summary:  "Invalid command input",
			Detail:   fmt.Sprintf("expected JSON %s, received %s", expectedJsonType, dv.Kind()),
		})
	}

	// Then marshal the normalized data to the output.
	// It will serialize all set data with the correct types.
	data, err := json.Marshal(nv.AsAny())
	if err != nil {
		return diags.Extend(diag.FromErr(err))
	}

	kind := reflect.ValueOf(v).Kind()
	if kind == reflect.Pointer {
		kind = reflect.ValueOf(v).Elem().Kind()
	}

	if kind == reflect.Struct {
		// Finally unmarshal the normalized data to the output.
		// It will fill in the ForceSendFields field if the struct contains it.
		err = marshal.Unmarshal(data, v)
		if err != nil {
			return diags.Extend(diag.FromErr(err))
		}
	} else {
		// If the output is not a struct, just unmarshal the data to the output.
		err = json.Unmarshal(data, v)
		if err != nil {
			return diags.Extend(diag.FromErr(err))
		}
	}

	return diags
}

func (j *JsonFlag) Type() string {
	return "JSON"
}

// Source is the name that diagnostics give the value's location: "(inline)",
// "(stdin)" or the file path.
func (j *JsonFlag) Source() string {
	return j.source
}

// Raw returns the raw JSON bytes the flag was set to, or nil when the flag
// was not provided. It returns the error when "@-" failed to read stdin, so
// a failed read is not mistaken for an unset flag. Exposed so command
// overrides can do shape-level validation before the generated Unmarshal call.
func (j *JsonFlag) Raw() ([]byte, error) {
	if err := j.readStdin(); err != nil {
		return nil, err
	}
	return j.raw, nil
}

// Validate parses the JSON for well-formedness and returns the same positioned
// error Unmarshal would (including the @file source in the location), without
// decoding it into a value. Callers that send the raw bytes verbatim use this
// to keep client-side validation. Returns nil when the flag was not set.
func (j *JsonFlag) Validate() error {
	if err := j.readStdin(); err != nil {
		return err
	}
	if j.raw == nil {
		return nil
	}
	_, err := jsonloader.LoadJSON(j.raw, j.source)
	return err
}

// RejectWrappedJSON returns a clear client-side error when the --json body
// is a top-level object containing outerKey. It detects the common mistake
// of wrapping the body in '{"<outerKey>": ...}' when the flag binds to the
// inner object (the SDK request type's JSON-tagged outer field). Returns
// nil when the flag is unset, when the body isn't an object, or when no
// outerKey is present at the top level. Returns the read error when "@-"
// failed to read stdin.
//
// example, if non-empty, is appended to the error as a hint at the correct
// shape. Callers typically construct it as a self-contained command line.
//
// This is the shared helper used by the postgres command overrides; the
// same inner-body --json shape exists across siblings like create-branch,
// create-database, create-endpoint, and create-project.
func (j *JsonFlag) RejectWrappedJSON(outerKey, example string) error {
	raw, err := j.Raw()
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		// Defer non-object inputs to the generated unmarshal so its
		// diagnostics render the original parse error.
		return nil //nolint:nilerr
	}
	if _, found := top[outerKey]; !found {
		return nil
	}
	msg := fmt.Sprintf("--json should NOT be wrapped in '{%q: ...}'.\n\n"+
		"The flag binds to the inner object — supply its fields directly.", outerKey)
	if example != "" {
		msg += "\n\nExample:\n\n  " + example
	}
	return fmt.Errorf("%s", msg)
}
