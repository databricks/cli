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
	"github.com/databricks/cli/libs/structs/structtag"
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
		`Print a fillable JSON request body and exit without authentication (full or required).`,
		"full", "required")
	cmd.Flags().Lookup(flagGenerateSkeleton).NoOptDefVal = "full"

	validateArgs := cmd.Args
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if mode != "" {
			var conflicts []string
			globalFlags := cmd.Root().PersistentFlags()
			cmd.Flags().VisitAll(func(flag *pflag.Flag) {
				if flag.Changed && flag.Name != flagGenerateSkeleton && globalFlags.Lookup(flag.Name) != flag {
					conflicts = append(conflicts, "--"+flag.Name)
				}
			})
			slices.Sort(conflicts)
			if len(conflicts) != 0 {
				return fmt.Errorf("--generate-skeleton cannot be combined with %s", strings.Join(conflicts, ", "))
			}
			if cmd.Flags().Changed("output") && OutputType(cmd) != flags.OutputJSON {
				return errors.New("--generate-skeleton requires --output=json; omit --output or select json")
			}
			if len(args) != 0 {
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
		skeleton := jsonSkeleton(reflect.TypeFor[T](), mode == "required", map[reflect.Type]bool{})
		out, err := json.Marshal(skeleton)
		if err != nil {
			return err
		}
		return cmdio.RenderJSONBytes(cmd.Context(), out)
	}
}

func jsonSkeleton(typ reflect.Type, requiredOnly bool, seen map[reflect.Type]bool) any {
	switch typ.Kind() {
	case reflect.Pointer:
		return jsonSkeleton(typ.Elem(), requiredOnly, seen)
	case reflect.Struct:
		switch typ {
		case reflect.TypeFor[time.Time](), reflect.TypeFor[sdktime.Time](),
			reflect.TypeFor[duration.Duration](), reflect.TypeFor[fieldmask.FieldMask]():
			return ""
		}
		if seen[typ] {
			return map[string]any{}
		}
		seen[typ] = true
		defer delete(seen, typ)
		obj := map[string]any{}
		for field := range typ.Fields() {
			if !field.IsExported() {
				continue
			}
			tag := structtag.JSONTag(field.Tag.Get("json"))
			name := tag.Name()
			if name == "-" || requiredOnly && (tag.OmitEmpty() || tag.OmitZero()) {
				continue
			}
			if name == "" {
				name = field.Name
			}
			obj[name] = jsonSkeleton(field.Type, requiredOnly, seen)
		}
		return obj
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.Uint8 {
			return ""
		}
		return []any{jsonSkeleton(typ.Elem(), requiredOnly, seen)}
	case reflect.Array:
		return []any{jsonSkeleton(typ.Elem(), requiredOnly, seen)}
	case reflect.Map:
		return map[string]any{}
	case reflect.String:
		return ""
	case reflect.Bool:
		return false
	case reflect.Float32, reflect.Float64:
		return 0.0
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return 0
	default:
		return nil
	}
}
