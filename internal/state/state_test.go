package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTarget(t *testing.T) {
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
	p, _ := path()
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("target.json mode %v", info.Mode())
	}
	for range 2 { // idempotent
		if err := ClearTarget(); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := LoadTarget(); ok {
		t.Fatal("still attached after detach")
	}
}

func TestErrors(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, _, err := LoadTarget(); err == nil {
		t.Fatal("expected an error without XDG_RUNTIME_DIR")
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	p, _ := path()
	if err := os.WriteFile(filepath.Clean(p), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadTarget(); err == nil {
		t.Fatal("expected a parse error")
	}
}
