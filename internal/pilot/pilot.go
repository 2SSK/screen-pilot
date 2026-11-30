// Package pilot is the tool logic: every action targets the attached app only, and is logged.
package pilot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // decode screenshot size
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/2SSK/screen-pilot/internal/actlog"
	"github.com/2SSK/screen-pilot/internal/keys"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

// Code is a stable error code the agent can act on.
type Code string

// Error codes.
const (
	ENoTarget     Code = "E_NO_TARGET"        // ask the user to run `screen-pilot attach`
	ETargetGone   Code = "E_TARGET_GONE"      // the attached window closed; ask the user to re-attach
	EStale        Code = "E_STALE_SCREENSHOT" // take a new screenshot first
	ESecret       Code = "E_SECRET"           // login/secret screen: ask the user to do this step
	EBadArgument  Code = "E_BAD_ARGUMENT"     // fix the input
	EOccluded     Code = "E_OCCLUDED"         // another app's window covers the point
	ENotRendering Code = "E_NOT_RENDERING"    // the screen produced no frame (display off or locked?)
	EDependency   Code = "E_DEPENDENCY"       // a binary is missing
	ELog          Code = "E_LOG"              // the action log is unwritable; nothing may run
	EInternal     Code = "E_INTERNAL"         // unexpected failure
)

// Error is returned to the agent as text.
type Error struct {
	Code Code
	Msg  string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Msg }

func fail(c Code, format string, a ...any) *Error { return &Error{c, fmt.Sprintf(format, a...)} }

// LoginRE matches window titles where typing or pasting must be done by the human.
var LoginRE = regexp.MustCompile(`(?i)log ?in|sign ?in|password|passcode|passphrase|2fa|otp|verification code|one.time code|payment|card number`)

// PasteRE matches chords that paste the clipboard, which may hold a secret.
var PasteRE = regexp.MustCompile(`(?i)^(ctrl\+(shift\+)?v|shift\+insert)$`)

// TapMS is how long a key or button is held when the agent gives no hold_ms: long enough for a game polling
// once per frame (~16 ms at 60 fps) to see it, short of key repeat (~500 ms).
const TapMS = 60

// MaxHoldMS caps how long a key or button may be held.
const MaxHoldMS = 5000

// holdMS validates an agent's hold_ms; 0 means a tap.
func holdMS(ms int) (int, error) {
	if ms < 0 || ms > MaxHoldMS {
		return 0, fmt.Errorf("hold_ms must be 0..%d", MaxHoldMS)
	}
	if ms == 0 {
		return TapMS, nil
	}
	return ms, nil
}

// focusTries is how many times focus is requested before giving up; Xwayland games can take a moment to accept it.
const focusTries = 3

// Reply is a tool result: JSON-able fields plus an optional JPEG screenshot.
type Reply struct {
	Result map[string]any
	Image  []byte
}

// ImageMIME is the screenshot format: JPEG is several times smaller than PNG for the same pixels.
const ImageMIME = "image/jpeg"

// jpegQuality balances screenshot size against legibility of small text.
const jpegQuality = "85"

// Shot remembers what the latest screenshot showed, for coordinate mapping.
type Shot struct {
	WinID int64
	Rect  sway.Rect
	Scale float64 // image pixels per logical pixel
}

// Pilot holds the server-side state. Actions are serialized.
type Pilot struct {
	Sway    sway.Client
	R       run.Runner
	X       func(display string) run.Runner // runs commands against a sandbox's own X display
	Log     *actlog.Log
	LogErr  error
	MaxEdge int
	Settle  time.Duration

	mu   sync.Mutex
	last *Shot
}

func (p *Pilot) do(ctx context.Context, tool string, args map[string]any, fn func(context.Context) (Reply, error)) (Reply, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Log == nil {
		return Reply{}, fail(ELog, "action log unavailable (%v); nothing may run", p.LogErr)
	}
	rep, err := fn(ctx)
	rec := actlog.Record{Tool: tool, Args: args, Outcome: "ok", Result: rep.Result}
	if err != nil {
		var pe *Error
		if !errors.As(err, &pe) {
			pe = classify(err)
		}
		err, rep = pe, Reply{}
		rec.Outcome, rec.Error, rec.Result = "refused", pe.Error(), nil
		if pe.Code == EInternal || pe.Code == EDependency {
			rec.Outcome = "error"
		}
	}
	if werr := p.Log.Write(rec); werr != nil {
		return Reply{}, fail(ELog, "cannot write the action log: %v", werr)
	}
	slog.Info("tool", "tool", tool, "outcome", rec.Outcome, "error", rec.Error)
	return rep, err
}

func classify(err error) *Error {
	switch {
	case errors.Is(err, run.ErrMissing):
		return fail(EDependency, "%v", err)
	case errors.Is(err, run.ErrForbidden):
		return fail(EBadArgument, "%v", err)
	default:
		return fail(EInternal, "%v", err)
	}
}

// focus resolves the attached app and makes sure it has focus, focusing the target window if needed.
// It returns the window to act on: the focused window if it belongs to the attached app (its dialogs and
// popups), else the target window itself, plus all windows for the occlusion check.
func (p *Pilot) focus(ctx context.Context) (state.Target, sway.Window, []sway.Window, error) {
	t, ok, err := state.LoadTarget()
	if err != nil {
		return t, sway.Window{}, nil, err
	}
	if !ok {
		return t, sway.Window{}, nil, fail(ENoTarget, "no window attached; ask the user to run `screen-pilot attach`")
	}
	if t.Display != "" {
		w, err := p.sandbox(ctx, t)
		return t, w, nil, err
	}
	for attempt := 0; ; attempt++ {
		ws, err := p.Sway.Windows(ctx)
		if err != nil {
			return t, sway.Window{}, nil, err
		}
		tw, ok := sway.ByID(ws, t.ID)
		if !ok || tw.PID != t.PID {
			return t, sway.Window{}, nil, fail(ETargetGone, "the attached window (%s) is gone; ask the user to re-attach", t.App)
		}
		if f, ok := sway.Focused(ws); ok && f.PID == t.PID && f.Visible {
			return t, f, ws, nil
		}
		if attempt == focusTries {
			return t, sway.Window{}, nil, fail(EInternal, "could not focus the attached window")
		}
		if err := p.Sway.Focus(ctx, t.ID); err != nil {
			return t, sway.Window{}, nil, err
		}
		select {
		case <-ctx.Done():
			return t, sway.Window{}, nil, ctx.Err()
		case <-time.After(time.Duration(attempt) * 50 * time.Millisecond): // 0, 50, 100 ms
		}
	}
}

// sandbox checks that the sandboxed app's window still exists and focuses it on the sandbox's own X display. The
// user's desktop (sway focus, seat, keyboard) is never touched. The app is kept filling the display, which follows
// the size of the sandbox window on the desktop, so the display is the app.
// X window ids are not reused while the server runs, so the id alone identifies the app.
func (p *Pilot) sandbox(ctx context.Context, t state.Target) (sway.Window, error) {
	x := p.X(t.Display)
	wid := strconv.FormatInt(t.ID, 10)
	res, err := x.Run(ctx, []string{"xdotool", "getwindowname", wid, "getwindowgeometry", "--shell", wid,
		"windowfocus", wid, "getdisplaygeometry"}, 3*time.Second)
	if err != nil {
		return sway.Window{}, err
	}
	if res.Code != 0 {
		return sway.Window{}, fail(ETargetGone, "the sandboxed app (%s) is gone; ask the user to start it again with `screen-pilot sandbox`", t.App)
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	var wd, ht int
	if _, err := fmt.Sscanf(lines[len(lines)-1], "%d %d", &wd, &ht); err != nil || wd <= 0 || ht <= 0 {
		return sway.Window{}, fail(EInternal, "cannot read the sandbox size: %q", res.Stdout)
	}
	geo := map[string]string{}
	for _, l := range lines[1 : len(lines)-1] {
		if k, v, ok := strings.Cut(l, "="); ok {
			geo[k] = v
		}
	}
	if geo["X"] != "0" || geo["Y"] != "0" || geo["WIDTH"] != strconv.Itoa(wd) || geo["HEIGHT"] != strconv.Itoa(ht) {
		res, err := x.Run(ctx, []string{"xdotool", "windowmove", wid, "0", "0", "windowsize", wid, strconv.Itoa(wd), strconv.Itoa(ht)}, 3*time.Second)
		if err != nil {
			return sway.Window{}, err
		}
		if res.Code != 0 {
			return sway.Window{}, fail(EInternal, "resize the sandboxed app: %s", strings.TrimSpace(string(res.Stderr)))
		}
	}
	return sway.Window{ID: t.ID, PID: t.PID, App: t.App, Title: lines[0], Shell: sandboxShell,
		Rect: sway.Rect{Width: wd, Height: ht}, Focused: true, Visible: true}, nil
}

// sandboxShell marks a window that lives in a sandbox X display.
const sandboxShell = "sandbox"

// on returns the runner for the target: the sandbox's display, or the user's desktop.
func (p *Pilot) on(t state.Target) run.Runner {
	if t.Display != "" {
		return p.X(t.Display)
	}
	return p.R
}

func brief(w sway.Window) map[string]any {
	return map[string]any{"id": w.ID, "app": w.App, "title": w.Title, "kind": w.Shell,
		"size": []int{w.Rect.Width, w.Rect.Height}}
}

func (p *Pilot) capture(ctx context.Context, t state.Target, w sway.Window) (Reply, error) {
	edge := float64(p.MaxEdge) / float64(max(w.Rect.Width, w.Rect.Height))
	var argv []string
	if w.Shell == sandboxShell {
		scale := math.Min(1, edge)
		size := fmt.Sprintf("%dx%d", int(math.Round(float64(w.Rect.Width)*scale)), int(math.Round(float64(w.Rect.Height)*scale)))
		argv = []string{"import", "-window", "root", "-resize", size, "-quality", jpegQuality, "jpg:-"}
	} else {
		outScale, err := p.Sway.MaxScale(ctx)
		if err != nil {
			return Reply{}, err
		}
		geom := fmt.Sprintf("%d,%d %dx%d", w.Rect.X, w.Rect.Y, w.Rect.Width, w.Rect.Height)
		argv = []string{"grim", "-g", geom, "-s", fmt.Sprintf("%.4f", math.Min(outScale, edge)), "-t", "jpeg", "-q", jpegQuality, "-"}
	}
	res, err := p.on(t).Run(ctx, argv, 4*time.Second)
	if errors.Is(err, run.ErrTimeout) {
		return Reply{}, fail(ENotRendering, "the screen produced no frame in 4 s (display off or locked?); ask the user")
	}
	if err != nil {
		return Reply{}, err
	}
	if res.Code != 0 {
		return Reply{}, fail(EInternal, "%s: %s", argv[0], strings.TrimSpace(string(res.Stderr)))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Stdout))
	if err != nil {
		return Reply{}, fail(EInternal, "screenshot is not an image: %v", err)
	}
	p.last = &Shot{WinID: w.ID, Rect: w.Rect, Scale: float64(cfg.Width) / float64(w.Rect.Width)}
	return Reply{Result: map[string]any{"window": brief(w), "image": map[string]any{"width": cfg.Width, "height": cfg.Height}},
		Image: res.Stdout}, nil
}

// after waits for the UI to settle and returns a fresh view of the attached app.
func (p *Pilot) after(ctx context.Context, result map[string]any) (Reply, error) {
	select {
	case <-ctx.Done():
		return Reply{}, ctx.Err()
	case <-time.After(p.Settle):
	}
	t, w, _, err := p.focus(ctx)
	if err != nil {
		return Reply{}, err
	}
	rep, err := p.capture(ctx, t, w)
	if err != nil {
		return Reply{}, err
	}
	for k, v := range rep.Result {
		result[k] = v
	}
	rep.Result = result
	return rep, nil
}

// Screenshot shows the attached app's current window.
func (p *Pilot) Screenshot(ctx context.Context) (Reply, error) {
	return p.do(ctx, "screenshot", nil, func(ctx context.Context) (Reply, error) {
		t, w, _, err := p.focus(ctx)
		if err != nil {
			return Reply{}, err
		}
		return p.capture(ctx, t, w)
	})
}

// Click clicks at (x, y) in pixels of the latest screenshot, holding the button for hold ms (0: a tap).
func (p *Pilot) Click(ctx context.Context, x, y float64, button string, count, hold int) (Reply, error) {
	args := map[string]any{"x": x, "y": y, "button": button, "count": count, "hold_ms": hold}
	return p.do(ctx, "click", args, func(ctx context.Context) (Reply, error) {
		ms, err := checkClick(button, count, hold)
		if err != nil {
			return Reply{}, err
		}
		if err := p.click(ctx, x, y, button, count, ms); err != nil {
			return Reply{}, err
		}
		return p.after(ctx, map[string]any{"clicked": []float64{x, y}})
	})
}

// checkClick validates click arguments and returns the hold in ms.
func checkClick(button string, count, hold int) (int, error) {
	if _, ok := sway.Button[button]; !ok || count < 1 || count > 3 {
		return 0, fail(EBadArgument, "button must be left|right|middle and count 1..3")
	}
	ms, err := holdMS(hold)
	if err != nil {
		return 0, fail(EBadArgument, "%v", err)
	}
	return ms, nil
}

// click clicks at (x, y) of the latest screenshot after the focus, freshness and occlusion checks.
func (p *Pilot) click(ctx context.Context, x, y float64, button string, count, ms int) error {
	t, w, ws, err := p.focus(ctx)
	if err != nil {
		return err
	}
	if p.last == nil || p.last.WinID != w.ID || p.last.Rect != w.Rect {
		return fail(EStale, "take a screenshot first: the window changed or was never captured")
	}
	lx := w.Rect.X + int(math.Round(x/p.last.Scale))
	ly := w.Rect.Y + int(math.Round(y/p.last.Scale))
	if !w.Rect.Contains(lx, ly) {
		return fail(EBadArgument, "(%g, %g) is outside the screenshot", x, y)
	}
	if w.Shell == sandboxShell {
		return p.sandboxClick(ctx, t, lx, ly, button, count, ms)
	}
	for _, o := range ws {
		if o.Floating && o.Visible && o.PID != t.PID && o.Rect.Contains(lx, ly) {
			return fail(EOccluded, "another app (%s) covers that point; ask the user to move it", o.App)
		}
	}
	seat, err := p.Sway.Seat(ctx)
	if err != nil {
		return err
	}
	return p.Sway.Click(ctx, seat, lx, ly, button, count, time.Duration(ms)*time.Millisecond)
}

// sandboxClick clicks with the sandbox display's own pointer.
func (p *Pilot) sandboxClick(ctx context.Context, t state.Target, x, y int, button string, count, ms int) error {
	b := strings.TrimPrefix(sway.Button[button], "button")
	argv := []string{"xdotool", "mousemove", strconv.Itoa(x), strconv.Itoa(y)}
	for i := range count {
		if i > 0 {
			argv = append(argv, "sleep", "0.060")
		}
		argv = append(argv, "mousedown", b, "sleep", fmt.Sprintf("%.3f", float64(ms)/1000), "mouseup", b)
	}
	res, err := p.on(t).Run(ctx, argv, 10*time.Second)
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return fail(EInternal, "xdotool: %s", strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// keyboard focuses the app, applies the secret guard and runs a wtype/xdotool argv.
func (p *Pilot) keyboard(ctx context.Context, argv func(sway.Window) ([]string, error), secretGuard bool) error {
	t, w, _, err := p.focus(ctx)
	if err != nil {
		return err
	}
	if secretGuard && LoginRE.MatchString(w.Title) {
		return fail(ESecret, "the window looks like a login or secret screen (%q); ask the user to do this step, "+
			"or retry with not_secret=true only for a visible non-secret field such as a username", w.Title)
	}
	a, err := argv(w)
	if err != nil {
		return fail(EBadArgument, "%v", err)
	}
	res, err := p.on(t).Run(ctx, a, 10*time.Second+time.Duration(len(a[len(a)-1]))*30*time.Millisecond)
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return fail(EInternal, "%s: %s", a[0], strings.TrimSpace(string(res.Stderr)))
	}
	return nil
}

// Type types text into the attached app's focused field.
func (p *Pilot) Type(ctx context.Context, text string, notSecret bool) (Reply, error) {
	args := map[string]any{"text": actlog.Mask(text), "not_secret": notSecret}
	return p.do(ctx, "type", args, func(ctx context.Context) (Reply, error) {
		err := p.keyboard(ctx, func(w sway.Window) ([]string, error) { return keys.TextArgv(text, w.X11()) }, !notSecret)
		if err != nil {
			return Reply{}, err
		}
		return p.after(ctx, map[string]any{"typed_chars": len([]rune(text))})
	})
}

// Key presses a key chord in the attached app, holding it for hold ms (0: a tap; longer e.g. to walk in a game).
// Paste chords count as typing a secret.
func (p *Pilot) Key(ctx context.Context, chord string, hold int) (Reply, error) {
	return p.do(ctx, "key", map[string]any{"chord": chord, "hold_ms": hold}, func(ctx context.Context) (Reply, error) {
		c, ms, err := checkKey(chord, hold)
		if err != nil {
			return Reply{}, err
		}
		if err := p.press(ctx, chord, c, ms); err != nil {
			return Reply{}, err
		}
		return p.after(ctx, map[string]any{"key": chord})
	})
}

// checkKey parses a chord and validates its hold.
func checkKey(chord string, hold int) (keys.Chord, int, error) {
	ms, err := holdMS(hold)
	if err != nil {
		return keys.Chord{}, 0, fail(EBadArgument, "%v", err)
	}
	c, err := keys.Parse(chord)
	if err != nil {
		return keys.Chord{}, 0, fail(EBadArgument, "%v", err)
	}
	return c, ms, nil
}

// press holds a parsed chord for ms; paste chords are refused on login screens.
func (p *Pilot) press(ctx context.Context, chord string, c keys.Chord, ms int) error {
	return p.keyboard(ctx, func(w sway.Window) ([]string, error) { return keys.ChordArgv(c, w.X11(), ms), nil },
		PasteRE.MatchString(strings.ReplaceAll(chord, " ", "")))
}

// MaxSteps caps the steps in one batch, and MaxBatchMS the time its holds and waits add up to.
const (
	MaxSteps   = 30
	MaxBatchMS = 30000
)

// Step is one batch action: exactly one of Key, Click or WaitMS.
type Step struct {
	Key    string    `json:"key,omitempty" jsonschema:"key or chord to press, as in the key tool (e.g. w, c, w+d, escape)"`
	Click  []float64 `json:"click,omitempty" jsonschema:"[x, y] to click, in pixels of the latest screenshot"`
	Button string    `json:"button,omitempty" jsonschema:"for click: left (default), right or middle"`
	Count  int       `json:"count,omitempty" jsonschema:"for click: 1 (default), 2 or 3"`
	HoldMS int       `json:"hold_ms,omitempty" jsonschema:"for key or click: hold this many ms (0..5000); 0 = a 60 ms tap"`
	WaitMS int       `json:"wait_ms,omitempty" jsonschema:"wait this many ms (1..5000), e.g. for an animation or menu"`
}

// plan is a validated step.
type plan struct {
	step  Step
	chord keys.Chord
	ms    int // hold or wait
	cost  int // time the step takes: ms per click times count
}

func checkSteps(steps []Step) ([]plan, error) {
	if len(steps) == 0 || len(steps) > MaxSteps {
		return nil, fail(EBadArgument, "a batch has 1..%d steps", MaxSteps)
	}
	plans := make([]plan, len(steps))
	total := 0
	for i, s := range steps {
		n := 0
		for _, set := range []bool{s.Key != "", s.Click != nil, s.WaitMS != 0} {
			if set {
				n++
			}
		}
		if n != 1 {
			return nil, fail(EBadArgument, "step %d: give exactly one of key, click or wait_ms", i+1)
		}
		pl := plan{step: s}
		var err error
		switch {
		case s.Key != "":
			pl.chord, pl.ms, err = checkKey(s.Key, s.HoldMS)
		case s.Click != nil:
			if len(s.Click) != 2 {
				err = fail(EBadArgument, "click is [x, y]")
				break
			}
			if pl.step.Button == "" {
				pl.step.Button = "left"
			}
			if pl.step.Count == 0 {
				pl.step.Count = 1
			}
			pl.ms, err = checkClick(pl.step.Button, pl.step.Count, s.HoldMS)
		default:
			if s.WaitMS < 1 || s.WaitMS > MaxHoldMS {
				err = fail(EBadArgument, "wait_ms must be 1..%d", MaxHoldMS)
			}
			pl.ms = s.WaitMS
		}
		if err != nil {
			return nil, fail(EBadArgument, "step %d: %v", i+1, strings.TrimPrefix(err.Error(), string(EBadArgument)+": "))
		}
		pl.cost = pl.ms * max(pl.step.Count, 1)
		total += pl.cost
		plans[i] = pl
	}
	if total > MaxBatchMS {
		return nil, fail(EBadArgument, "the holds and waits add up to %d ms; a batch may take at most %d", total, MaxBatchMS)
	}
	return plans, nil
}

// Batch runs steps back to back (all validated first), stops at the first failure, and returns one screenshot.
func (p *Pilot) Batch(ctx context.Context, steps []Step) (Reply, error) {
	return p.do(ctx, "batch", map[string]any{"steps": steps}, func(ctx context.Context) (Reply, error) {
		plans, err := checkSteps(steps)
		if err != nil {
			return Reply{}, err
		}
		for i, pl := range plans {
			s := pl.step
			switch {
			case s.Key != "":
				err = p.press(ctx, s.Key, pl.chord, pl.ms)
			case s.Click != nil:
				err = p.click(ctx, s.Click[0], s.Click[1], s.Button, s.Count, pl.ms)
			default:
				select {
				case <-ctx.Done():
					err = ctx.Err()
				case <-time.After(time.Duration(pl.ms) * time.Millisecond):
				}
			}
			if err != nil {
				var pe *Error
				if !errors.As(err, &pe) {
					pe = classify(err)
				}
				return Reply{}, fail(pe.Code, "step %d of %d: %s (steps before it ran)", i+1, len(plans), pe.Msg)
			}
		}
		return p.after(ctx, map[string]any{"steps_done": len(plans)})
	})
}
