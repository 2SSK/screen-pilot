package pilot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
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
	tree    string
	focused string // tree after a `focus` command (the target gains focus)
	slow    int    // this many `focus` commands have no effect before one sticks
	calls   [][]string
	fail    map[string]error
	xgone   bool   // the sandboxed window no longer exists
	xwin    string // the sandboxed window's size ("1600x900" fills the display)
	xcalls  [][]string
}

// xrun is the sandbox display's runner: it records into xcalls.
type xrun struct{ f *fake }

func (x xrun) Run(_ context.Context, argv []string, _ time.Duration) (run.Result, error) {
	x.f.xcalls = append(x.f.xcalls, argv)
	joined := strings.Join(argv, " ")
	switch {
	case strings.Contains(joined, "getwindowname"):
		if x.f.xgone {
			return run.Result{Code: 1, Stderr: []byte("X Error: BadWindow")}, nil
		}
		win := x.f.xwin
		if win == "" {
			win = "1600x900"
		}
		w, h, _ := strings.Cut(win, "x")
		return run.Result{Stdout: []byte("Stardew Valley\nWINDOW=44040196\nX=0\nY=0\nWIDTH=" + w + "\nHEIGHT=" + h +
			"\nSCREEN=0\n1600 900\n")}, nil
	case argv[0] == "import":
		var w, h int
		_, _ = fmtSscanf(argv[slices.Index(argv, "-resize")+1], &w, &h)
		return run.Result{Stdout: jpegOf(w, h)}, nil
	}
	return run.Result{}, nil
}

func jpegOf(w, h int) []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil)
	return b.Bytes()
}

func (f *fake) Run(_ context.Context, argv []string, _ time.Duration) (run.Result, error) {
	f.calls = append(f.calls, argv)
	if err := f.fail[argv[0]]; err != nil {
		return run.Result{}, err
	}
	joined := strings.Join(argv, " ")
	switch {
	case strings.HasSuffix(joined, "] focus"):
		if f.slow > 0 {
			f.slow--
			return run.Result{}, nil
		}
		f.tree = f.focused
		return run.Result{}, nil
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
		return run.Result{Stdout: jpegOf(w, h)}, nil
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
	focusedTree := strings.NewReplacer("FOCUS7", "true", "FOCUS9", "false", "TITLE9", title9).Replace(tree)
	f := &fake{tree: tr, focused: focusedTree, fail: map[string]error{}}
	lg, err := actlog.Open(filepath.Join(t.TempDir(), "actions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.SaveTarget(state.Target{ID: 7, PID: 100, App: "firefox"}); err != nil {
		t.Fatal(err)
	}
	return &Pilot{Sway: sway.Client{R: f, Sock: "/x/sock"}, R: f, X: func(string) run.Runner { return xrun{f} }, Log: lg,
		MaxEdge: 1280}, f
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
	if rep.Image == nil || rep.Result["window"].(map[string]any)["id"] != int64(7) {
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
	if _, err := p.Click(ctx, 10, 10, "left", 1, 0); code(err) != EStale {
		t.Fatalf("want EStale, got %v", err)
	}
	if _, err := p.Screenshot(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Click(ctx, 40, 30, "right", 2, 0); err != nil {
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
		hold     int
		wantCode Code
	}{
		{"outside window", true, 900, 10, "left", 1, 0, EBadArgument},
		{"covered by other app", true, 450, 300, "left", 1, 0, EOccluded}, // layout (550,350) inside window 11
		{"bad button", true, 10, 10, "back", 1, 0, EBadArgument},
		{"bad count", true, 10, 10, "left", 5, 0, EBadArgument},
		{"negative hold", true, 10, 10, "left", 1, -1, EBadArgument},
		{"hold too long", true, 10, 10, "left", 1, MaxHoldMS + 1, EBadArgument},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := setup(t, tc.focus7, false, "Save")
			p.last = &Shot{WinID: 7, Rect: sway.Rect{X: 100, Y: 50, Width: 800, Height: 600}, Scale: 1}
			if _, err := p.Click(context.Background(), tc.x, tc.y, tc.button, tc.count, tc.hold); code(err) != tc.wantCode {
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
	if _, err := p2.Type(context.Background(), "secret", false); code(err) != ESecret {
		t.Fatalf("want ESecret, got %v", err)
	}
	if _, err := p2.Type(context.Background(), "user@example.com", true); err != nil {
		t.Fatalf("not_secret should pass: %v", err)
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

func TestEveryCallIsLoggedAndTokensMasked(t *testing.T) {
	p, _ := setup(t, true, false, "Save")
	ctx := context.Background()
	_, _ = p.Type(ctx, "key ghp_abcdefghij1234567890XYZ", false)
	_, _ = p.Key(ctx, "hyper+x", 0) // refused: bad chord
	data, err := os.ReadFile(p.Log.Path)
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
	if _, err := p.Key(context.Background(), "ctrl+v", 0); code(err) != ESecret {
		t.Fatalf("want ESecret, got %v", err)
	}
	if _, err := p.Key(context.Background(), "tab", 0); err != nil {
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

func TestAutoFocusesTheTarget(t *testing.T) {
	p, f := setup(t, false, false, "Save") // nothing of the attached app has focus
	if _, err := p.Screenshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(f.calls, func(c []string) bool { return c[len(c)-1] == "[con_id=7] focus" }) {
		t.Fatalf("target was not focused: %v", f.calls)
	}
}

func TestGivesUpIfFocusDoesNotStick(t *testing.T) {
	p, f := setup(t, false, false, "Save")
	f.focused = f.tree // focus command has no effect
	if _, err := p.Screenshot(context.Background()); code(err) != EInternal {
		t.Fatalf("want EInternal, got %v", err)
	}
}

func TestClickHoldsTheButtonSoGamesSeeIt(t *testing.T) {
	p, _ := setup(t, true, false, "Save")
	ctx := context.Background()
	if _, err := p.Screenshot(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := p.Click(ctx, 40, 30, "left", 1, 0); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < TapMS*time.Millisecond {
		t.Fatalf("default click held only %v", d)
	}
	start = time.Now()
	if _, err := p.Click(ctx, 40, 30, "left", 1, 200); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Fatalf("hold_ms 200 held only %v", d)
	}
}

func TestKeyTapIsHeldByDefault(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	if _, err := p.Key(context.Background(), "e", 0); err != nil {
		t.Fatal(err)
	}
	want := []string{"-P", "e", "-s", fmt.Sprint(TapMS), "-p", "e"}
	if !slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "wtype" && slices.Equal(c[3:], want) }) {
		t.Fatalf("tap not held for %d ms: %v", TapMS, f.calls)
	}
	if _, err := p.Key(context.Background(), "e", MaxHoldMS+1); code(err) != EBadArgument {
		t.Fatalf("want EBadArgument, got %v", err)
	}
}

func TestFocusRetriesWhenItIsSlowToStick(t *testing.T) {
	p, f := setup(t, false, false, "Save")
	f.slow = 1 // the first focus command is lost
	if _, err := p.Screenshot(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestBatchRunsStepsInOrderWithOneScreenshot(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	ctx := context.Background()
	if _, err := p.Screenshot(ctx); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	start := time.Now()
	rep, err := p.Batch(ctx, []Step{
		{Key: "w", HoldMS: 100},
		{Click: []float64{40, 30}, Button: "right"},
		{WaitMS: 50},
		{Key: "w+d"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// key holds happen inside wtype (faked here); the click hold and the wait sleep in process
	if d := time.Since(start); d < (TapMS+50)*time.Millisecond {
		t.Fatalf("batch too fast: %v", d)
	}
	var order []string
	grims := 0
	for _, c := range f.calls {
		switch {
		case c[0] == "wtype":
			order = append(order, "key "+c[4])
		case slices.Contains(c, "press"):
			order = append(order, "click "+c[len(c)-1])
		case c[0] == "grim":
			grims++
		}
	}
	if !slices.Equal(order, []string{"key w", "click button3", "key w"}) || grims != 1 {
		t.Fatalf("order %v, %d screenshots", order, grims)
	}
	if rep.Image == nil || rep.Result["steps_done"] != 4 {
		t.Fatalf("reply %v", rep.Result)
	}
}

func TestBatchValidatesAllStepsBeforeActing(t *testing.T) {
	tests := []struct {
		name  string
		steps []Step
	}{
		{"empty", nil},
		{"too many", make([]Step, MaxSteps+1)},
		{"no action", []Step{{}}},
		{"two actions", []Step{{Key: "w", WaitMS: 10}}},
		{"bad chord", []Step{{Key: "w"}, {Key: "hyper+x"}}},
		{"bad click", []Step{{Click: []float64{1}}}},
		{"bad button", []Step{{Click: []float64{1, 1}, Button: "back"}}},
		{"bad hold", []Step{{Key: "w", HoldMS: MaxHoldMS + 1}}},
		{"too long", []Step{{Key: "w", HoldMS: 5000}, {Key: "w", HoldMS: 5000}, {Key: "w", HoldMS: 5000},
			{Key: "w", HoldMS: 5000}, {Key: "w", HoldMS: 5000}, {Key: "w", HoldMS: 5000}, {WaitMS: 5000}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t, true, false, "Save")
			if _, err := p.Screenshot(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.calls = nil
			if _, err := p.Batch(context.Background(), tc.steps); code(err) != EBadArgument {
				t.Fatalf("want EBadArgument, got %v", err)
			}
			if slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "wtype" || slices.Contains(c, "press") }) {
				t.Fatalf("acted before validating: %v", f.calls)
			}
		})
	}
}

func TestBatchStopsAtTheFailingStep(t *testing.T) {
	p, f := setup(t, true, false, "Save")
	ctx := context.Background()
	if _, err := p.Screenshot(ctx); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	_, err := p.Batch(ctx, []Step{{Key: "a"}, {Click: []float64{450, 300}}, {Key: "b"}}) // click is covered by window 11
	if code(err) != EOccluded || !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("want EOccluded at step 2, got %v", err)
	}
	if slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "wtype" && c[4] == "b" }) {
		t.Fatal("ran a step after the failure")
	}
}

func TestBatchGuardsPasteOnLoginScreens(t *testing.T) {
	p, _ := setup(t, false, true, "Sign in")
	if _, err := p.Batch(context.Background(), []Step{{Key: "ctrl+v"}}); code(err) != ESecret {
		t.Fatalf("want ESecret, got %v", err)
	}
}

// sandboxed attaches a sandbox target: app pid 400, X window 0x2a00004 on display :12.
func sandboxed(t *testing.T) (*Pilot, *fake) {
	t.Helper()
	p, f := setup(t, true, false, "Save")
	if err := state.SaveTarget(state.Target{ID: 0x2a00004, PID: 400, App: "Stardew Valley", Display: ":12"}); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return p, f
}

func noSway(t *testing.T, f *fake) {
	t.Helper()
	if slices.ContainsFunc(f.calls, func(c []string) bool { return c[0] == "swaymsg" || c[0] == "grim" || c[0] == "wtype" }) {
		t.Fatalf("a sandbox action touched the user's desktop: %v", f.calls)
	}
}

func TestSandboxScreenshotUsesItsOwnDisplay(t *testing.T) {
	p, f := sandboxed(t)
	rep, err := p.Screenshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	noSway(t, f)
	imp := f.xcalls[len(f.xcalls)-1]
	if imp[0] != "import" || !slices.Contains(imp, "root") || imp[slices.Index(imp, "-resize")+1] != "1280x720" {
		t.Fatalf("import argv = %v", imp)
	}
	if rep.Image == nil || rep.Result["image"].(map[string]any)["width"] != 1280 || rep.Result["window"].(map[string]any)["kind"] != "sandbox" {
		t.Fatalf("reply = %v", rep.Result)
	}
	if !slices.ContainsFunc(f.xcalls, func(c []string) bool { return slices.Contains(c, "windowfocus") && slices.Contains(c, "44040196") }) {
		t.Fatalf("the sandboxed window was not focused on its display: %v", f.xcalls)
	}
}

func TestSandboxClickAndKeysStayInTheSandbox(t *testing.T) {
	p, f := sandboxed(t)
	ctx := context.Background()
	if _, err := p.Screenshot(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Click(ctx, 640, 360, "right", 1, 0); err != nil { // image 1280x720 of a 1600x900 display
		t.Fatal(err)
	}
	click := []string{"xdotool", "mousemove", "800", "450", "mousedown", "3", "sleep", "0.060", "mouseup", "3"}
	if !slices.ContainsFunc(f.xcalls, func(c []string) bool { return slices.Equal(c, click) }) {
		t.Fatalf("no sandbox click %v in %v", click, f.xcalls)
	}
	if _, err := p.Batch(ctx, []Step{{Key: "w", HoldMS: 300}, {Click: []float64{10, 10}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Type(ctx, "hi", false); err != nil {
		t.Fatal(err)
	}
	noSway(t, f)
	if !slices.ContainsFunc(f.xcalls, func(c []string) bool { return slices.Contains(c, "keydown") && slices.Contains(c, "w") }) {
		t.Fatalf("key not sent to the sandbox: %v", f.xcalls)
	}
}

func TestSandboxAppGone(t *testing.T) {
	p, f := sandboxed(t)
	f.xgone = true
	if _, err := p.Screenshot(context.Background()); code(err) != ETargetGone {
		t.Fatalf("want ETargetGone, got %v", err)
	}
	if _, err := p.Key(context.Background(), "e", 0); code(err) != ETargetGone {
		t.Fatalf("want ETargetGone, got %v", err)
	}
}

func TestSandboxAppFollowsTheWindowSize(t *testing.T) {
	p, f := sandboxed(t)
	resized := func() bool {
		return slices.ContainsFunc(f.xcalls, func(c []string) bool { return slices.Contains(c, "windowsize") })
	}
	if _, err := p.Screenshot(context.Background()); err != nil || resized() {
		t.Fatalf("resized an app that already fills the display: %v %v", err, f.xcalls)
	}
	f.xwin = "1280x720" // the user made the sandbox window bigger
	if _, err := p.Screenshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"xdotool", "windowmove", "44040196", "0", "0", "windowsize", "44040196", "1600", "900"}
	if !slices.ContainsFunc(f.xcalls, func(c []string) bool { return slices.Equal(c, want) }) {
		t.Fatalf("app not stretched to the display: %v", f.xcalls)
	}
}
