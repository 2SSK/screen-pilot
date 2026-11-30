// Package sandbox runs an app on its own private X server (Xephyr, or Xvfb when headless), so the agent can drive
// it with that server's own pointer and keyboard while the user keeps using the desktop. No window manager: the
// app's one window is sized to fill the display and focused directly.
package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
)

// DefaultSize is the sandbox screen size.
const DefaultSize = "1280x720"

// socketDir holds X server sockets; lockDir their lock files.
const socketDir, lockDir = "/tmp/.X11-unix", "/tmp"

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

// freeDisplay returns the first display from :10 with neither a socket nor a lock file.
func freeDisplay(sockets, locks string) (string, error) {
	for n := 10; n < 100; n++ {
		_, serr := os.Stat(filepath.Join(sockets, "X"+strconv.Itoa(n)))
		_, lerr := os.Stat(filepath.Join(locks, ".X"+strconv.Itoa(n)+"-lock"))
		if errors.Is(serr, os.ErrNotExist) && errors.Is(lerr, os.ErrNotExist) {
			return ":" + strconv.Itoa(n), nil
		}
	}
	return "", errors.New("no free X display between :10 and :99")
}

// ServerArgv starts the X server: a resizable Xephyr window that the desktop tiles like any other (its screen follows
// the window's size), or an invisible Xvfb. Access needs the cookie in auth: no -ac, and no TCP.
func ServerArgv(display, size string, headless bool, auth string) []string {
	if headless {
		return []string{"Xvfb", display, "-screen", "0", size + "x24", "-auth", auth, "-nolisten", "tcp"}
	}
	return []string{"Xephyr", display, "-screen", size, "-resizeable", "-auth", auth, "-nolisten", "tcp", "-no-host-grab",
		"-title", "screen-pilot sandbox " + display}
}

// AuthFile is the sandbox's Xauthority file.
func AuthFile(display string) string {
	return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "screen-pilot", "xauth"+strings.TrimPrefix(display, ":"))
}

// Env is what screen-pilot's own tools (xdotool, import) run with to reach the sandbox.
func Env(display string) []string {
	return appEnv(run.HostEnv(), display, AuthFile(display))
}

// appEnv points an environment at the sandbox only: no Wayland, so toolkits (SDL, GTK) open X windows there.
func appEnv(base []string, display, auth string) []string {
	env := make([]string, 0, len(base)+3)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "SDL_VIDEODRIVER":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "DISPLAY="+display, "XAUTHORITY="+auth, "SDL_VIDEODRIVER=x11")
}

func cookie() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Sandbox is a running X server with one app on it.
type Sandbox struct {
	Display   string
	ServerPID int
	Window    int64 // the app's X window
	AppPID    int   // the process started (a launcher script may hand off to another)
	Title     string
}

func start(argv, env []string) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives the CLI
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", argv[0], err)
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

// Start launches an X server, then app on it, and waits up to wait for the app's window, which it then sizes to fill
// the display (for Xephyr: whatever size the desktop gave its window) and focuses. On failure the server is stopped.
func Start(ctx context.Context, size string, headless bool, app []string, wait time.Duration) (Sandbox, error) {
	if err := ParseSize(size); err != nil {
		return Sandbox{}, err
	}
	display, err := freeDisplay(socketDir, lockDir)
	if err != nil {
		return Sandbox{}, err
	}
	auth := AuthFile(display)
	if err := os.MkdirAll(filepath.Dir(auth), 0o700); err != nil {
		return Sandbox{}, fmt.Errorf("create %s: %w", filepath.Dir(auth), err)
	}
	host := run.Exec{Env: run.HostEnv()}
	if res, err := host.Run(ctx, []string{"xauth", "-f", auth, "add", display, ".", cookie()}, 5*time.Second); err != nil || res.Code != 0 {
		return Sandbox{}, fmt.Errorf("xauth: %v %s", err, strings.TrimSpace(string(res.Stderr)))
	}
	sb := Sandbox{Display: display}
	if sb.ServerPID, err = start(ServerArgv(display, size, headless, auth), run.HostEnv()); err != nil {
		return Sandbox{}, err
	}
	ok := false
	defer func() {
		if !ok {
			Stop(sb.ServerPID, display)
		}
	}()
	x := run.Exec{Env: Env(display)}
	if err := poll(ctx, 10*time.Second, func() bool {
		res, err := x.Run(ctx, []string{"xdotool", "getdisplaygeometry"}, 2*time.Second)
		return err == nil && res.Code == 0
	}); err != nil {
		return Sandbox{}, fmt.Errorf("the X server on %s did not start: %w", display, err)
	}
	if sb.AppPID, err = start(app, appEnv(os.Environ(), display, auth)); err != nil {
		return Sandbox{}, err
	}
	if err := poll(ctx, wait, func() bool {
		res, err := x.Run(ctx, []string{"xdotool", "search", "--onlyvisible", "--name", "."}, 2*time.Second)
		ids := strings.Fields(string(res.Stdout))
		if err != nil || res.Code != 0 || len(ids) == 0 {
			return false
		}
		sb.Window, err = strconv.ParseInt(ids[len(ids)-1], 10, 64)
		return err == nil
	}); err != nil {
		return Sandbox{}, fmt.Errorf("%s opened no window on %s within %s", app[0], display, wait)
	}
	wid := strconv.FormatInt(sb.Window, 10)
	res, err := x.Run(ctx, []string{"xdotool", "windowmove", wid, "0", "0", "windowsize", wid, "100%", "100%",
		"windowfocus", wid, "getwindowname", wid}, 5*time.Second)
	if err != nil || res.Code != 0 {
		return Sandbox{}, fmt.Errorf("set up the app window: %v %s", err, strings.TrimSpace(string(res.Stderr)))
	}
	sb.Title = strings.TrimSpace(string(res.Stdout))
	ok = true
	return sb, nil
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
	return fmt.Errorf("timed out after %s", limit)
}

// Stop ends the sandbox X server (its apps lose their display and exit) and removes its cookie. A pid that no longer
// runs Xephyr or Xvfb (reused by another process) is left alone.
func Stop(serverPID int, display string) {
	if isServer(fmt.Sprintf("/proc/%d/comm", serverPID)) {
		_ = syscall.Kill(serverPID, syscall.SIGTERM)
	}
	_ = os.Remove(AuthFile(display))
}

func isServer(commFile string) bool {
	b, err := os.ReadFile(commFile)
	comm := strings.TrimSpace(string(b))
	return err == nil && (comm == "Xephyr" || comm == "Xvfb")
}
