//go:build unix

package zerobus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/process"
	zb "github.com/databricks/cli/libs/zerobus"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const signalHelperEnv = "ZEROBUS_TEST_SIGNAL_HELPER"

func TestSignalExitCodeHelper(t *testing.T) {
	mode := os.Getenv(signalHelperEnv)
	if mode == "" {
		t.Skip("run by TestSignalExitCodes")
	}
	original := ingestUnary
	ingestUnary = func(ctx context.Context, _, host string, tokens *zb.TokenSource, _ []json.RawMessage, _ bool, logRetry, onBatchError func(string)) (int, []zb.DuplicateRange, error) {
		fmt.Fprintln(os.Stderr, "SIGNAL_READY")
		<-ctx.Done()
		// Two batches make the text report include the batch exit code.
		row := json.RawMessage(`{"a":"` + strings.Repeat("x", 5*1024*1024) + `"}`)
		return original(ctx, "https://127.0.0.1:1", host, tokens, []json.RawMessage{row, row}, false, logRetry, onBatchError)
	}
	cli := root.NewTree(t.Context())
	cli.Add(Spec)
	cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
	cli.SetOut(os.Stdout)
	cli.SetErr(os.Stderr)
	args := []string{"zerobus", "ingest", "main.default.events", "--profile", "P", "--records", `{}`}
	if mode == "json" {
		args = append(args, "--output", "json")
	}
	err := cli.Execute(t.Context(), args)
	t.Fatalf("signal did not end the helper: %v", err)
}

func TestSignalExitCodes(t *testing.T) {
	setIngestProfile(t)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			if !slices.Contains(process.InterruptSignals(), os.Signal(sig)) {
				t.Skipf("%v was ignored at startup", sig)
			}
			for _, mode := range []string{"json", "text"} {
				t.Run(mode, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
					defer cancel()
					helper := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSignalExitCodeHelper$")
					helper.Env = append(os.Environ(), signalHelperEnv+"="+mode)
					var stdout, stderr bytes.Buffer
					helper.Stdout = &stdout
					pipe, err := helper.StderrPipe()
					require.NoError(t, err)
					require.NoError(t, helper.Start())
					ready := make(chan struct{})
					done := make(chan struct{})
					go func() {
						defer close(done)
						reader := bufio.NewReader(pipe)
						for {
							line, err := reader.ReadString('\n')
							stderr.WriteString(line)
							if strings.Contains(line, "SIGNAL_READY") {
								close(ready)
							}
							if err != nil {
								return
							}
						}
					}()
					select {
					case <-ready:
					case <-done:
						t.Fatalf("helper exited before signal: %s", stderr.String())
					case <-ctx.Done():
						t.Fatal("helper did not start")
					}
					require.NoError(t, helper.Process.Signal(sig))
					<-done
					err = helper.Wait()
					exitErr, ok := errors.AsType[*exec.ExitError](err)
					require.True(t, ok, "helper exited with %v; stderr: %s", err, stderr.String())
					status := exitErr.Sys().(syscall.WaitStatus)
					require.True(t, status.Signaled(), "%v; stderr: %s", err, stderr.String())
					assert.Equal(t, sig, status.Signal())
					want := 128 + int(status.Signal())
					if mode == "json" {
						var got struct {
							Error struct {
								ExitCode int `json:"exit_code"`
								Batches  []struct {
									ExitCode int `json:"exit_code"`
								} `json:"batches"`
							} `json:"error"`
						}
						require.NoError(t, json.Unmarshal(stdout.Bytes(), &got), "stdout: %s; stderr: %s", stdout.String(), stderr.String())
						assert.Equal(t, want, got.Error.ExitCode)
						require.Len(t, got.Error.Batches, 1)
						assert.Equal(t, want, got.Error.Batches[0].ExitCode)
					} else {
						assert.Contains(t, stderr.String(), fmt.Sprintf("failed (exit %d)", want))
						assert.Contains(t, stderr.String(), fmt.Sprintf("batch 1 (%d)", want))
					}
				})
			}
		})
	}
}
