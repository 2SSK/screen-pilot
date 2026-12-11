package pilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/2SSK/screen-pilot/internal/record"
	"github.com/2SSK/screen-pilot/internal/state"
)

func recPilot(t *testing.T) (*Pilot, *fake) {
	t.Helper()
	p, f := setup(t, true, false, "Save")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p.RecordDir = filepath.Join(t.TempDir(), "videos")
	return p, f
}

func (f *fake) ran(prog string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i][0] == prog {
			return f.calls[i]
		}
	}
	return nil
}

func waitDone(t *testing.T, p *Pilot) {
	t.Helper()
	select {
	case <-p.RecordDone():
	case <-time.After(15 * time.Second): // composing is slow under -race
		t.Fatal("the recording did not end by itself")
	}
}

func TestRecordStartStop(t *testing.T) {
	p, f := recPilot(t)
	ctx := context.Background()
	out, err := p.RecordPath("demo.gif")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := p.RecordStart(ctx, record.Options{Out: out, Speed: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Result["file"] != out {
		t.Errorf("start result = %v", rep.Result)
	}
	time.Sleep(300 * time.Millisecond)
	rep, err = p.RecordStop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Result["file"] != out || rep.Result["stopped"] != "record_stop" {
		t.Errorf("stop result = %v", rep.Result)
	}
	ff := f.ran("ffmpeg")
	if ff == nil || ff[len(ff)-1] != out {
		t.Fatalf("ffmpeg argv = %v", ff)
	}
	if g := f.ran("grim"); g == nil || !strings.Contains(strings.Join(g, " "), "100,50 800x600") {
		t.Errorf("grim argv = %v", g)
	}
	data, _ := os.ReadFile(p.Log.Path)
	for _, tool := range []string{`"tool":"record_start"`, `"tool":"record_stop"`} {
		if !strings.Contains(string(data), tool) {
			t.Errorf("%s not logged", tool)
		}
	}
	if _, err := p.RecordStop(ctx); code(err) != EBadArgument {
		t.Errorf("second stop: want E_BAD_ARGUMENT, got %v", err)
	}
}

func TestRecordPathStaysInRecordDir(t *testing.T) {
	p, _ := recPilot(t)
	for _, bad := range []string{"../x.gif", "/tmp/x.gif", "sub/x.gif", "x.avi", ".gif", ".."} {
		if _, err := p.RecordPath(bad); code(err) != EBadArgument {
			t.Errorf("RecordPath(%q): want E_BAD_ARGUMENT, got %v", bad, err)
		}
	}
	def, err := p.RecordPath("")
	if err != nil || filepath.Dir(def) != p.RecordDir || filepath.Ext(def) != ".gif" {
		t.Fatalf("default name = %q, %v", def, err)
	}
	if err := os.WriteFile(filepath.Join(p.RecordDir, "taken.mp4"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RecordPath("taken.mp4"); code(err) != EBadArgument {
		t.Errorf("an existing file must not be overwritten: %v", err)
	}
}

func TestRecordOneAtATime(t *testing.T) {
	p, _ := recPilot(t)
	ctx := context.Background()
	if _, err := p.RecordStart(ctx, record.Options{Out: filepath.Join(p.RecordDir, "a.gif"), Speed: 1}); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = p.RecordStop(ctx) }()
	if _, err := p.RecordStart(ctx, record.Options{Out: filepath.Join(p.RecordDir, "b.gif"), Speed: 1}); code(err) != EBadArgument {
		t.Fatalf("want E_BAD_ARGUMENT for a second recording, got %v", err)
	}
}

func TestRecordStopsByItself(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		do           func(t *testing.T, f *fake)
	}{
		{"detach", "detached", func(t *testing.T, _ *fake) {
			if err := state.ClearTarget(); err != nil {
				t.Fatal(err)
			}
		}},
		{"window closed", "window closed", func(_ *testing.T, f *fake) {
			f.edit(func(f *fake) {
				f.tree = strings.Replace(f.tree, `"pid":100,"focused":true`, `"pid":555,"focused":true`, 1)
			})
		}},
		{"off screen", "window left the screen", func(_ *testing.T, f *fake) {
			f.edit(func(f *fake) {
				f.tree = strings.Replace(f.tree, `"focused":true,"visible":true`, `"focused":true,"visible":false`, 1)
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := recPilot(t)
			ctx := context.Background()
			if _, err := p.RecordStart(ctx, record.Options{Out: filepath.Join(p.RecordDir, "a.mp4"), Speed: 1}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(150 * time.Millisecond)
			tc.do(t, f)
			waitDone(t, p)
			rep, err := p.RecordStop(ctx)
			if err != nil || rep.Result["stopped"] != tc.reason {
				t.Fatalf("stop = %v, %v; want reason %q", rep.Result, err, tc.reason)
			}
		})
	}
}

func TestRecordStartNeedsAVisibleTarget(t *testing.T) {
	p, f := recPilot(t)
	ctx := context.Background()
	f.edit(func(f *fake) {
		f.tree = strings.Replace(f.tree, `"focused":true,"visible":true`, `"focused":true,"visible":false`, 1)
	})
	if _, err := p.RecordStart(ctx, record.Options{Out: filepath.Join(p.RecordDir, "a.gif"), Speed: 1}); code(err) != EBadArgument {
		t.Fatalf("hidden window: want E_BAD_ARGUMENT, got %v", err)
	}
	if err := state.ClearTarget(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RecordStart(ctx, record.Options{Out: filepath.Join(p.RecordDir, "a.gif"), Speed: 1}); code(err) != ENoTarget {
		t.Fatalf("no target: want E_NO_TARGET, got %v", err)
	}
}

func TestStatus(t *testing.T) {
	p, _ := recPilot(t)
	ctx := context.Background()
	rep, err := p.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Result["attached"] != true || rep.Result["alive"] != true || rep.Result["recording"] != nil {
		t.Fatalf("status = %v", rep.Result)
	}
	if w := rep.Result["window"].(map[string]any); w["app"] != "firefox" {
		t.Errorf("window = %v", w)
	}
	if _, err := p.RecordStart(ctx, record.Options{Out: filepath.Join(p.RecordDir, "a.gif"), Speed: 1}); err != nil {
		t.Fatal(err)
	}
	rep, _ = p.Status(ctx)
	if r, ok := rep.Result["recording"].(map[string]any); !ok || r["file"] != filepath.Join(p.RecordDir, "a.gif") {
		t.Errorf("recording = %v", rep.Result["recording"])
	}
	_, _ = p.RecordStop(ctx)
	if err := state.ClearTarget(); err != nil {
		t.Fatal(err)
	}
	if rep, err := p.Status(ctx); err != nil || rep.Result["attached"] != false {
		t.Fatalf("detached status = %v, %v", rep.Result, err)
	}
}

func TestRecordStartAsNamesAFileInRecordDirAndLogsRefusals(t *testing.T) {
	p, _ := recPilot(t)
	ctx := context.Background()
	if _, err := p.RecordStartAs(ctx, "../escape.gif", 1); code(err) != EBadArgument {
		t.Fatalf("want E_BAD_ARGUMENT, got %v", err)
	}
	data, _ := os.ReadFile(p.Log.Path)
	if !strings.Contains(string(data), `"tool":"record_start"`) || !strings.Contains(string(data), "escape.gif") {
		t.Fatalf("refused record_start not logged:\n%s", data)
	}
	rep, err := p.RecordStartAs(ctx, "demo.mp4", 0)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Result["file"] != filepath.Join(p.RecordDir, "demo.mp4") {
		t.Fatalf("file = %v", rep.Result["file"])
	}
	if _, err := p.RecordStop(ctx); err != nil {
		t.Fatal(err)
	}
}
