package env

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/databricks/databricks-sdk-go/config"
)

// NewConfigLoader creates Databricks SDK Config loader that is aware of env.Set variables:
//
//	ctx = env.Set(ctx, "DATABRICKS_WAREHOUSE_ID", "...")
//
// Usage:
//
//	   &config.Config{
//			Loaders:    []config.Loader{
//				env.NewConfigLoader(ctx),
//				config.ConfigAttributes,
//				config.ConfigFile,
//			},
//		}
func NewConfigLoader(ctx context.Context) *configLoader {
	return &configLoader{
		ctx: ctx,
	}
}

type configLoader struct {
	ctx context.Context
}

func (le *configLoader) Name() string {
	return "cli-env"
}

func (le *configLoader) Configure(cfg *config.Config) error {
	for _, a := range config.ConfigAttributes {
		if !a.IsZero(cfg) {
			continue
		}
		for _, k := range a.EnvVars {
			v, ok := Lookup(le.ctx, k)
			if !ok || v == "" {
				continue
			}
			// SetS parses the string for non-string attributes; Set would panic.
			if err := a.SetS(cfg, v); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
			cfg.SetAttrSource(&a, config.Source{Type: config.SourceEnv, Name: k})
			break
		}
	}
	return nil
}

// ApplyIsolated makes cfg read only ctx's environment when ctx is isolated ([WithEnv]): its config
// file defaults to ctx's DATABRICKS_CONFIG_FILE or HOME, and its loaders read env vars from ctx.
// It replaces loaders set before, such as a profile's, because they read the process
// environment, which an isolated ctx must not see; a profile then has no precedence over env
// auth. Outside an isolated ctx it does nothing, so the CLI's own runs are unchanged.
func ApplyIsolated(ctx context.Context, cfg *config.Config) {
	if !IsIsolated(ctx) {
		return
	}
	if cfg.ConfigFile == "" {
		if cf := Get(ctx, "DATABRICKS_CONFIG_FILE"); cf != "" {
			cfg.ConfigFile = cf
		} else if home, err := UserHomeDir(ctx); err == nil {
			cfg.ConfigFile = filepath.Join(home, ".databrickscfg")
		}
	}
	cfg.Loaders = []config.Loader{NewConfigLoader(ctx), config.ConfigFile}
}
