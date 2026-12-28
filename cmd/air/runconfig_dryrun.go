package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"
)

func loadDryRunConfig(ctx context.Context, path string, overrides []string) (*runConfig, error) {
	return loadRunConfigFor(ctx, path, overrides, dryRunConfig)
}

func finishDryRunConfigLoad(path string, document *yaml.Node, validationYAML []byte, hasOverrides bool) (*runConfig, error) {
	root := document.Content[0]
	schema := configSchema()
	unavailable := map[string]bool{}
	problems := unknownConfigFields(root, schema, schema.path, nil, runCommandPath, "", unavailable)

	// The schema walk already reports unknown keys, so ignore them during
	// decoding when it found any. The config still fails validation.
	strict := len(problems) == 0
	decoder := yaml.NewDecoder(bytes.NewReader(validationYAML))
	decoder.KnownFields(strict)
	cfg := new(runConfig)
	decodeErr := decoder.Decode(cfg)

	if decodeErr != nil {
		if hasOverrides {
			// Reparse the same serialization the full decoder sees. An override
			// can change how YAML resolves a scalar's type.
			var effective yaml.Node
			if err := yaml.Unmarshal(validationYAML, &effective); err != nil || len(effective.Content) == 0 {
				return nil, dryRunDecodeError(path, problems, decodeErr, !hasOverrides)
			}
			root = effective.Content[0]
		}
		cfg = new(runConfig)
		opts := yaml.Options(yaml.WithV3Defaults(), yaml.WithKnownFields(strict))
		decodeProblems := recoverDryRunFields(root, cfg, schema, "", unavailable, opts, !hasOverrides)
		if len(decodeProblems) == 0 {
			return nil, dryRunDecodeError(path, problems, decodeErr, !hasOverrides)
		}
		problems = append(problems, decodeProblems...)
	}

	preserveExplicitCodeSourceNulls(document, cfg)
	structuralCount := len(problems)
	var firstSemantic error
	cfg.checkFields(false, unavailable, func(err error) bool {
		if firstSemantic == nil {
			firstSemantic = err
		}
		problems = append(problems, err.Error())
		return true
	})
	if structuralCount == 0 && len(problems) == 1 {
		return nil, firstSemantic
	}
	if len(problems) > 0 {
		return nil, configProblemsError(path, problems)
	}
	return finalizeRunConfig(path, document, cfg)
}

func dryRunDecodeError(path string, problems []string, err error, keepLines bool) error {
	err = dropLines(keepLines, err)
	if len(problems) == 0 {
		return fmt.Errorf("invalid config %s: %w", path, err)
	}
	return configProblemsError(path, append(problems, err.Error()))
}

// recoverDryRunFields decodes fields independently so an unreadable field does
// not block checks on its siblings. Only compute has checks that can operate on
// a partly decoded block. Duplicate or merged keys within the block require
// decoding the whole block because isolated keys would have different semantics.
func recoverDryRunFields(root *yaml.Node, dst any, schema configField, prefix string, unavailable map[string]bool, opts yaml.Option, keepLines bool) []string {
	if root.Kind != yaml.MappingNode {
		return nil
	}
	seen := map[string]bool{}
	for i := 0; i < len(root.Content); i += 2 {
		key := root.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag == "!!merge" || seen[key.Value] {
			return nil
		}
		seen[key.Value] = true
	}

	var problems []string
	for i := 0; i < len(root.Content); i += 2 {
		name := root.Content[i].Value
		child, ok := findConfigChild(schema.children, name)
		if !ok {
			continue
		}
		value := &yaml.Node{Kind: yaml.MappingNode, Content: root.Content[i : i+2]}
		err := value.Load(dst, opts)
		if err == nil {
			continue
		}
		if name == "compute" && prefix == "" {
			compute := new(computeConfig)
			nested := recoverDryRunFields(root.Content[i+1], compute, child, "compute.", unavailable, opts, keepLines)
			if len(nested) > 0 {
				dst.(*runConfig).Compute = compute
				problems = append(problems, nested...)
				continue
			}
		}
		path := prefix + name
		unavailable[path] = true
		if loadErrors, ok := errors.AsType[*yaml.LoadErrors](err); ok {
			node := root.Content[i+1]
			// For a single scalar type error the schema can explain what to
			// enter. Keep decoder diagnostics for aliases and compound fields.
			if len(loadErrors.Errors) == 1 && node.Kind == yaml.ScalarNode {
				if messages := valueProblems(node, child, []string{path}); len(messages) == 1 {
					message := messages[0]
					if !keepLines {
						message = strings.TrimPrefix(message, fmt.Sprintf("line %d: ", node.Line))
					}
					problems = append(problems, message)
					continue
				}
			}
			for _, issue := range loadErrors.Errors {
				message := fmt.Sprintf("%s: %s", path, issue.Message)
				if keepLines && issue.Mark.Line > 0 {
					message = fmt.Sprintf("line %d: %s", issue.Mark.Line, message)
				}
				problems = append(problems, message)
			}
		} else {
			problems = append(problems, fmt.Sprintf("%s: %v", path, err))
		}
	}
	return problems
}
