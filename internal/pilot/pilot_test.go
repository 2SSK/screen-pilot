package pilot

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/2SSK/screen-pilot/internal/actlog"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

// Target app (pid 100): window 7 focused at (100,50) 800x600, a dialog 9 (same pid) unfocused.
// Another app (pid 200): floating window 11 at (500,300) 200x200.
const tree = `{"type":"root","nodes":[{"type":"output","nodes":[{"type":"workspace","nodes":[
 {"type":"con","id":7,"shell":"xdg_shell","app_id":"firefox","name":"Docs","pid":100,"focused":FOCUS7,"visible":true,
  "rect":{"x":100,"y":50,"width":800,"height":600},"nodes":[]},
 {"type":"con","id":8,"shell":"xwayland","name":"term","pid":300,"focused":false,"visible":true,
  "window_properties":{"class":"XTerm"},"rect":{"x":900,"y":50,"width":400,"height":600},"nodes":[]}
 ],"floating_nodes":[
 {"type":"floating_con","id":9,"shell":"xdg_shell","app_id":"firefox","name":"TITLE9","pid":100,"focused":FOCUS9,
  "visible":true,"rect":{"x":300,"y":200,"width":300,"height":200},"nodes":[]},
 {"type":"floating_con","id":11,"shell":"xdg_shell","app_id":"notes","name":"Notes","pid":200,"focused":false,
  "visible":true,"rect":{"x":500,"y":300,"width":200,"height":200},"nodes":[]}]}]}]}`

type fake struct {
	tree  string
	calls [][]string
	fail  map[string]error
}

func pngOf(w, h int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func (f *fake) Run(_ context.Context, argv []string, _ time.Duration) (run.Result, error) {
	f.calls = append(f.calls, argv)
	if err := f.fail[argv[0]]; err != nil {
		return run.Result{}, err
	}
	joined := strings.Join(argv, " ")
	switch {
	case strings.Contains(joined, "get_tree"):
		return run.Result{Stdout: []byte(f.tree)}, nil
	case strings.Contains(joined, "get_seats"):
		return run.Result{Stdout: []byte(`[{"name":"seat0"}]`)}, nil
	case strings.Contains(joined, "get_outputs"):
		return run.Result{Stdout: []byte(`[{"active":true,"scale":1.0}]`)}, nil
	case argv[0] == "grim":
		var w, h int
		geom := strings.Fields(argv[2])[1]
		_, _ = fmtSscanf(geom, &w, &h)
		return run.Result{Stdout: pngOf(w, h)}, nil
	}
	return run.Result{}, nil
}

func fmtSscanf(geom string, w, h *int) (int, error) {
	parts := strings.Split(geom, "x")
	var err error
	*w, err = atoi(parts[0])
	if err != nil {
		return 0, err
	}
	*h, err = atoi(parts[1])
	return 2, err
}

func atoi(s string) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("nan")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

func setup(t *testing.T, focus7, focus9 bool, title9 string) (*Pilot, *fake) {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	tr := strings.NewReplacer("FOCUS7", boolStr(focus7), "FOCUS9", boolStr(focus9), "TITLE9", title9).Replace(tree)
	f := &fake{tree: tr, fail: map[string]error{}}
	lg, err := actlog.Open(filepath.Join(t.TempDir(), "log"), 20, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.SaveTarget(state.Target{ID: 7, PID: 100, App: "firefox"}); err != nil {
		t.Fatal(err)
	}
	return &Pilot{Sway: sway.Client{R: f, Sock: "/x/sock"}, R: f, Log: lg, MaxEdge: 1280, HandoverTimeout: time.Second}, f
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func code(err error) Code {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestScreenshotCapturesOnlyTheAttachedWindow(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	rep, err := p.Screenshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	grim := f.calls[len(f.calls)-1]
	if grim[0] != "grim" || grim[2] != "100,50 800x600" {
		t.Fatalf("grim argv = %v", grim)
	}
	if rep.PNG == nil || rep.Result["window"].(map[string]any)["id"] != int64(7) {
		t.Fatalf("reply = %v", rep.Result)
	}
}

func TestDialogOfSameAppIsInScope(t *testing.T) {
	p, f := setup(t, false, true, "Save as")
	if _, err := p.Screenshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if g := f.calls[len(f.calls)-1]; g[2] != "300,200 300x200" {
		t.Fatalf("expected the dialog, got %v", g)
	}
}

func TestClickMapsCoordinatesAndRequiresFreshScreenshot(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	ctx := context.Background()
	if _, err := p.Click(ctx, 10, 10, "left", 1); code(err) != EStale {
		t.Fatalf("want EStale, got %v", err)
	}
	if _, err := p.Screenshot(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Click(ctx, 40, 30, "right", 2); err != nil {
		t.Fatal(err)
	}
	want := []string{"swaymsg", "-s", "/x/sock", "-r", "seat", "seat0", "cursor", "set", "140", "80"}
	if !slices.ContainsFunc(f.calls, func(c []string) bool { return slices.Equal(c, want) }) {
		t.Fatalf("no cursor set to 140,80 in %v", f.calls)
	}
	presses := 0
	for _, c := range f.calls {
		if slices.Contains(c, "press") && slices.Contains(c, "button3") {
			presses++
		}
	}
	if presses != 2 {
		t.Fatalf("want 2 right presses, got %d", presses)
	}
}

func TestClickGuards(t *testing.T) {
	tests := []struct {
		name     string
		focus7   bool
		x, y     float64
		button   string
		count    int
		wantCode Code
	}{
		{"outside window", true, 900, 10, "left", 1, EBadArgument},
		{"covered by other app", true, 450, 300, "left", 1, EOccluded}, // layout (550,350) inside window 11
		{"bad button", true, 10, 10, "back", 1, EBadArgument},
		{"bad count", true, 10, 10, "left", 5, EBadArgument},
		{"not focused", false, 10, 10, "left", 1, ENotFocused},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := setup(t, tc.focus7, false, "Save")
			p.last = &Shot{WinID: 7, Rect: sway.Rect{X: 100, Y: 50, Width: 800, Height: 600}, Scale: 1}
			if _, err := p.Click(context.Background(), tc.x, tc.y, tc.button, tc.count); code(err) != tc.wantCode {
				t.Fatalf("want %s, got %v", tc.wantCode, err)
			}
		})
	}
}

func TestTypeChoosesBackendAndGuardsLogins(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	if _, err := p.Type(context.Background(), "hello", false); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "wtype" && c[len(c)-1] == "hello" }) {
		t.Fatalf("no wtype call: %v", f.calls)
	}
	p2, _ := setup(t, false, true, "Sign in to your account")
	if _, err := p2.Type(context.Background(), "secret", false); code(err) != EHandover {
		t.Fatalf("want EHandover, got %v", err)
	}
	if _, err := p2.Type(context.Background(), "user@example.com", true); err != nil {
		t.Fatalf("not_secret should pass: %v", err)
	}
}

func TestPausedBlocksEverythingButHandover(t *testing.T) {
	p, _ := setup(t, true, false, "Save")
	if err := state.Pause("paused by the user"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, fn := range map[string]func() error{
		"screenshot": func() error { _, err := p.Screenshot(ctx); return err },
		"type":       func() error { _, err := p.Type(ctx, "x", false); return err },
		"key":        func() error { _, err := p.Key(ctx, "enter"); return err },
		"focus":      func() error { _, err := p.FocusTarget(ctx); return err },
	} {
		if err := fn(); code(err) != EPaused {
			t.Errorf("%s: want EPaused, got %v", name, err)
		}
	}
}

func TestTargetGoneAndMissing(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	f.tree = strings.Replace(f.tree, `"pid":100,"focused":true`, `"pid":555,"focused":true`, 1) // id reused by another pid
	if _, err := p.Screenshot(context.Background()); code(err) != ETargetGone {
		t.Fatalf("want ETargetGone, got %v", err)
	}
	if err := state.ClearTarget(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Screenshot(context.Background()); code(err) != ENoTarget {
		t.Fatalf("want ENoTarget, got %v", err)
	}
}

func TestHandoverResumesOrTimesOut(t *testing.T) {
	p, _ := setup(t, true, false, "Save")
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = state.Resume()
	}()
	rep, err := p.Handover(context.Background(), "log in")
	if err != nil || rep.Result["status"] != "resumed" || rep.PNG == nil {
		t.Fatalf("resume: %v %v", rep.Result, err)
	}
	p.HandoverTimeout = 0
	rep, err = p.Handover(context.Background(), "2fa")
	if err != nil || rep.Result["status"] != "still_paused" {
		t.Fatalf("timeout: %v %v", rep.Result, err)
	}
}

func TestEveryCallIsLoggedAndTokensMasked(t *testing.T) {
	p, _ := setup(t, true, false, "Save")
	ctx := context.Background()
	_, _ = p.Type(ctx, "key ghp_abcdefghij1234567890XYZ", false)
	_, _ = p.Key(ctx, "hyper+x") // refused: bad chord
	data, err := os.ReadFile(filepath.Join(p.Log.Dir, "actions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if strings.Count(s, "\n") != 2 || strings.Contains(s, "ghp_abcdef") || !strings.Contains(s, `"outcome":"refused"`) {
		t.Fatalf("log = %s", s)
	}
}

func TestNoLogNoActions(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	p.Log, p.LogErr = nil, errors.New("disk full")
	if _, err := p.Screenshot(context.Background()); code(err) != ELog {
		t.Fatalf("want ELog, got %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("ran commands without a log: %v", f.calls)
	}
}

func TestPasteIntoLoginNeedsHandover(t *testing.T) {
	p, _ := setup(t, false, true, "Sign in")
	if _, err := p.Key(context.Background(), "ctrl+v"); code(err) != EHandover {
		t.Fatalf("want EHandover, got %v", err)
	}
	if _, err := p.Key(context.Background(), "tab"); err != nil {
		t.Fatalf("tab must be allowed: %v", err)
	}
}

func TestScreenshotTimeoutMeansNotRendering(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	f.fail["grim"] = run.ErrTimeout
	if _, err := p.Screenshot(context.Background()); code(err) != ENotRendering {
		t.Fatalf("want ENotRendering, got %v", err)
	}
}

func TestHandoverKeepsUserPauseAndSurvivesDetach(t *testing.T) {
	p, _ := setup(t, true, false, "Save")
	if err := state.Pause("paused by the user"); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		if r, _ := state.Paused(); r != "paused by the user" {
			panic("handover overwrote the user's pause reason: " + r)
		}
		_ = state.ClearTarget()
		_, _ = state.Resume()
	}()
	rep, err := p.Handover(context.Background(), "log in")
	if err != nil || rep.Result["status"] != "resumed" {
		t.Fatalf("got %v %v", rep.Result, err)
	}
}
