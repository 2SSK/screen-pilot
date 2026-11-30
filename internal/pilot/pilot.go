// Package pilot is the tool logic: every action targets the attached app only, and is logged.
package pilot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png" // decode screenshot size
	"log/slog"
	"math"
	"regexp"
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

// Reply is a tool result: JSON-able fields plus an optional PNG.
type Reply struct {
	Result map[string]any
	PNG    []byte
}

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

func brief(w sway.Window) map[string]any {
	return map[string]any{"id": w.ID, "app": w.App, "title": w.Title, "kind": w.Shell,
		"size": []int{w.Rect.Width, w.Rect.Height}}
}

func (p *Pilot) capture(ctx context.Context, w sway.Window) (Reply, error) {
	outScale, err := p.Sway.MaxScale(ctx)
	if err != nil {
		return Reply{}, err
	}
	scale := math.Min(outScale, float64(p.MaxEdge)/float64(max(w.Rect.Width, w.Rect.Height)))
	geom := fmt.Sprintf("%d,%d %dx%d", w.Rect.X, w.Rect.Y, w.Rect.Width, w.Rect.Height)
	res, err := p.R.Run(ctx, []string{"grim", "-g", geom, "-s", fmt.Sprintf("%.4f", scale), "-t", "png", "-"}, 4*time.Second)
	if errors.Is(err, run.ErrTimeout) {
		return Reply{}, fail(ENotRendering, "the screen produced no frame in 4 s (display off or locked?); ask the user")
	}
	if err != nil {
		return Reply{}, err
	}
	if res.Code != 0 {
		return Reply{}, fail(EInternal, "grim: %s", strings.TrimSpace(string(res.Stderr)))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Stdout))
	if err != nil {
		return Reply{}, fail(EInternal, "screenshot is not an image: %v", err)
	}
	p.last = &Shot{WinID: w.ID, Rect: w.Rect, Scale: float64(cfg.Width) / float64(w.Rect.Width)}
	return Reply{Result: map[string]any{"window": brief(w), "image": map[string]any{"width": cfg.Width, "height": cfg.Height}},
		PNG: res.Stdout}, nil
}

// after waits for the UI to settle and returns a fresh view of the attached app.
func (p *Pilot) after(ctx context.Context, result map[string]any) (Reply, error) {
	select {
	case <-ctx.Done():
		return Reply{}, ctx.Err()
	case <-time.After(p.Settle):
	}
	_, w, _, err := p.focus(ctx)
	if err != nil {
		return Reply{}, err
	}
	rep, err := p.capture(ctx, w)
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
		_, w, _, err := p.focus(ctx)
		if err != nil {
			return Reply{}, err
		}
		return p.capture(ctx, w)
	})
}

// Click clicks at (x, y) in pixels of the latest screenshot, holding the button for hold ms (0: a tap).
func (p *Pilot) Click(ctx context.Context, x, y float64, button string, count, hold int) (Reply, error) {
	args := map[string]any{"x": x, "y": y, "button": button, "count": count, "hold_ms": hold}
	return p.do(ctx, "click", args, func(ctx context.Context) (Reply, error) {
		if _, ok := sway.Button[button]; !ok || count < 1 || count > 3 {
			return Reply{}, fail(EBadArgument, "button must be left|right|middle and count 1..3")
		}
		ms, err := holdMS(hold)
		if err != nil {
			return Reply{}, fail(EBadArgument, "%v", err)
		}
		t, w, ws, err := p.focus(ctx)
		if err != nil {
			return Reply{}, err
		}
		if p.last == nil || p.last.WinID != w.ID || p.last.Rect != w.Rect {
			return Reply{}, fail(EStale, "take a screenshot first: the window changed or was never captured")
		}
		lx := w.Rect.X + int(math.Round(x/p.last.Scale))
		ly := w.Rect.Y + int(math.Round(y/p.last.Scale))
		if !w.Rect.Contains(lx, ly) {
			return Reply{}, fail(EBadArgument, "(%g, %g) is outside the screenshot", x, y)
		}
		for _, o := range ws {
			if o.Floating && o.Visible && o.PID != t.PID && o.Rect.Contains(lx, ly) {
				return Reply{}, fail(EOccluded, "another app (%s) covers that point; ask the user to move it", o.App)
			}
		}
		seat, err := p.Sway.Seat(ctx)
		if err != nil {
			return Reply{}, err
		}
		if err := p.Sway.Click(ctx, seat, lx, ly, button, count, time.Duration(ms)*time.Millisecond); err != nil {
			return Reply{}, err
		}
		return p.after(ctx, map[string]any{"clicked": []float64{x, y}})
	})
}

func (p *Pilot) keyboard(ctx context.Context, argv func(sway.Window) ([]string, error), secretGuard bool, result map[string]any) (Reply, error) {
	_, w, _, err := p.focus(ctx)
	if err != nil {
		return Reply{}, err
	}
	if secretGuard && LoginRE.MatchString(w.Title) {
		return Reply{}, fail(ESecret, "the window looks like a login or secret screen (%q); ask the user to do this step, "+
			"or retry with not_secret=true only for a visible non-secret field such as a username", w.Title)
	}
	a, err := argv(w)
	if err != nil {
		return Reply{}, fail(EBadArgument, "%v", err)
	}
	res, err := p.R.Run(ctx, a, 10*time.Second+time.Duration(len(a[len(a)-1]))*30*time.Millisecond)
	if err != nil {
		return Reply{}, err
	}
	if res.Code != 0 {
		return Reply{}, fail(EInternal, "%s: %s", a[0], strings.TrimSpace(string(res.Stderr)))
	}
	return p.after(ctx, result)
}

// Type types text into the attached app's focused field.
func (p *Pilot) Type(ctx context.Context, text string, notSecret bool) (Reply, error) {
	args := map[string]any{"text": actlog.Mask(text), "not_secret": notSecret}
	return p.do(ctx, "type", args, func(ctx context.Context) (Reply, error) {
		return p.keyboard(ctx, func(w sway.Window) ([]string, error) { return keys.TextArgv(text, w.XWayland()) },
			!notSecret, map[string]any{"typed_chars": len([]rune(text))})
	})
}

// Key presses a key chord in the attached app, holding it for hold ms (0: a tap; longer e.g. to walk in a game).
// Paste chords count as typing a secret.
func (p *Pilot) Key(ctx context.Context, chord string, hold int) (Reply, error) {
	return p.do(ctx, "key", map[string]any{"chord": chord, "hold_ms": hold}, func(ctx context.Context) (Reply, error) {
		return p.keyboard(ctx, func(w sway.Window) ([]string, error) {
			ms, err := holdMS(hold)
			if err != nil {
				return nil, err
			}
			c, err := keys.Parse(chord)
			if err != nil {
				return nil, err
			}
			return keys.ChordArgv(c, w.XWayland(), ms), nil
		}, PasteRE.MatchString(strings.ReplaceAll(chord, " ", "")), map[string]any{"key": chord})
	})
}
