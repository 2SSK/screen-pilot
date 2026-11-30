package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFreeDisplaySkipsUsedOnes(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"X10", "X11"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := freeDisplay(dir, dir)
	if err != nil || got != ":12" {
		t.Fatalf("freeDisplay = %q, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".X12-lock"), nil, 0o600); err != nil { // a lock alone also means taken
		t.Fatal(err)
	}
	if got, _ := freeDisplay(dir, dir); got != ":13" {
		t.Fatalf("freeDisplay with lock = %q", got)
	}
}

func TestServerArgv(t *testing.T) {
	x := ServerArgv(":12", "1600x900", false, "/run/a")
	if x[0] != "Xephyr" || x[1] != ":12" || !slices.Contains(x, "1600x900") || !slices.Contains(x, "-no-host-grab") || !slices.Contains(x, "-resizeable") ||
		slices.Contains(x, "-ac") || x[slices.Index(x, "-auth")+1] != "/run/a" {
		t.Fatalf("Xephyr argv = %v", x)
	}
	v := ServerArgv(":12", "1600x900", true, "/run/a")
	if v[0] != "Xvfb" || !slices.Contains(v, "1600x900x24") || slices.Contains(v, "-ac") {
		t.Fatalf("Xvfb argv = %v", v)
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

func TestAppEnvPointsAtTheSandboxOnly(t *testing.T) {
	base := []string{"PATH=/bin", "DISPLAY=:1", "WAYLAND_DISPLAY=wayland-1", "XAUTHORITY=/home/u/.Xauthority", "HOME=/h"}
	env := appEnv(base, ":12", "/run/a")
	join := strings.Join(env, " ")
	for _, want := range []string{"DISPLAY=:12", "XAUTHORITY=/run/a", "SDL_VIDEODRIVER=x11", "PATH=/bin", "HOME=/h"} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %s", want, join)
		}
	}
	for _, gone := range []string{"DISPLAY=:1", "WAYLAND_DISPLAY=wayland-1", "XAUTHORITY=/home/u/.Xauthority"} {
		if slices.Contains(env, gone) {
			t.Errorf("%s leaked into %s", gone, join)
		}
	}
}

func TestCookieIsRandomHex(t *testing.T) {
	a, b := cookie(), cookie()
	if len(a) != 32 || a == b || strings.Trim(a, "0123456789abcdef") != "" {
		t.Fatalf("cookies %q %q", a, b)
	}
}

func TestStopOnlyKillsAnXServer(t *testing.T) {
	dir := t.TempDir()
	for name, want := range map[string]bool{"Xephyr": true, "Xvfb": true, "firefox": false} {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if isServer(f) != want {
			t.Errorf("isServer(%s) != %v", name, want)
		}
	}
	if isServer(filepath.Join(dir, "missing")) {
		t.Error("a gone process is not a server")
	}
}
