package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	visible := config("/run/sb", false, "1600x900")
	for _, want := range []string{"xwayland force", "focus_follows_mouse no", "default_border none", "/run/sb/ready"} {
		if !strings.Contains(visible, want) {
			t.Errorf("config lacks %q:\n%s", want, visible)
		}
	}
	if strings.Contains(visible, "HEADLESS-1") {
		t.Errorf("a visible sandbox's size follows its window:\n%s", visible)
	}
	if h := config("/run/sb", true, "1600x900"); !strings.Contains(h, "output HEADLESS-1 mode 1600x900@30Hz") {
		t.Errorf("headless config lacks its output mode:\n%s", h)
	}
}

func TestSwayEnvIsPrivate(t *testing.T) {
	base := []string{"PATH=/bin", "HOME=/h", "XDG_RUNTIME_DIR=/run/u", "WAYLAND_DISPLAY=wayland-1", "DISPLAY=:1",
		"SWAYSOCK=/run/u/sway.sock", "SECRET_TOKEN=x", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/u/bus"}
	visible := swayEnv(base, "/run/sb", false)
	for _, want := range []string{"PATH=/bin", "HOME=/h", "XDG_RUNTIME_DIR=/run/u", "WAYLAND_DISPLAY=wayland-1",
		"SWAYSOCK=/run/sb/sway.sock", "WLR_BACKENDS=wayland", "WLR_WL_OUTPUTS=1"} {
		if !slices.Contains(visible, want) {
			t.Errorf("visible env lacks %s: %v", want, visible)
		}
	}
	headless := swayEnv(base, "/run/sb", true)
	for _, want := range []string{"WLR_BACKENDS=headless", "WLR_HEADLESS_OUTPUTS=1", "WLR_LIBINPUT_NO_DEVICES=1"} {
		if !slices.Contains(headless, want) {
			t.Errorf("headless env lacks %s: %v", want, headless)
		}
	}
	for _, env := range [][]string{visible, headless} {
		for _, gone := range []string{"DISPLAY=:1", "SWAYSOCK=/run/u/sway.sock", "SECRET_TOKEN=x", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/u/bus"} {
			if slices.Contains(env, gone) {
				t.Errorf("%s leaked into the nested sway: %v", gone, env)
			}
		}
	}
	if slices.Contains(headless, "WAYLAND_DISPLAY=wayland-1") {
		t.Errorf("a headless sway must not connect to the desktop: %v", headless)
	}
}

func TestAppEnvPointsAtTheSandboxOnly(t *testing.T) {
	base := []string{"PATH=/bin", "DISPLAY=:1", "WAYLAND_DISPLAY=wayland-1", "SWAYSOCK=/run/u/sway.sock", "HOME=/h"}
	env := appEnv(base, ":9")
	for _, want := range []string{"DISPLAY=:9", "SDL_VIDEODRIVER=x11", "GDK_BACKEND=x11", "QT_QPA_PLATFORM=xcb", "PATH=/bin", "HOME=/h"} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %v", want, env)
		}
	}
	for _, k := range []string{"WAYLAND_DISPLAY=", "SWAYSOCK=", "DISPLAY=:1"} {
		if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, k) && kv != "DISPLAY=:9" }) {
			t.Errorf("%s leaked into the app: %v", k, env)
		}
	}
}

func TestToolEnv(t *testing.T) {
	env := toolEnv([]string{"PATH=/bin", "WAYLAND_DISPLAY=wayland-1", "DISPLAY=:1", "SWAYSOCK=/s"}, "/run/u/wayland-9", ":9", "/run/sb/sway.sock")
	for _, want := range []string{"PATH=/bin", "WAYLAND_DISPLAY=/run/u/wayland-9", "DISPLAY=:9", "SWAYSOCK=/run/sb/sway.sock"} {
		if !slices.Contains(env, want) {
			t.Errorf("tool env lacks %s: %v", want, env)
		}
	}
	if len(env) != 4 {
		t.Errorf("tool env has extras: %v", env)
	}
}

func TestParseSize(t *testing.T) {
	for _, ok := range []string{"1280x720", "1920x1080"} {
		if err := ParseSize(ok); err != nil {
			t.Errorf("ParseSize(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "1280", "x720", "10x10", "1280x720x24", "99999x10"} {
		if err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) should fail", bad)
		}
	}
}

func TestStopOnlyKillsASway(t *testing.T) {
	dir := t.TempDir()
	for name, want := range map[string]bool{"sway": true, "firefox": false} {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if isSway(f) != want {
			t.Errorf("isSway(%s) != %v", name, want)
		}
	}
	if isSway(filepath.Join(dir, "missing")) {
		t.Error("a gone process is not a sway")
	}
}

func TestReadReady(t *testing.T) {
	dir := t.TempDir()
	if _, _, ok := readReady(dir); ok {
		t.Fatal("no ready file yet")
	}
	if err := os.WriteFile(filepath.Join(dir, "ready"), []byte("wayland-9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := readReady(dir); ok {
		t.Fatal("half-written ready file")
	}
	if err := os.WriteFile(filepath.Join(dir, "ready"), []byte("wayland-9\n:9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w, x, ok := readReady(dir); !ok || w != "wayland-9" || x != ":9" {
		t.Fatalf("readReady = %q %q %v", w, x, ok)
	}
}

func TestOwnDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	for dir, want := range map[string]bool{
		"/run/user/1000/screen-pilot/sb-123": true,
		"/run/user/1000/screen-pilot":        false,
		"/run/user/1000/screen-pilot/other":  false,
		"/home/u/sb-1":                       false,
		"/run/user/1000/screen-pilot/sb-1/x": false,
	} {
		if ownDir(dir) != want {
			t.Errorf("ownDir(%s) != %v", dir, want)
		}
	}
}

func TestVNCArgvIsWatchOnlyAndLocal(t *testing.T) {
	a := vncArgv("/run/sb/vnc.sock", "Stardew Valley", 5903)
	if a[0] != "wayvnc" || !slices.Contains(a, "--disable-input") || !slices.Contains(a, "--exit-on-disconnect") ||
		a[len(a)-2] != "127.0.0.1" || a[len(a)-1] != "5903" || a[slices.Index(a, "--socket")+1] != "/run/sb/vnc.sock" {
		t.Fatalf("wayvnc argv = %v", a)
	}
}

func TestFreeVNCPort(t *testing.T) {
	p, err := freeVNCPort()
	if err != nil || p < 5900 || p > 5999 {
		t.Fatalf("freeVNCPort = %d, %v", p, err)
	}
}
