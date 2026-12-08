package generate

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func CompleteResourceValue(group string, value, inputs dyn.Value) (dyn.Value, error) {
	fields, ok := inputs.AsMap()
	if !ok {
		return dyn.InvalidValue, errors.New("--input-only-fields must be a JSON object mapping resource field paths to values")
	}
	var allowed []*structpath.PatternNode
	for _, lifecycle := range []*dresources.ResourceLifecycleConfig{dresources.GetResourceConfig(group), dresources.GetGeneratedResourceConfig(group)} {
		for _, rule := range slices.Concat(lifecycle.IgnoreRemoteChanges, lifecycle.IgnoreLocalChanges) {
			reason, _, _ := strings.Cut(rule.Reason, ";")
			if reason == "input_only" || reason == "spec:input_only" {
				allowed = append(allowed, rule.Field)
			}
		}
	}
	if group == "quality_monitors" {
		allowed = append(allowed, structpath.NewPatternDotString(nil, "warehouse_id"), structpath.NewPatternDotString(nil, "skip_builtin_dashboard"))
	}
	pairs := slices.Clone(fields.Pairs())
	slices.SortFunc(pairs, func(left, right dyn.Pair) int { return strings.Compare(left.Key.MustString(), right.Key.MustString()) })
	for _, pair := range pairs {
		path := pair.Key.MustString()
		fieldPath, err := dyn.NewPathFromString(path)
		if err != nil {
			return dyn.InvalidValue, fmt.Errorf("invalid --input-only-fields path %q: %w", path, err)
		}
		structPath := dyn.ToStructPath(fieldPath)
		if !slices.ContainsFunc(allowed, structPath.HasPatternPrefix) {
			return dyn.InvalidValue, fmt.Errorf("--input-only-fields path %q is not an input-only field of %s", path, group)
		}
		readable, _ := dyn.GetByPath(value, fieldPath)
		if readable.IsValid() && readable.Kind() != dyn.KindNil {
			return dyn.InvalidValue, fmt.Errorf("--input-only-fields path %q was returned by the %s read API and cannot be replaced", path, group)
		}
		input, err := EscapeResourceValue(pair.Value)
		if err != nil {
			return dyn.InvalidValue, err
		}
		for depth := 1; depth < len(fieldPath); depth++ {
			parent, _ := dyn.GetByPath(value, fieldPath[:depth])
			if parent.IsValid() && parent.Kind() != dyn.KindNil {
				continue
			}
			if fieldPath[depth-1].Key() == "" || fieldPath[depth].Key() == "" {
				break
			}
			value, err = dyn.SetByPath(value, fieldPath[:depth], dyn.V(map[string]dyn.Value{}))
			if err != nil {
				break
			}
		}
		if err == nil {
			value, err = dyn.SetByPath(value, fieldPath, input)
		}
		if err != nil {
			return dyn.InvalidValue, fmt.Errorf("setting --input-only-fields path %q: %w", path, err)
		}
	}
	resource := reflect.New(config.ResourcesTypes()[group]).Interface()
	normalized, diags := convert.Normalize(resource, value)
	if len(diags) > 0 {
		messages := make([]string, 0, len(diags))
		for _, diagnostic := range diags {
			message := diagnostic.Summary
			if diagnostic.Detail != "" {
				message += ": " + diagnostic.Detail
			}
			messages = append(messages, message)
		}
		return dyn.InvalidValue, fmt.Errorf("invalid generated %s configuration: %s", group, strings.Join(messages, "; "))
	}
	if err := validateGenerationInputs(group, normalized); err != nil {
		return dyn.InvalidValue, err
	}
	return normalized, nil
}

func validateGenerationInputs(group string, value dyn.Value) error {
	root := dyn.V(map[string]dyn.Value{"resources": dyn.V(map[string]dyn.Value{group: dyn.V(map[string]dyn.Value{"generated": value})})})
	filePath, _ := value.Get("file_path").AsString()
	trie := &dyn.TrieNode{}
	for pattern := range generated.RequiredFields {
		if !strings.HasPrefix(pattern, "resources."+group+".*") {
			continue
		}
		parsed, err := dyn.NewPatternFromString(pattern)
		if err != nil {
			return err
		}
		if err := trie.Insert(parsed); err != nil {
			return err
		}
	}
	var missing []string
	err := dyn.WalkReadOnly(root, func(path dyn.Path, current dyn.Value) error {
		pattern, ok := trie.SearchPath(path)
		if !ok || current.Kind() == dyn.KindNil {
			return nil
		}
		for _, field := range generated.RequiredFields[pattern.String()] {
			if group == "alerts" && filePath != "" && len(path) == 3 && slices.Contains([]string{"evaluation", "query_text", "schedule"}, field) {
				continue
			}
			child := current.Get(field)
			if !child.IsValid() || child.Kind() == dyn.KindNil {
				missing = append(missing, path[3:].Append(dyn.Key(field)).String())
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if group == "postgres_synced_tables" {
		for _, field := range []string{"branch", "postgres_database", "primary_key_columns", "scheduling_policy", "source_table_full_name"} {
			current := value.Get(field)
			if !current.IsValid() || current.Kind() == dyn.KindNil || current.Kind() == dyn.KindString && current.MustString() == "" || current.Kind() == dyn.KindSequence && len(current.MustSequence()) == 0 {
				missing = append(missing, field)
			}
		}
	}
	if group == "materialization_sets" {
		members, _ := value.Get("materialized_features").AsSequence()
		for index, member := range members {
			offline := member.Get("offline_store_config")
			online := member.Get("online_store_config")
			if (!offline.IsValid() || offline.Kind() == dyn.KindNil) && (!online.IsValid() || online.Kind() == dyn.KindNil) {
				missing = append(missing, fmt.Sprintf("materialized_features[%d].offline_store_config or materialized_features[%d].online_store_config", index, index))
			}
		}
	}
	if group == "apps" {
		missing = append(missing, MissingAppEnvInputs(value)...)
	}
	if group == "model_provider_services" {
		secretFields, err := missingProviderSecrets(value)
		if err != nil {
			return err
		}
		missing = append(missing, secretFields...)
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("the %s read API did not return required generation inputs: %s; supply their actual values with --input-only-fields '{\"field.path\": value}' (or @file.json)", group, strings.Join(slices.Compact(missing), ", "))
	}
	return nil
}

func MissingAppEnvInputs(value dyn.Value) []string {
	entries, _ := value.Get("config").Get("env").AsSequence()
	var missing []string
	for index, entry := range entries {
		_, hasValue := entry.Get("value").AsString()
		reference, _ := entry.Get("value_from").AsString()
		if !hasValue && reference == "" {
			missing = append(missing, fmt.Sprintf("config.env[%d].value or config.env[%d].value_from", index, index))
		}
	}
	return missing
}

func missingProviderSecrets(value dyn.Value) ([]string, error) {
	var missing []string
	err := dyn.WalkReadOnly(value, func(path dyn.Path, current dyn.Value) error {
		if current.Kind() != dyn.KindMap {
			return nil
		}
		fieldType, err := structaccess.TypeAt(config.ResourcesTypes()["model_provider_services"], dyn.ToStructPath(path))
		if err != nil {
			return err
		}
		if fieldType != reflect.TypeFor[catalog.ModelProviderServiceConfigProviderSecret]() {
			return nil
		}
		plaintext, _ := current.Get("plaintext").AsString()
		reference, _ := current.Get("secret_reference").Get("name").AsString()
		plaintextField := current.Get("plaintext")
		referenceField := current.Get("secret_reference")
		if plaintextField.IsValid() && plaintextField.Kind() != dyn.KindNil && referenceField.IsValid() && referenceField.Kind() != dyn.KindNil {
			return fmt.Errorf("generated model_provider_services credential %s must set exactly one of plaintext or secret_reference", path)
		}
		if plaintext == "" && reference == "" {
			missing = append(missing, path.Append(dyn.Key("plaintext")).String())
		}
		return nil
	})
	return missing, err
}
