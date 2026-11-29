// Package run is the single seam for external commands: no shell, explicit env, timeout, forbidden binaries.
package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Result of a finished command.
type Result struct {
	Code   int
	Stdout []byte
	Stderr []byte
}

// Runner runs a command. Tests use a fake.
type Runner interface {
	Run(ctx context.Context, argv []string, timeout time.Duration) (Result, error)
}

// ErrForbidden is returned for tools that could drive input devices directly.
var ErrForbidden = errors.New("forbidden command")

// ErrMissing is returned when a binary is not installed.
var ErrMissing = errors.New("missing dependency")

// ErrTimeout is returned when a command does not finish in time.
var ErrTimeout = errors.New("command timed out")

var forbidden = map[string]bool{"ydotool": true, "ydotoold": true}

// Exec runs real commands with a fixed environment.
type Exec struct {
	Env []string
}

// HostEnv keeps only what the display tools need from the current session.
func HostEnv() []string {
	keep := []string{"PATH", "HOME", "XDG_RUNTIME_DIR", "WAYLAND_DISPLAY", "SWAYSOCK", "DISPLAY"}
	env := []string{"LANG=C.UTF-8"}
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Run executes argv without a shell.
func (e Exec) Run(ctx context.Context, argv []string, timeout time.Duration) (Result, error) {
	if len(argv) == 0 {
		return Result{}, errors.New("empty command")
	}
	if forbidden[filepath.Base(argv[0])] {
		return Result{}, fmt.Errorf("%w: %s", ErrForbidden, argv[0])
	}
	for _, a := range argv {
		if strings.Contains(a, "/dev/uinput") || strings.HasPrefix(a, "/dev/input/") {
			return Result{}, fmt.Errorf("%w: device path %s", ErrForbidden, a)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = e.Env
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := Result{Stdout: out.Bytes(), Stderr: errb.Bytes()}
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return res, fmt.Errorf("%w: %s", ErrMissing, argv[0])
	case ctx.Err() != nil:
		return res, fmt.Errorf("%w: %s after %s", ErrTimeout, argv[0], timeout)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.Code = exitErr.ExitCode()
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("run %s: %w", argv[0], err)
	}
	return res, nil
}
