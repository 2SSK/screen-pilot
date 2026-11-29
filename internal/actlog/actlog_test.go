package actlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMask(t *testing.T) {
	tests := map[string]string{
		"hello world 42":                         "hello world 42",
		"key sk-ab12cd34ef56gh78ij90kl end":      "key [masked] end",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa letters": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa letters",
	}
	for in, want := range tests {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteAndRotate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "actions.jsonl")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Write(Record{Tool: "click", Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Write(Record{Tool: "type", Outcome: "refused", Error: "E_SECRET: x"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var r Record
	if len(lines) != 2 || json.Unmarshal([]byte(lines[1]), &r) != nil || r.Tool != "type" || r.TS == "" {
		t.Fatalf("records = %v", lines)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if err := os.Truncate(path, MaxBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := l.Write(Record{Tool: "key", Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("not rotated")
	}
	if data, _ := os.ReadFile(path); strings.Count(string(data), "\n") != 1 {
		t.Fatalf("new file = %q", data)
	}
}

func TestOpenUnwritable(t *testing.T) {
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(ro, "x", "actions.jsonl")); err == nil {
		t.Fatal("expected an error")
	}
}
