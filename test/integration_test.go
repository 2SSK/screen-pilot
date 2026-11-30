//go:build integration

// Integration test: a disposable nested sway (scripts/nested-sway.sh) stands in for the user's desktop. Real
// swaymsg, grim, wtype and xdotool drive a GTK (Wayland) and a Tk (Xwayland) logger app through the Pilot.
// Run: go test -tags integration ./test/   (needs a Wayland session; a window appears briefly)
package test

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/2SSK/screen-pilot/internal/actlog"
	"github.com/2SSK/screen-pilot/internal/pilot"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/sandbox"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

func nested(t *testing.T) sway.Client {
	t.Helper()
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("needs a Wayland session")
	}
	for _, b := range []string{"sway", "grim", "wtype", "xdotool", "dbus-run-session", "/usr/bin/python3"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("missing %s", b)
		}
	}
	dir, err := os.MkdirTemp(os.Getenv("XDG_RUNTIME_DIR"), "spt-") // short path: unix sockets max 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("../scripts/nested-sway.sh", dir).Output()
	if err != nil {
		t.Fatalf("nested sway: %v", err)
	}
	vals := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		vals[k] = v
	}
	// Point the code under test at the nested sway, with private state.
	t.Setenv("WAYLAND_DISPLAY", vals["WAYLAND_DISPLAY"])
	t.Setenv("DISPLAY", vals["DISPLAY"])
	t.Setenv("SWAYSOCK", vals["SWAYSOCK"])
	t.Setenv("XDG_RUNTIME_DIR", dir)
	c := sway.Client{R: run.Exec{Env: run.HostEnv()}, Sock: vals["SWAYSOCK"]}
	t.Cleanup(func() {
		_ = exec.Command("swaymsg", "-s", vals["SWAYSOCK"], "exit").Run()
		time.Sleep(500 * time.Millisecond)
		_ = os.RemoveAll(dir)
	})
	return c
}

func launch(t *testing.T, c sway.Client, app, logFile string) sway.Window {
	t.Helper()
	ctx := context.Background()
	before, _ := c.Windows(ctx)
	abs, _ := filepath.Abs(filepath.Join("..", "tests", "apps", app+"_logger.py"))
	if _, err := c.R.Run(ctx, []string{"swaymsg", "-s", c.Sock, "exec", "/usr/bin/python3 " + abs + " " + logFile}, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, logFile, "ready")
	for range 50 {
		ws, _ := c.Windows(ctx)
		for _, w := range ws {
			if _, old := sway.ByID(before, w.ID); !old && w.Focused {
				return w
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s window did not appear", app)
	return sway.Window{}
}

func waitFor(t *testing.T, path, needle string) []string {
	t.Helper()
	for range 60 {
		data, _ := os.ReadFile(path)
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for _, l := range lines {
			if strings.Contains(l, needle) {
				return lines
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("%q not in %s:\n%s", needle, path, data)
	return nil
}

func TestLaunchAttaches(t *testing.T) {
	c := nested(t)
	logFile := filepath.Join(t.TempDir(), "events.log")
	app, _ := filepath.Abs(filepath.Join("..", "tests", "apps", "gtk_logger.py"))
	bin := filepath.Join(t.TempDir(), "screen-pilot")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/screen-pilot").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	out, err := exec.Command(bin, "launch", "--", "/usr/bin/python3", app, logFile).CombinedOutput()
	if err != nil {
		t.Fatalf("launch: %v %s", err, out)
	}
	waitFor(t, logFile, "ready")
	tgt, ok, err := state.LoadTarget()
	if err != nil || !ok {
		t.Fatalf("not attached: %v", err)
	}
	ws, _ := c.Windows(context.Background())
	if w, ok := sway.ByID(ws, tgt.ID); !ok || w.Title != "gtk-logger" {
		t.Fatalf("attached to %+v", w)
	}
}

func TestDriveRealApps(t *testing.T) {
	c := nested(t)
	ctx := context.Background()
	lg, err := actlog.Open(filepath.Join(t.TempDir(), "actions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p := &pilot.Pilot{Sway: c, R: c.R, Log: lg, MaxEdge: 1280, Settle: 150 * time.Millisecond}

	for _, app := range []string{"gtk", "tk"} {
		t.Run(app, func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "events.log")
			w := launch(t, c, app, logFile)
			if err := state.SaveTarget(state.Target{ID: w.ID, PID: w.PID, App: w.App}); err != nil {
				t.Fatal(err)
			}
			rep, err := p.Screenshot(ctx)
			if err != nil || rep.Image == nil {
				t.Fatalf("screenshot: %v", err)
			}
			if _, err := p.Type(ctx, "hello é→ ok", false); err != nil {
				t.Fatal(err)
			}
			waitFor(t, logFile, "text hello é→ ok")
			// Several keys in one chord are pressed together, in order.
			if _, err := p.Key(ctx, "a+b", 0); err != nil {
				t.Fatal(err)
			}
			waitFor(t, logFile, "text hello é→ okab")
			// A batch runs its steps in order and returns one screenshot.
			if rep, err := p.Batch(ctx, []pilot.Step{{Key: "c"}, {WaitMS: 50}, {Key: "d", HoldMS: 100}}); err != nil || rep.Image == nil {
				t.Fatalf("batch: %v", err)
			}
			waitFor(t, logFile, "text hello é→ okabcd")
			clear := "ctrl+a"
			if app == "tk" {
				clear = "shift+home"
			}
			for _, k := range []string{"end", clear, "backspace"} {
				if _, err := p.Key(ctx, k, 0); err != nil {
					t.Fatal(err)
				}
			}
			if lines := waitFor(t, logFile, "text"); strings.TrimSpace(lines[len(lines)-1]) != "text" {
				t.Fatalf("field not cleared: %v", lines)
			}
			// Holding a key down long enough triggers autorepeat: more than one x lands in the field.
			if _, err := p.Key(ctx, "x", 1200); err != nil {
				t.Fatal(err)
			}
			waitFor(t, logFile, "text xxx")
			// Right-click at image (400, 500): layout = window origin + (400, 500) / scale.
			img := rep.Result["image"].(map[string]any)
			scale := float64(img["width"].(int)) / float64(w.Rect.Width)
			if _, err := p.Click(ctx, 400*scale, 500*scale, "right", 1, 0); err != nil {
				t.Fatal(err)
			}
			f := strings.Fields(waitFor(t, logFile, "click 3")[len(waitFor(t, logFile, "click 3"))-1])
			gx, _ := strconv.Atoi(f[2])
			gy, _ := strconv.Atoi(f[3])
			if app == "tk" { // Tk logs root coordinates
				if d := gx - (w.Rect.X + 400); d < -2 || d > 2 {
					t.Fatalf("x off by %d", d)
				}
				if d := gy - (w.Rect.Y + 500); d < -2 || d > 2 {
					t.Fatalf("y off by %d", d)
				}
			} else if gx <= 0 || gy <= 0 || gx > 400 || gy > 500 { // GTK logs drawing-area coordinates
				t.Fatalf("gtk click at %d,%d", gx, gy)
			}
			if _, err := p.Type(ctx, "x", false); err != nil { // still focused after the click
				t.Fatal(err)
			}
			_, _ = c.R.Run(ctx, []string{"swaymsg", "-s", c.Sock, "[con_id=" + strconv.FormatInt(w.ID, 10) + "] kill"}, 3*time.Second)
			time.Sleep(300 * time.Millisecond)
			if _, err := p.Screenshot(ctx); err == nil || !strings.Contains(err.Error(), "E_TARGET_GONE") {
				t.Fatalf("want E_TARGET_GONE after the window closed, got %v", err)
			}
		})
	}
}

// TestSandboxLeavesTheDesktopAlone runs the Tk logger in a sandbox X server (inside the nested sway, so nothing shows
// on the real desktop) and drives it: input must reach the app while the desktop's focus never moves.
func TestSandboxLeavesTheDesktopAlone(t *testing.T) {
	c := nested(t)
	for _, b := range []string{"Xephyr", "xauth", "import"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("missing %s", b)
		}
	}
	ctx := context.Background()
	logFile := filepath.Join(t.TempDir(), "events.log")
	app, _ := filepath.Abs(filepath.Join("..", "tests", "apps", "tk_logger.py"))
	bin := filepath.Join(t.TempDir(), "screen-pilot")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/screen-pilot").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	if out, err := exec.Command(bin, "sandbox", "--size", "1280x720", "--", "/usr/bin/python3", app, logFile).CombinedOutput(); err != nil {
		t.Fatalf("sandbox: %v %s", err, out)
	}
	tgt, ok, err := state.LoadTarget()
	if err != nil || !ok || tgt.Display == "" {
		t.Fatalf("not attached to a sandbox: %+v %v", tgt, err)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "detach", "--kill").Run() })
	waitFor(t, logFile, "ready")
	focused := func() int64 {
		ws, _ := c.Windows(ctx)
		f, _ := sway.Focused(ws)
		return f.ID
	}
	// The user goes back to work: focus the desktop's other window (the Xephyr one may have grabbed focus on start).
	ws, _ := c.Windows(ctx)
	var other int64
	for _, w := range ws {
		if !strings.HasPrefix(w.Title, "screen-pilot sandbox") {
			other = w.ID
		}
	}
	if other == 0 {
		cmd := exec.Command("/usr/bin/python3", filepath.Join("..", "tests", "apps", "gtk_logger.py"), filepath.Join(t.TempDir(), "gtk.log"))
		cmd.Env = os.Environ()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		time.Sleep(1500 * time.Millisecond)
	}
	before := focused()
	lg, err := actlog.Open(filepath.Join(t.TempDir(), "actions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	x := func(d string) run.Runner { return run.Exec{Env: sandbox.Env(d)} }
	p := &pilot.Pilot{Sway: c, R: c.R, X: x, Log: lg, MaxEdge: 1280, Settle: 150 * time.Millisecond}
	rep, err := p.Screenshot(ctx)
	if err != nil || rep.Image == nil || rep.Result["window"].(map[string]any)["kind"] != "sandbox" {
		t.Fatalf("screenshot: %v %v", err, rep.Result)
	}
	if _, err := p.Type(ctx, "sandboxed", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, logFile, "text sandboxed")
	if _, err := p.Batch(ctx, []pilot.Step{{Key: "a+b"}, {Click: []float64{400, 500}, Button: "right"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, logFile, "text sandboxedab")
	waitFor(t, logFile, "click 3 400 500")
	if after := focused(); after != before {
		t.Fatalf("the desktop focus moved from %d to %d", before, after)
	}
	if out, err := exec.Command(bin, "detach", "--kill").CombinedOutput(); err != nil {
		t.Fatalf("detach --kill: %v %s", err, out)
	}
	time.Sleep(500 * time.Millisecond)
	if err := exec.Command("kill", "-0", strconv.Itoa(tgt.ServerPID)).Run(); err == nil {
		t.Fatal("the sandbox X server still runs after detach --kill")
	}
}

// TestSandboxStartAndCleanup covers the sandbox package in process: an app that opens no window fails and leaves no X
// server behind; a real app gets a window that fills the display.
func TestSandboxStartAndCleanup(t *testing.T) {
	nested(t)
	if _, err := exec.LookPath("Xephyr"); err != nil {
		t.Skip("missing Xephyr")
	}
	ctx := context.Background()
	if _, err := sandbox.Start(ctx, "640x480", false, []string{"sleep", "5"}, time.Second); err == nil ||
		!strings.Contains(err.Error(), "opened no window") {
		t.Fatalf("want a no-window error, got %v", err)
	}
	if _, err := sandbox.Start(ctx, "10x10", false, []string{"true"}, time.Second); err == nil {
		t.Fatal("a bad size must fail")
	}
	logFile := filepath.Join(t.TempDir(), "events.log")
	app, _ := filepath.Abs(filepath.Join("..", "tests", "apps", "tk_logger.py"))
	sb, err := sandbox.Start(ctx, "800x600", false, []string{"/usr/bin/python3", app, logFile}, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer sandbox.Stop(sb.ServerPID, sb.Display)
	x := run.Exec{Env: sandbox.Env(sb.Display)}
	disp, _ := x.Run(ctx, []string{"xdotool", "getdisplaygeometry"}, 3*time.Second)
	res, err := x.Run(ctx, []string{"xdotool", "getwindowgeometry", strconv.FormatInt(sb.Window, 10)}, 3*time.Second)
	if err != nil || !strings.Contains(string(res.Stdout), strings.Replace(strings.TrimSpace(string(disp.Stdout)), " ", "x", 1)) {
		t.Fatalf("window %s does not fill the display %s: %v", res.Stdout, disp.Stdout, err)
	}
	if sb.Title != "tk-logger" {
		t.Fatalf("title %q", sb.Title)
	}
}
