package root

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const flagGenerateSkeleton = "generate-skeleton"

// RegisterGenerateSkeleton adds offline JSON-body generation for the classic SDK
// body type T. Register after constructing the command and applying its overrides.
func RegisterGenerateSkeleton[T any](cmd *cobra.Command) {
	registerGenerateSkeleton(cmd, reflect.TypeFor[T]())
}

func registerGenerateSkeleton(cmd *cobra.Command, bodyType reflect.Type) {
	var mode string
	flags.EnumVar(cmd.Flags(), &mode, flagGenerateSkeleton, "mode",
		`Print a JSON template and exit without authentication (full includes every field you can set; required includes only fields the request type never omits; the API may require more).`,
		"full", "required")
	cmd.Flags().Lookup(flagGenerateSkeleton).NoOptDefVal = "full"

	validateArgs := cmd.Args
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if mode != "" {
			var conflicts []string
			globalFlags := cmd.Root().PersistentFlags()
			cmd.Flags().VisitAll(func(flag *pflag.Flag) {
				if !flag.Changed || flag.Name == flagGenerateSkeleton {
					return
				}
				if globalFlags.Lookup(flag.Name) == flag {
					switch flag.Name {
					case "debug", "log-file", "log-level", "log-format", "output", skillsInvokedFlag, "progress-format":
						return
					}
				}
				conflicts = append(conflicts, "--"+flag.Name)
			})
			slices.Sort(conflicts)
			if len(conflicts) != 0 {
				return fmt.Errorf("--generate-skeleton cannot be combined with %s", strings.Join(conflicts, ", "))
			}
			if cmd.Flags().Changed("output") && OutputType(cmd) != flags.OutputJSON {
				return errors.New("--generate-skeleton requires --output=json; omit --output or select json")
			}
			if len(args) != 0 {
				if len(args) == 1 && (args[0] == "full" || args[0] == "required") {
					return fmt.Errorf("--generate-skeleton cannot be combined with positional arguments; use --generate-skeleton=%s to select the mode", args[0])
				}
				return errors.New("--generate-skeleton cannot be combined with positional arguments")
			}
			return nil
		}
		if validateArgs == nil {
			return nil
		}
		return validateArgs(cmd, args)
	}

	preRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if mode == "" {
			return preRun(cmd, args)
		}
		// Swap RunE only for this run, so overrides applied after registration keep theirs.
		apiCall := cmd.RunE
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			cmd.RunE = apiCall
			skeleton, err := jsonSkeleton(bodyType, mode == "required", skeletonOutputOnlyFields)
			if err != nil {
				return err
			}
			out, err := json.Marshal(skeleton)
			if err != nil {
				return err
			}
			return cmdio.RenderJSONBytes(cmd.Context(), out)
		}
		return nil
	}
}

// jsonSkeleton returns the JSON template of typ. outputOnly maps an SDK type
// ("<package>.<Type>") to the JSON fields only the service sets, which it leaves out.
func jsonSkeleton(typ reflect.Type, requiredOnly bool, outputOnly map[string][]string) (any, error) {
	var skeleton any
	containers := map[*structpath.PatternNode]any{}
	// The struct types whose fields an object holds: its own, and those of the
	// embedded structs that JSON flattens into it.
	owners := map[*structpath.PatternNode][]reflect.Type{}
	err := structwalk.WalkType(typ, func(path *structpath.PatternNode, typ reflect.Type, field *reflect.StructField) bool {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if field != nil {
			if structaccess.IsFlattenedEmbed(*field) {
				owners[path] = append(owners[path], typ)
				return true
			}
			tag := structtag.JSONTag(field.Tag.Get("json"))
			if requiredOnly && (tag.OmitEmpty() || tag.OmitZero()) {
				return false
			}
			if name, ok := path.StringKey(); ok && isOutputOnly(outputOnly, owners[path.Parent()], name) {
				return false
			}
		}
		var value any
		var descend bool
		switch typ.Kind() {
		case reflect.Struct:
			// These are the known string-valued structs used in SDK request bodies.
			// Walking their fields would expose their Go representation, not their
			// scalar JSON shape, so use the same placeholder as a string.
			switch typ {
			case reflect.TypeFor[time.Time](), reflect.TypeFor[sdktime.Time](),
				reflect.TypeFor[duration.Duration](), reflect.TypeFor[fieldmask.FieldMask]():
				value = ""
			default:
				value = map[string]any{}
				descend = true
				owners[path] = append(owners[path], typ)
			}
		case reflect.Slice, reflect.Array:
			if typ == reflect.TypeFor[json.RawMessage]() {
				// Arbitrary JSON, not base64 bytes.
				value = nil
			} else if typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8 {
				value = ""
			} else {
				examples := make([]any, 0, 1)
				value = &examples
				descend = true
			}
		case reflect.Map:
			value = map[string]any{}
		case reflect.String:
			value = ""
		case reflect.Bool:
			value = false
		case reflect.Float32, reflect.Float64,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			value = 0
		default:
			value = nil
		}
		if path == nil {
			skeleton = value
		} else if path.BracketStar() {
			parent := containers[path.Parent()].(*[]any)
			*parent = append(*parent, value)
		} else {
			name, _ := path.StringKey()
			containers[path.Parent()].(map[string]any)[name] = value
		}
		containers[path] = value
		return descend
	})
	return skeleton, err
}

// isOutputOnly reports whether outputOnly lists the field name for one of the
// struct types that hold it.
func isOutputOnly(outputOnly map[string][]string, owners []reflect.Type, name string) bool {
	for _, owner := range owners {
		pkg := owner.PkgPath()
		key := pkg[strings.LastIndex(pkg, "/")+1:] + "." + owner.Name()
		if slices.Contains(outputOnly[key], name) {
			return true
		}
	}
	return false
}
