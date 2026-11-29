package actlog

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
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

func TestWriteAndPrune(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"20200101-000000-1", "20200102-000000-1", "20200103-000000-1"} {
		if err := os.Mkdir(filepath.Join(root, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Open(root, 2, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	if err := l.Write(Record{Tool: "click", Outcome: "ok"}, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := l.Write(Record{Tool: "type", Outcome: "refused", Error: "E_PAUSED: x"}, nil); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 2 || entries[0].Name() != "20200103-000000-1" {
		t.Fatalf("prune kept %v", entries)
	}
	data, _ := os.ReadFile(filepath.Join(l.Dir, "actions.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var first Record
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil || first.Screenshot != "00001.jpg" || len(lines) != 2 {
		t.Fatalf("records = %v", lines)
	}
	if _, err := os.Stat(filepath.Join(l.Dir, "00001.jpg")); err != nil {
		t.Fatal(err)
	}
	if d, ok := Latest(root); !ok || d != l.Dir {
		t.Fatalf("Latest = %s", d)
	}
}

func TestOpenUnwritable(t *testing.T) {
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(ro, "sessions"), 20, 1<<30); err == nil {
		t.Fatal("expected an error")
	}
}
