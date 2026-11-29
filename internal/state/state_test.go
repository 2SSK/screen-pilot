package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTargetAndPause(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, ok, err := LoadTarget(); ok || err != nil {
		t.Fatalf("empty: %v %v", ok, err)
	}
	if err := SaveTarget(Target{ID: 7, PID: 100, App: "firefox"}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadTarget()
	if !ok || err != nil || got.ID != 7 || got.AttachedAt == 0 {
		t.Fatalf("load: %+v %v %v", got, ok, err)
	}
	d, _ := Dir()
	if info, _ := os.Stat(filepath.Join(d, "target.json")); info.Mode().Perm() != 0o600 {
		t.Fatalf("target.json mode %v", info.Mode())
	}
	if err := ClearTarget(); err != nil {
		t.Fatal(err)
	}
	if err := ClearTarget(); err != nil { // idempotent
		t.Fatal(err)
	}
	if _, paused := Paused(); paused {
		t.Fatal("should not be paused")
	}
	if err := Pause("handover: login"); err != nil {
		t.Fatal(err)
	}
	if r, paused := Paused(); !paused || r != "handover: login" {
		t.Fatalf("paused = %q %v", r, paused)
	}
	if was, err := Resume(); !was || err != nil {
		t.Fatalf("resume: %v %v", was, err)
	}
	if was, _ := Resume(); was {
		t.Fatal("second resume should report not paused")
	}
}

func TestFailClosedWithoutRuntimeDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, paused := Paused(); !paused {
		t.Fatal("must fail closed (paused) when the state dir is unavailable")
	}
	if _, _, err := LoadTarget(); err == nil {
		t.Fatal("expected an error")
	}
}

func TestCorruptTarget(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	d, _ := Dir()
	if err := os.WriteFile(filepath.Join(d, "target.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadTarget(); err == nil {
		t.Fatal("expected a parse error")
	}
}
