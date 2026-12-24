package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
)

// The live side of the comparison: the bundle pipeline of the CLI, run in process the way the bundle
// commands run it.

// oldSide is the pipeline's result for a pair, with the runs of its Python phases.
type oldSide struct {
	cfg              any
	diags            diag.Diagnostics
	err              error
	pyLoad, pyMutate *interp.PythonRun
}

// specRule is the rule of the spec that gave a diagnostic of the interpreter: its line and its Δ
// marker ("" when it has none).
type specRule struct {
	Line   int
	Marker string
}

// newDiag is a diagnostic of the interpreter with the rule that gave it.
type newDiag struct {
	diag.Diagnostic
	Rule specRule
}

type newDiags []newDiag

// cwdMu guards the working directory of the process: a pair that finds its bundle root from the
// working directory changes it, so it runs alone.
var cwdMu sync.RWMutex

// runOldSide runs the pipeline for a pair, with the runs of its Python phases.
func runOldSide(dir, start, top string, st interp.Stage, inputs interp.Inputs, python bool) oldSide {
	oldIn := inputs
	if python && st == interp.StageInit {
		// the pipeline keeps the files of the Python process under this folder
		oldIn.Env = maps.Clone(inputs.Env)
		if oldIn.Env == nil {
			oldIn.Env = map[string]string{}
		}
		oldIn.Env[pythonTmpVar] = filepath.Join(filepath.Dir(top), "python-tmp")
	}
	var o oldSide
	o.cfg, o.diags, o.err = runOld(dir, start, st, oldIn)
	if python && st == interp.StageInit {
		o.pyLoad, o.pyMutate = pythonRuns(oldIn.Env[pythonTmpVar])
	}
	return o
}

// runOld runs the pipeline to stage and returns its config and its diagnostics. The config is nil
// when the pipeline stops with an error before the stage. The inputs reach it the way a command gives
// them: the environment through the context, the flags through the calls the commands make
// (cmd/root/bundle.go configureBundle, cmd/bundle/utils ProcessBundleRet). start is the working
// directory of a run that finds its bundle root itself, "" for a run that is given dir.
func runOld(dir, start string, st interp.Stage, in interp.Inputs) (any, diag.Diagnostics, error) {
	// a mutator may print a note for the user (override_compute.go); it is not compared
	ctx := logdiag.InitContext(cmdio.MockDiscard(context.Background()))
	for k, v := range in.Env {
		ctx = env.Set(ctx, k, v) //nolint:fatcontext // one value per variable, set once before the run
	}
	ctx = dbr.DetectRuntime(ctx)
	logdiag.SetCollect(ctx, true)
	b, err := loadOld(ctx, dir, start)
	if err != nil {
		return nil, logdiag.FlushCollected(ctx), err
	}
	target := in.Target
	if target == "" {
		target, _ = bundleenv.Target(ctx)
	}
	switch {
	case st == interp.StageLoad:
		mutator.DefaultMutators(ctx, b)
	case target == "":
		phases.LoadDefaultTarget(ctx, b)
	default:
		phases.LoadNamedTarget(ctx, b, target)
	}
	if st == interp.StageInit && !logdiag.HasError(ctx) {
		bundle.ApplyFuncContext(ctx, b, func(ctx context.Context, b *bundle.Bundle) {
			if err := b.Config.InitializeVariables(in.Vars); err != nil {
				logdiag.LogError(ctx, err)
			}
		})
	}
	if st == interp.StageInit && !logdiag.HasError(ctx) {
		// the commands set these in ProcessOptions.InitFunc
		bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
			b.AllowStarInResourceKey = slices.Contains([]string{"destroy", "summary", "unbind"}, in.Command)
			b.AllowTerraformEngineConfig = slices.Contains([]string{"summary", "run"}, in.Command)
			for _, name := range []string{"compute-id", "cluster-id"} {
				if v, ok := in.Flags[name]; ok {
					b.Config.Bundle.ClusterId = v
				}
			}
		})
		phases.Initialize(ctx, b)
	}
	diags := logdiag.FlushCollected(ctx)
	if logdiag.HasError(ctx) && len(diags) == 0 {
		return nil, diags, errors.New("pipeline stopped")
	}
	return &b.Config, diags, nil
}

// loadOld finds and opens the bundle as the pipeline does: the folder dir, or for a run that starts in
// the folder start the root that bundle.MustLoad finds from the working directory and the environment.
// The working directory is the process's, so such a run excludes every other one.
func loadOld(ctx context.Context, dir, start string) (*bundle.Bundle, error) {
	if start == "" {
		cwdMu.RLock()
		defer cwdMu.RUnlock()
		return bundle.Load(ctx, dir)
	}
	cwdMu.Lock()
	defer cwdMu.Unlock()
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if err := os.Chdir(start); err != nil {
		return nil, err
	}
	defer func() { _ = os.Chdir(wd) }()
	b := bundle.MustLoad(ctx)
	if b == nil {
		return nil, errors.New("no bundle root")
	}
	return b, nil
}
