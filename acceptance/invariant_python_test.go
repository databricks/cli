// The Python workers TestInvariant keeps warm across variants: the bitmap decoder for
// validate_bitmap and the PyDABs build pool with its cross-variant cache.

package acceptance_test

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/libs/process"
)

//go:embed bundle/invariant/workers/bitmap_worker.py
var bitmapWorkerScript string

type bitmapPythonWorker struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
}

func startBitmapPythonWorker(wheelPath string, baseEnv map[string]string) (*bitmapPythonWorker, error) {
	envMap := maps.Clone(baseEnv)
	if existing := envMap["PYTHONPATH"]; existing != "" {
		envMap["PYTHONPATH"] = wheelPath + string(os.PathListSeparator) + existing
	} else {
		envMap["PYTHONPATH"] = wheelPath
	}

	// exec.Command searches the test process's PATH; the variant's PATH picks the uv-managed Python.
	// Windows installs usually provide only python.exe.
	python, err := lookPathIn("python3", envMap["PATH"])
	if err != nil {
		python, err = lookPathIn("python", envMap["PATH"])
	}
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(python, "-u", "-c", bitmapWorkerScript)
	cmd.Env = mapToEnvSlice(envMap)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	w := &bitmapPythonWorker{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReader(stdoutPipe),
	}
	cmd.Stderr = &w.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start bitmap python worker: %w", err)
	}
	return w, nil
}

// lookPathIn finds an executable the way a shell with PATH set to path would.
func lookPathIn(name, path string) (string, error) {
	for _, dir := range filepath.SplitList(path) {
		candidate := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			candidate += ".exe"
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found in PATH %q", name, path)
}

func (w *bitmapPythonWorker) decode(encoded string) (string, string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	reqBytes, err := json.Marshal(map[string]string{"encoded": encoded})
	if err != nil {
		return "", "", err
	}
	reqBytes = append(reqBytes, '\n')
	if _, err := w.stdin.Write(reqBytes); err != nil {
		return "", "", fmt.Errorf("write to bitmap worker: %w (stderr: %s)", err, w.stderr.String())
	}
	line, err := w.stdout.ReadBytes('\n')
	if err != nil {
		return "", "", fmt.Errorf("read from bitmap worker: %w (stderr: %s)", err, w.stderr.String())
	}
	var resp struct {
		Text  string `json:"text"`
		JSON  string `json:"json"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return "", "", err
	}
	if resp.Error != "" {
		return "", "", errors.New(resp.Error)
	}
	return resp.Text, resp.JSON, nil
}

func (w *bitmapPythonWorker) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.stdin.Close()
	_ = w.cmd.Wait()
}

// --- Warm Python worker pool & cross-variant cache for pydabs configs ---

type pydabsCacheEntry struct {
	output       string
	diagnostics  string
	locations    string
	hasLocations bool
	stdout       string
	stderr       string
	exitCode     int
}

type pydabsCacheSlot struct {
	get func() (pydabsCacheEntry, error)
}

func (vr *variantRun) canonicalizeForCache(s string) string {
	s = strings.ReplaceAll(s, vr.uniqueName, "__INV_UNIQUE__")
	// Python reports the resolved cwd (on macOS /var is /private/var). The resolved path holds
	// the plain one, so it goes first.
	if real, err := filepath.EvalSymlinks(vr.tmpDir); err == nil && real != vr.tmpDir {
		s = strings.ReplaceAll(s, filepath.ToSlash(real), "__INV_TMPDIR__")
		s = strings.ReplaceAll(s, real, "__INV_TMPDIR__")
	}
	s = strings.ReplaceAll(s, filepath.ToSlash(vr.tmpDir), "__INV_TMPDIR__")
	if vr.tmpDir != filepath.ToSlash(vr.tmpDir) {
		s = strings.ReplaceAll(s, vr.tmpDir, "__INV_TMPDIR__")
	}
	return s
}

func (vr *variantRun) restoreFromCache(s string) string {
	if strings.Contains(s, "__INV_UNIQUE__") {
		s = strings.ReplaceAll(s, "__INV_UNIQUE__", vr.uniqueName)
	}
	if strings.Contains(s, "__INV_TMPDIR__") {
		s = strings.ReplaceAll(s, "__INV_TMPDIR__", filepath.ToSlash(vr.tmpDir))
	}
	return s
}

func (vr *variantRun) installPydabsStub() {
	ctx, stub := process.WithStub(vr.ctx)
	vr.ctx = ctx
	stub.WithCallback(func(cmd *exec.Cmd) error {
		if len(cmd.Args) < 3 || cmd.Args[1] != "-m" || cmd.Args[2] != "databricks.bundles.build" {
			return cmd.Run()
		}

		var phase, inputPath, outputPath, diagPath, locPath string
		for i := 3; i+1 < len(cmd.Args); i += 2 {
			switch cmd.Args[i] {
			case "--phase":
				phase = cmd.Args[i+1]
			case "--input":
				inputPath = cmd.Args[i+1]
			case "--output":
				outputPath = cmd.Args[i+1]
			case "--diagnostics":
				diagPath = cmd.Args[i+1]
			case "--locations":
				locPath = cmd.Args[i+1]
			}
		}
		if phase == "" || inputPath == "" || outputPath == "" || diagPath == "" {
			return cmd.Run()
		}

		inputBytes, err := os.ReadFile(inputPath)
		if err != nil {
			return err
		}
		canonInput := vr.canonicalizeForCache(string(inputBytes))
		sum := sha256.Sum256([]byte(vr.inputConfig + "|" + phase + "|" + canonInput))
		cacheKey := hex.EncodeToString(sum[:])

		vr.runner.pyCacheMu.Lock()
		slot := vr.runner.pyCache[cacheKey]
		if slot == nil {
			envSlice := cmd.Env
			cmdArgs := slices.Clone(cmd.Args[3:])
			cmdDir := cmd.Dir
			slot = &pydabsCacheSlot{
				get: sync.OnceValues(func() (pydabsCacheEntry, error) {
					pool, perr := vr.runner.getPydabsPool()
					if perr != nil {
						return pydabsCacheEntry{}, perr
					}

					envMap := make(map[string]string, len(envSlice))
					for _, kv := range envSlice {
						k, v, ok := strings.Cut(kv, "=")
						if ok {
							envMap[k] = v
						}
					}

					argv := append([]string{"databricks.bundles.build"}, cmdArgs...)
					stdout, stderr, exitCode, rerr := pool.run(argv, cmdDir, envMap)
					if rerr != nil {
						return pydabsCacheEntry{}, rerr
					}

					outBytes, oerr := os.ReadFile(outputPath)
					diagBytes, derr := os.ReadFile(diagPath)
					if oerr != nil || derr != nil {
						return pydabsCacheEntry{}, errors.Join(oerr, derr)
					}
					var locStr string
					var hasLoc bool
					if locPath != "" {
						if lb, lerr := os.ReadFile(locPath); lerr == nil {
							locStr = vr.canonicalizeForCache(string(lb))
							hasLoc = true
						}
					}

					return pydabsCacheEntry{
						output:       vr.canonicalizeForCache(string(outBytes)),
						diagnostics:  vr.canonicalizeForCache(string(diagBytes)),
						locations:    locStr,
						hasLocations: hasLoc,
						stdout:       vr.canonicalizeForCache(stdout),
						stderr:       vr.canonicalizeForCache(stderr),
						exitCode:     exitCode,
					}, nil
				}),
			}
			vr.runner.pyCache[cacheKey] = slot
		}
		vr.runner.pyCacheMu.Unlock()

		entry, err := slot.get()
		if err != nil {
			return err
		}
		if err := os.WriteFile(outputPath, []byte(vr.restoreFromCache(entry.output)), 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(diagPath, []byte(vr.restoreFromCache(entry.diagnostics)), 0o600); err != nil {
			return err
		}
		if locPath != "" && entry.hasLocations {
			if err := os.WriteFile(locPath, []byte(vr.restoreFromCache(entry.locations)), 0o600); err != nil {
				return err
			}
		}
		if cmd.Stdout != nil && entry.stdout != "" {
			_, _ = io.WriteString(cmd.Stdout, vr.restoreFromCache(entry.stdout))
		}
		if cmd.Stderr != nil && entry.stderr != "" {
			_, _ = io.WriteString(cmd.Stderr, vr.restoreFromCache(entry.stderr))
		}
		if entry.exitCode != 0 {
			return fmt.Errorf("exit status %d", entry.exitCode)
		}
		return nil
	})
}

//go:embed bundle/invariant/workers/pydabs_worker.py
var pydabsWorkerScript string

type pydabsWorker struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
}

type pydabsWorkerPool struct {
	ch      chan *pydabsWorker
	workers []*pydabsWorker
}

func startPydabsWorkerPool(pyExe string, baseEnv map[string]string, size int) (*pydabsWorkerPool, error) {
	ch := make(chan *pydabsWorker, size)
	workers := make([]*pydabsWorker, size)
	envSlice := mapToEnvSlice(baseEnv)
	var wg sync.WaitGroup
	errs := make([]error, size)
	for i := range size {
		wg.Go(func() {
			cmd := exec.Command(pyExe, "-u", "-c", pydabsWorkerScript)
			cmd.Env = envSlice
			stdin, err := cmd.StdinPipe()
			if err != nil {
				errs[i] = err
				return
			}
			stdoutPipe, err := cmd.StdoutPipe()
			if err != nil {
				errs[i] = err
				return
			}
			w := &pydabsWorker{
				cmd:    cmd,
				stdin:  stdin,
				stdout: bufio.NewReader(stdoutPipe),
			}
			cmd.Stderr = &w.stderr
			if err := cmd.Start(); err != nil {
				errs[i] = fmt.Errorf("start pydabs python worker: %w", err)
				return
			}
			workers[i] = w
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			for _, w := range workers {
				if w != nil {
					_ = w.stdin.Close()
					_ = w.cmd.Wait()
				}
			}
			return nil, err
		}
	}
	for _, w := range workers {
		ch <- w
	}
	return &pydabsWorkerPool{ch: ch, workers: workers}, nil
}

func (p *pydabsWorkerPool) run(argv []string, dir string, envMap map[string]string) (string, string, int, error) {
	w := <-p.ch
	defer func() { p.ch <- w }()

	reqBytes, err := json.Marshal(map[string]any{
		"argv": argv,
		"dir":  dir,
		"env":  envMap,
	})
	if err != nil {
		return "", "", 1, err
	}
	reqBytes = append(reqBytes, '\n')
	if _, err := w.stdin.Write(reqBytes); err != nil {
		return "", "", 1, fmt.Errorf("write to pydabs worker: %w (stderr: %s)", err, w.stderr.String())
	}
	line, err := w.stdout.ReadBytes('\n')
	if err != nil {
		return "", "", 1, fmt.Errorf("read from pydabs worker: %w (stderr: %s)", err, w.stderr.String())
	}
	var resp struct {
		RC     int    `json:"rc"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return "", "", 1, err
	}
	if resp.Error != "" {
		return resp.Stdout, resp.Stderr + "\n" + resp.Error, resp.RC, nil
	}
	return resp.Stdout, resp.Stderr, resp.RC, nil
}

func (p *pydabsWorkerPool) close() {
	for _, w := range p.workers {
		_ = w.stdin.Close()
	}
	var wg sync.WaitGroup
	for _, w := range p.workers {
		wg.Go(func() { _ = w.cmd.Wait() })
	}
	wg.Wait()
}
