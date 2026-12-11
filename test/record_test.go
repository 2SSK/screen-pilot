//go:build integration

package test

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/2SSK/screen-pilot/internal/record"
	"github.com/2SSK/screen-pilot/internal/state"
)

// TestRecordWindow films a real GTK window with the CLI for ~2 s, stops it like Ctrl+C, and checks the video is the
// window plus its padding.
func TestRecordWindow(t *testing.T) {
	for _, b := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("missing %s", b)
		}
	}
	c := nested(t)
	w := launch(t, c, "gtk", filepath.Join(t.TempDir(), "events.log"))
	if err := state.SaveTarget(state.Target{ID: w.ID, PID: w.PID, App: w.App}); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "screen-pilot")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/screen-pilot").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	out := filepath.Join(t.TempDir(), "rec.mp4")
	cmd := exec.Command(bin, "record", out)
	var logs strings.Builder
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	_ = cmd.Process.Signal(syscall.SIGINT)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("record: %v\n%s", err, logs.String())
	}
	res, err := exec.CommandContext(context.Background(), "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height:format=duration", "-of", "csv=p=0", out).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v\n%s", err, logs.String())
	}
	lines := strings.Fields(string(res))
	pad, _ := record.Layout(w.Rect.Width, w.Rect.Height)
	wantW, wantH := w.Rect.Width+2*pad, w.Rect.Height+2*pad
	if got := lines[0]; got != fmt.Sprintf("%d,%d", wantW-wantW%2, wantH-wantH%2) {
		t.Fatalf("video %s, want the %dx%d window plus %d px padding\n%s", got, w.Rect.Width, w.Rect.Height, pad, logs.String())
	}
	if d, err := strconv.ParseFloat(lines[1], 64); err != nil || d < 1 {
		t.Errorf("duration %s s, want ~2 s", lines[1])
	}
}
