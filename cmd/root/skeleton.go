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
	var mode string
	flags.EnumVar(cmd.Flags(), &mode, flagGenerateSkeleton, "mode",
		`Print a JSON template and exit without authentication (full may include output-only fields; required includes only fields the request type never omits; the API may require more).`,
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
		if mode != "" {
			return nil
		}
		return preRun(cmd, args)
	}

	apiCall := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if mode == "" {
			return apiCall(cmd, args)
		}
		skeleton, err := jsonSkeleton(reflect.TypeFor[T](), mode == "required")
		if err != nil {
			return err
		}
		out, err := json.Marshal(skeleton)
		if err != nil {
			return err
		}
		return cmdio.RenderJSONBytes(cmd.Context(), out)
	}
}

func jsonSkeleton(typ reflect.Type, requiredOnly bool) (any, error) {
	var skeleton any
	containers := map[*structpath.PatternNode]any{}
	err := structwalk.WalkType(typ, func(path *structpath.PatternNode, typ reflect.Type, field *reflect.StructField) bool {
		if field != nil {
			if structaccess.IsFlattenedEmbed(*field) {
				return true
			}
			tag := structtag.JSONTag(field.Tag.Get("json"))
			if requiredOnly && (tag.OmitEmpty() || tag.OmitZero()) {
				return false
			}
		}
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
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
			}
		case reflect.Slice, reflect.Array:
			if typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8 {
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
