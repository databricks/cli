package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"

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

	var cfg *runConfig
	var decodeErr error
	if len(problems) == 0 {
		cfg, decodeErr = decodeRunConfigReader(bytes.NewReader(validationYAML), path)
	} else {
		// The schema already reports unknown keys. Decode the known values to
		// find additional errors without treating this config as valid.
		cfg = new(runConfig)
		decodeErr = yaml.Unmarshal(validationYAML, cfg)
		if decodeErr != nil {
			decodeErr = fmt.Errorf("invalid config %s: %w", path, decodeErr)
		}
	}
	if decodeErr != nil {
		if hasOverrides {
			// Reparse the same serialization the full decoder sees. An override
			// can change how YAML resolves a scalar's type.
			var effective yaml.Node
			if err := yaml.Unmarshal(validationYAML, &effective); err != nil || len(effective.Content) == 0 {
				return nil, errors.Join(configProblemsError(path, problems), decodeErr)
			}
			root = effective.Content[0]
		}
		cfg = new(runConfig)
		opts := yaml.Options(yaml.WithV3Defaults(), yaml.WithKnownFields(len(problems) == 0))
		decodeProblems := recoverDryRunFields(root, cfg, schema, "", unavailable, opts, !hasOverrides)
		if len(decodeProblems) == 0 {
			return nil, errors.Join(configProblemsError(path, problems), decodeErr)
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
