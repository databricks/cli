package exec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"sync"
)

type ExecutableType string

const (
	BashExecutable ExecutableType = `bash`
	ShExecutable   ExecutableType = `sh`
	CmdExecutable  ExecutableType = `cmd`
)

// Values returns all valid ExecutableType values
func (ExecutableType) Values() []ExecutableType {
	return []ExecutableType{
		BashExecutable,
		ShExecutable,
		CmdExecutable,
	}
}

var finders map[ExecutableType](func() (shell, error)) = map[ExecutableType](func() (shell, error)){
	BashExecutable: newBashShell,
	ShExecutable:   newShShell,
	CmdExecutable:  newCmdShell,
}

type Command interface {
	// Wait for command to terminate. It must have been previously started.
	Wait() error

	// StdinPipe returns a pipe that will be connected to the command's standard input when the command starts.
	Stdout() io.ReadCloser

	// StderrPipe returns a pipe that will be connected to the command's standard error when the command starts.
	Stderr() io.ReadCloser
}

type command struct {
	cmd         *osexec.Cmd
	execContext *execContext
	stdout      io.ReadCloser
	stderr      io.ReadCloser
}

func (c *command) Wait() error {
	// After the command has finished (cmd.Wait call), remove the temporary script file
	defer c.execContext.cleanup()

	err := c.cmd.Wait()
	if err != nil {
		return err
	}

	return nil
}

func (c *command) Stdout() io.ReadCloser {
	return c.stdout
}

func (c *command) Stderr() io.ReadCloser {
	return c.stderr
}

type Executor struct {
	shell         shell
	dir           string
	inheritOutput bool
	// stdoutToStderr sends the command's stdout to stderr when inheritOutput is set.
	stdoutToStderr bool
	// noStdin gives the command no stdin when inheritOutput is set, instead of this process's stdin.
	noStdin bool
	// env is the command's environment. Nil means this process's environment.
	env []string
}

// NewCommandExecutor creates an Executor with default output behavior (no inheritance)
func NewCommandExecutor(dir string) (*Executor, error) {
	shell, err := findShell()
	if err != nil {
		return nil, err
	}
	return &Executor{
		shell:         shell,
		dir:           dir,
		inheritOutput: false,
	}, nil
}

func (e *Executor) WithInheritOutput() {
	e.inheritOutput = true
}

// WithInheritOutputToStderr is WithInheritOutput, except that the command's stdout goes to stderr. The output is not
// piped, so Wait does not wait for a child that the command leaves holding its output open.
func (e *Executor) WithInheritOutputToStderr() {
	e.inheritOutput = true
	e.stdoutToStderr = true
}

// WithoutStdin gives the command no stdin, so that it reads no input, with the output set as WithInheritOutput or
// WithInheritOutputToStderr sets it. It is for a caller whose stdin is a stream the command must not read.
func (e *Executor) WithoutStdin() {
	e.noStdin = true
}

// WithEnv runs the command with env, in the form of [os.Environ], instead of this process's
// environment.
func (e *Executor) WithEnv(env []string) {
	e.env = env
}

func NewCommandExecutorWithExecutable(dir string, execType ExecutableType) (*Executor, error) {
	f, ok := finders[execType]
	if !ok {
		return nil, fmt.Errorf("%s is not supported as an artifact executable, options are: %s, %s or %s", execType, BashExecutable, ShExecutable, CmdExecutable)
	}
	shell, err := f()
	if err != nil {
		return nil, err
	}

	return &Executor{
		shell: shell,
		dir:   dir,
	}, nil
}

func (e *Executor) prepareCommand(ctx context.Context, command string) (*osexec.Cmd, *execContext, error) {
	ec, err := e.shell.prepare(command)
	if err != nil {
		return nil, nil, err
	}
	cmd := osexec.CommandContext(ctx, ec.executable, ec.args...)
	cmd.Dir = e.dir
	cmd.Env = e.env
	return cmd, ec, nil
}

func (e *Executor) StartCommand(ctx context.Context, command string) (Command, error) {
	cmd, ec, err := e.prepareCommand(ctx, command)
	if err != nil {
		return nil, err
	}
	return e.start(cmd, ec)
}

func (e *Executor) start(cmd *osexec.Cmd, ec *execContext) (Command, error) {
	if e.inheritOutput {
		cmd.Stdout = os.Stdout
		if e.stdoutToStderr {
			cmd.Stdout = os.Stderr
		}
		cmd.Stderr = os.Stderr
		if !e.noStdin {
			cmd.Stdin = os.Stdin
		}
		return &command{cmd, ec, nil, nil}, cmd.Start()
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	return &command{cmd, ec, stdout, stderr}, cmd.Start()
}

func (e *Executor) Exec(ctx context.Context, command string) ([]byte, error) {
	cmd, ec, err := e.prepareCommand(ctx, command)
	if err != nil {
		return nil, err
	}
	defer ec.cleanup()
	return cmd.CombinedOutput()
}

// ExecOutput holds the result of command execution with separate output streams.
type ExecOutput struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// ExecAndCapture runs a command and captures stdout and stderr separately.
func (e *Executor) ExecAndCapture(ctx context.Context, command string) (*ExecOutput, error) {
	cmd, err := e.StartCommand(ctx, command)
	if err != nil {
		return nil, err
	}

	// Read stdout and stderr concurrently to avoid pipe buffer deadlock
	var stdout, stderr bytes.Buffer
	var wg sync.WaitGroup

	wg.Go(func() {
		if cmd.Stdout() != nil {
			_, _ = io.Copy(&stdout, cmd.Stdout())
		}
	})

	wg.Go(func() {
		if cmd.Stderr() != nil {
			_, _ = io.Copy(&stderr, cmd.Stderr())
		}
	})

	wg.Wait()

	err = cmd.Wait()
	exitCode := 0
	if err != nil {
		if exitErr, ok := errors.AsType[*osexec.ExitError](err); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return nil, err
		}
	}

	return &ExecOutput{
		Stdout:   stdout.Bytes(),
		Stderr:   stderr.Bytes(),
		ExitCode: exitCode,
	}, nil
}

func (e *Executor) ShellType() ExecutableType {
	return e.shell.getType()
}
