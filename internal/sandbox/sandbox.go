// Package sandbox runs an app in its own nested sway, so the agent can drive it while the user keeps using the
// desktop: the nested sway has its own focus, and the agent's clicks and keys go to its Xwayland, never to the user's
// seat. Visible mode is a normal window on the user's desktop (GPU rendered, but it only draws while shown);
// headless mode has no window at all and renders off screen on the GPU.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

// DefaultSize is the headless screen size; a visible sandbox takes the size of its window.
const DefaultSize = "1600x900"

// ParseSize checks a WIDTHxHEIGHT screen size.
func ParseSize(s string) error {
	w, h, ok := strings.Cut(s, "x")
	wn, werr := strconv.Atoi(w)
	hn, herr := strconv.Atoi(h)
	if !ok || werr != nil || herr != nil || wn < 320 || hn < 240 || wn > 7680 || hn > 4320 {
		return fmt.Errorf("size must be WIDTHxHEIGHT between 320x240 and 7680x4320, got %q", s)
	}
	return nil
}

// config is the nested sway's config: no borders, Xwayland on, and it reports its displays in dir/ready. A headless
// output renders at 30 Hz: plenty for an agent, half the work of 60.
func config(dir string, headless bool, size string) string {
	c := "focus_follows_mouse no\nmouse_warping none\nxwayland force\ndefault_border none\ndefault_floating_border none\n"
	if headless {
		c += "output HEADLESS-1 mode " + size + "@30Hz\n"
	}
	return c + `exec sh -c 'printf "%s\n%s\n" "$WAYLAND_DISPLAY" "$DISPLAY" > "` + filepath.Join(dir, "ready") + `"'` + "\n"
}

// pick keeps only the named variables of base.
func pick(base []string, keep ...string) []string {
	var env []string
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		for _, want := range keep {
			if k == want {
				env = append(env, kv)
			}
		}
	}
	return env
}

// swayEnv starts the nested sway with a minimal environment. Visible: a client window of the user's compositor.
// Headless: no connection to the desktop at all, and no input devices (it would otherwise grab the real ones).
func swayEnv(base []string, dir string, headless bool) []string {
	env := pick(base, "PATH", "HOME", "LANG", "XDG_RUNTIME_DIR")
	env = append(env, "SWAYSOCK="+filepath.Join(dir, "sway.sock"))
	if headless {
		return append(env, "WLR_BACKENDS=headless", "WLR_HEADLESS_OUTPUTS=1", "WLR_LIBINPUT_NO_DEVICES=1")
	}
	return append(append(env, pick(base, "WAYLAND_DISPLAY")...), "WLR_BACKENDS=wayland", "WLR_WL_OUTPUTS=1")
}

// appEnv runs the app as an X11 client of the sandbox's Xwayland (the agent's clicks and keys go through Xwayland,
// which works even on a headless seat with no pointer), with nothing pointing at the user's desktop.
func appEnv(base []string, x string) []string {
	env := make([]string, 0, len(base)+4)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "DISPLAY", "WAYLAND_DISPLAY", "SWAYSOCK", "SDL_VIDEODRIVER", "GDK_BACKEND", "QT_QPA_PLATFORM":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "DISPLAY="+x, "SDL_VIDEODRIVER=x11", "GDK_BACKEND=x11", "QT_QPA_PLATFORM=xcb")
}

// toolEnv is base pointed at the sandbox: what swaymsg, grim and xdotool run with.
func toolEnv(base []string, wayland, x, sock string) []string {
	env := make([]string, 0, len(base)+3)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if k != "WAYLAND_DISPLAY" && k != "DISPLAY" && k != "SWAYSOCK" {
			env = append(env, kv)
		}
	}
	return append(env, "WAYLAND_DISPLAY="+wayland, "DISPLAY="+x, "SWAYSOCK="+sock)
}

// Tools returns the sway client and command runner that act inside the sandbox.
func Tools(sb state.Sandbox) (sway.Client, run.Runner) {
	r := run.Exec{Env: toolEnv(run.HostEnv(), sb.Wayland, sb.X, sb.Sock)}
	return sway.Client{R: r, Sock: sb.Sock}, r
}

// readReady returns the nested sway's Wayland and X display names once it has written them.
func readReady(dir string) (wayland, x string, ok bool) {
	b, err := os.ReadFile(filepath.Join(dir, "ready"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if err != nil || len(lines) < 2 || lines[0] == "" || lines[1] == "" {
		return "", "", false
	}
	return lines[0], lines[1], true
}

func start(argv, env []string, log *os.File) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives the CLI
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", argv[0], err)
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

// Started is a running sandbox and the app's window in it.
type Started struct {
	Sandbox state.Sandbox
	Window  sway.Window
}

// Start launches a nested sway, then app in it, and waits up to wait for the app's window. On failure the nested sway
// is stopped again.
func Start(ctx context.Context, headless bool, size string, app []string, wait time.Duration) (Started, error) {
	if err := ParseSize(size); err != nil {
		return Started{}, err
	}
	base := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "screen-pilot")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return Started{}, fmt.Errorf("create %s: %w", base, err)
	}
	dir, err := os.MkdirTemp(base, "sb-") // short: unix socket paths max 108 bytes
	if err != nil {
		return Started{}, fmt.Errorf("sandbox dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sway.conf"), []byte(config(dir, headless, size)), 0o600); err != nil {
		return Started{}, fmt.Errorf("write sandbox config: %w", err)
	}
	log, err := os.Create(filepath.Join(dir, "sway.log"))
	if err != nil {
		return Started{}, fmt.Errorf("sandbox log: %w", err)
	}
	defer func() { _ = log.Close() }()
	sb := state.Sandbox{Sock: filepath.Join(dir, "sway.sock"), Headless: headless}
	launcher, err := start([]string{"dbus-run-session", "--", "sway", "-c", filepath.Join(dir, "sway.conf")}, swayEnv(os.Environ(), dir, headless), log)
	if err != nil {
		return Started{}, err
	}
	ok := false
	defer func() {
		if !ok {
			if sb.PID == 0 {
				_ = syscall.Kill(launcher, syscall.SIGTERM)
			}
			Stop(sb)
		}
	}()
	if err := poll(ctx, 10*time.Second, func() bool {
		w, x, ready := readReady(dir)
		sb.Wayland, sb.X = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), w), x
		return ready
	}); err != nil {
		return Started{}, fmt.Errorf("the nested sway did not start (see %s): %w", log.Name(), err)
	}
	sb.PID = childPID(launcher, "sway")
	sc, _ := Tools(sb)
	pid, err := start(app, appEnv(os.Environ(), sb.X), log)
	if err != nil {
		return Started{}, err
	}
	var w sway.Window
	if err := poll(ctx, wait, func() bool {
		ws, err := sc.Windows(ctx)
		if err != nil {
			return false
		}
		var found bool
		w, found = sway.NewWindow(nil, ws, pid)
		return found
	}); err != nil {
		return Started{}, fmt.Errorf("%s opened no window within %s (see %s)", app[0], wait, log.Name())
	}
	ok = true
	return Started{Sandbox: sb, Window: w}, nil
}

// childPID finds the child of ppid named name (the sway under dbus-run-session), or 0.
func childPID(ppid int, name string) int {
	procs, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, f := range procs {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...
		s := string(b)
		open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if open < 0 || end < open {
			continue
		}
		fields := strings.Fields(s[end+1:])
		if s[open+1:end] == name && len(fields) > 1 && fields[1] == strconv.Itoa(ppid) {
			pid, _ := strconv.Atoi(strings.TrimSpace(s[:open]))
			return pid
		}
	}
	return 0
}

func poll(ctx context.Context, limit time.Duration, done func() bool) error {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); {
		if done() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return errors.New("timed out")
}

// Stop ends the nested sway (its apps lose their display and exit) and removes its directory. It asks sway to exit
// over its socket; a pid that no longer runs sway (reused by another process) is never signalled.
func Stop(sb state.Sandbox) {
	if sb.Sock == "" {
		return
	}
	_, _ = run.Exec{Env: run.HostEnv()}.Run(context.Background(), []string{"swaymsg", "-s", sb.Sock, "exit"}, 3*time.Second)
	proc := fmt.Sprintf("/proc/%d/comm", sb.PID)
	for range 20 {
		if !isSway(proc) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sb.PID > 0 && isSway(proc) {
		_ = syscall.Kill(sb.PID, syscall.SIGTERM)
	}
	if dir := filepath.Dir(sb.Sock); ownDir(dir) {
		_ = os.RemoveAll(dir)
	}
}

// ownDir reports whether dir is a sandbox directory this package made: $XDG_RUNTIME_DIR/screen-pilot/sb-*.
func ownDir(dir string) bool {
	base := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "screen-pilot")
	return os.Getenv("XDG_RUNTIME_DIR") != "" && filepath.Dir(dir) == base && strings.HasPrefix(filepath.Base(dir), "sb-")
}

func isSway(commFile string) bool {
	b, err := os.ReadFile(commFile)
	return err == nil && strings.TrimSpace(string(b)) == "sway"
}
