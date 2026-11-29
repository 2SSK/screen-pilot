// Package pilot is the tool logic: every action is checked against the attached window, executed, and logged.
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
	ENoTarget     Code = "E_NO_TARGET"         // ask the user to run `screen-pilot attach`
	ETargetGone   Code = "E_TARGET_GONE"       // the attached window closed; ask the user to re-attach
	ENotFocused   Code = "E_NOT_FOCUSED"       // call focus_target, or ask the user
	ENotVisible   Code = "E_NOT_VISIBLE"       // the window is on a hidden workspace or tab
	EStale        Code = "E_STALE_SCREENSHOT"  // take a new screenshot first
	EPaused       Code = "E_PAUSED"            // wait for the user; do not retry in a loop
	EHandover     Code = "E_HANDOVER_REQUIRED" // call handover
	EBadArgument  Code = "E_BAD_ARGUMENT"      // fix the input
	EOccluded     Code = "E_OCCLUDED"          // another app's window covers the point
	EDependency   Code = "E_DEPENDENCY"        // a binary is missing
	ELog          Code = "E_LOG"               // the action log is unwritable; nothing may run
	ENotRendering Code = "E_NOT_RENDERING"     // the screen produced no frame (display off or locked?)
	EInternal     Code = "E_INTERNAL"          // unexpected failure
)

// Error is returned to the agent as text.
type Error struct {
	Code Code
	Msg  string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Msg }

func fail(c Code, format string, a ...any) *Error { return &Error{c, fmt.Sprintf(format, a...)} }

// PasteRE matches chords that paste the clipboard, which may hold a secret.
var PasteRE = regexp.MustCompile(`(?i)^(ctrl\+(shift\+)?v|shift\+insert)$`)

// LoginRE matches window titles where typing must be done by the human.
var LoginRE = regexp.MustCompile(`(?i)log ?in|sign ?in|password|passcode|passphrase|2fa|otp|verification code|one.time code|payment|card number`)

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
	Sway            sway.Client
	R               run.Runner
	Log             *actlog.Log
	LogErr          error
	MaxEdge         int
	Settle          time.Duration
	HandoverTimeout time.Duration
	StartNag        func(msg string) error // shows the handover bar; nil in tests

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
		err = pe
		rec.Outcome, rec.Error, rec.Result, rep = "refused", pe.Error(), nil, Reply{}
		if pe.Code == EInternal || pe.Code == EDependency {
			rec.Outcome = "error"
		}
	}
	if werr := p.Log.Write(rec, rep.PNG); werr != nil {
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

// scope resolves the attached target and the window to act on: the focused window if it belongs to the
// attached app (dialogs, popups), else the target window itself.
func (p *Pilot) scope(ctx context.Context) (state.Target, sway.Window, []sway.Window, error) {
	t, ok, err := state.LoadTarget()
	if err != nil {
		return t, sway.Window{}, nil, err
	}
	if !ok {
		return t, sway.Window{}, nil, fail(ENoTarget, "no window attached; ask the user to run `screen-pilot attach`")
	}
	ws, err := p.Sway.Windows(ctx)
	if err != nil {
		return t, sway.Window{}, nil, err
	}
	tw, ok := sway.ByID(ws, t.ID)
	if !ok || tw.PID != t.PID {
		return t, sway.Window{}, nil, fail(ETargetGone, "the attached window (%s) is gone; ask the user to re-attach", t.App)
	}
	if f, ok := sway.Focused(ws); ok && f.PID == t.PID {
		return t, f, ws, nil
	}
	return t, tw, ws, nil
}

func notPaused() error {
	if reason, ok := state.Paused(); ok {
		return fail(EPaused, "%s. Wait for the user to run `screen-pilot resume`; do not retry in a loop", reason)
	}
	return nil
}

func requireFocus(w sway.Window) error {
	if !w.Visible {
		return fail(ENotVisible, "the attached app is not visible (hidden workspace or tab); call focus_target")
	}
	if !w.Focused {
		return fail(ENotFocused, "the attached app does not have focus; call focus_target or ask the user")
	}
	return nil
}

func brief(w sway.Window) map[string]any {
	return map[string]any{"id": w.ID, "app": w.App, "title": w.Title, "kind": w.Shell,
		"size": []int{w.Rect.Width, w.Rect.Height}, "focused": w.Focused}
}

func (p *Pilot) capture(ctx context.Context, w sway.Window) (Reply, error) {
	if !w.Visible {
		return Reply{}, fail(ENotVisible, "the attached app is not visible (hidden workspace or tab); call focus_target")
	}
	outScale, err := p.Sway.MaxScale(ctx)
	if err != nil {
		return Reply{}, err
	}
	scale := math.Min(outScale, float64(p.MaxEdge)/float64(max(w.Rect.Width, w.Rect.Height)))
	geom := fmt.Sprintf("%d,%d %dx%d", w.Rect.X, w.Rect.Y, w.Rect.Width, w.Rect.Height)
	res, err := p.R.Run(ctx, []string{"grim", "-g", geom, "-s", fmt.Sprintf("%.4f", scale), "-t", "png", "-"}, 4*time.Second)
	if errors.Is(err, run.ErrTimeout) {
		return Reply{}, fail(ENotRendering, "the screen produced no frame in 4 s (display off, locked, or window hidden); ask the user")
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
	scale = float64(cfg.Width) / float64(w.Rect.Width) // exact, after grim rounding
	p.last = &Shot{WinID: w.ID, Rect: w.Rect, Scale: scale}
	return Reply{Result: map[string]any{"window": brief(w), "image": map[string]any{"width": cfg.Width, "height": cfg.Height}},
		PNG: res.Stdout}, nil
}

// after waits for the UI to settle and returns a fresh view, or reports that focus left the attached app.
func (p *Pilot) after(ctx context.Context, result map[string]any) (Reply, error) {
	select {
	case <-ctx.Done():
		return Reply{}, ctx.Err()
	case <-time.After(p.Settle):
	}
	_, w, _, err := p.scope(ctx)
	if err != nil {
		return Reply{}, err
	}
	if !w.Focused {
		result["note"] = "focus left the attached app; call focus_target before the next action"
		result["window"] = brief(w)
		return Reply{Result: result}, nil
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
		if err := notPaused(); err != nil {
			return Reply{}, err
		}
		_, w, _, err := p.scope(ctx)
		if err != nil {
			return Reply{}, err
		}
		return p.capture(ctx, w)
	})
}

// FocusTarget brings the attached window to the front.
func (p *Pilot) FocusTarget(ctx context.Context) (Reply, error) {
	return p.do(ctx, "focus_target", nil, func(ctx context.Context) (Reply, error) {
		if err := notPaused(); err != nil {
			return Reply{}, err
		}
		t, _, _, err := p.scope(ctx)
		if err != nil {
			return Reply{}, err
		}
		if err := p.Sway.Focus(ctx, t.ID); err != nil {
			return Reply{}, err
		}
		return p.after(ctx, map[string]any{"focused": true})
	})
}

// Click clicks at (x, y) in pixels of the latest screenshot.
func (p *Pilot) Click(ctx context.Context, x, y float64, button string, count int) (Reply, error) {
	args := map[string]any{"x": x, "y": y, "button": button, "count": count}
	return p.do(ctx, "click", args, func(ctx context.Context) (Reply, error) {
		if err := notPaused(); err != nil {
			return Reply{}, err
		}
		if _, ok := sway.Button[button]; !ok || count < 1 || count > 3 {
			return Reply{}, fail(EBadArgument, "button must be left|right|middle and count 1..3")
		}
		t, w, ws, err := p.scope(ctx)
		if err != nil {
			return Reply{}, err
		}
		if err := requireFocus(w); err != nil {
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
		if err := p.Sway.Click(ctx, seat, lx, ly, button, count); err != nil {
			return Reply{}, err
		}
		return p.after(ctx, map[string]any{"clicked": []float64{x, y}})
	})
}

func (p *Pilot) keyboard(ctx context.Context, argv func(sway.Window) ([]string, error), loginGuard bool, notSecret bool, result map[string]any) (Reply, error) {
	if err := notPaused(); err != nil {
		return Reply{}, err
	}
	_, w, _, err := p.scope(ctx)
	if err != nil {
		return Reply{}, err
	}
	if err := requireFocus(w); err != nil {
		return Reply{}, err
	}
	if loginGuard && !notSecret && LoginRE.MatchString(w.Title) {
		return Reply{}, fail(EHandover, "the window looks like a login or secret screen (%q); call handover. Only "+
			"for visible, non-secret fields such as a username, retry with not_secret=true", w.Title)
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

// Type types text into the focused window of the attached app.
func (p *Pilot) Type(ctx context.Context, text string, notSecret bool) (Reply, error) {
	args := map[string]any{"text": actlog.Mask(text), "not_secret": notSecret}
	return p.do(ctx, "type", args, func(ctx context.Context) (Reply, error) {
		return p.keyboard(ctx, func(w sway.Window) ([]string, error) { return keys.TextArgv(text, w.XWayland()) },
			true, notSecret, map[string]any{"typed_chars": len([]rune(text))})
	})
}

// Key presses a key chord in the focused window of the attached app.
func (p *Pilot) Key(ctx context.Context, chord string) (Reply, error) {
	return p.do(ctx, "key", map[string]any{"chord": chord}, func(ctx context.Context) (Reply, error) {
		return p.keyboard(ctx, func(w sway.Window) ([]string, error) {
			c, err := keys.Parse(chord)
			if err != nil {
				return nil, err
			}
			return keys.ChordArgv(c, w.XWayland()), nil
		}, PasteRE.MatchString(strings.ReplaceAll(chord, " ", "")), false, map[string]any{"key": chord})
	})
}

// Handover pauses and waits for the user to finish a step themselves.
func (p *Pilot) Handover(ctx context.Context, reason string) (Reply, error) {
	return p.do(ctx, "handover", map[string]any{"reason": reason}, func(ctx context.Context) (Reply, error) {
		if _, already := state.Paused(); !already {
			if err := state.Pause("handover: " + reason); err != nil {
				return Reply{}, err
			}
		}
		if p.StartNag != nil {
			if err := p.StartNag("screen-pilot paused: " + reason + ". Do it yourself, then run: screen-pilot resume"); err != nil {
				slog.Warn("handover bar", "err", err)
			}
		}
		deadline := time.Now().Add(p.HandoverTimeout)
		for {
			if _, paused := state.Paused(); !paused {
				break
			}
			if time.Now().After(deadline) {
				return Reply{Result: map[string]any{"status": "still_paused"}}, nil
			}
			select {
			case <-ctx.Done():
				return Reply{}, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		rep, err := p.after(ctx, map[string]any{"status": "resumed"})
		var pe *Error
		if errors.As(err, &pe) && (pe.Code == ENoTarget || pe.Code == ETargetGone) {
			return Reply{Result: map[string]any{"status": "resumed", "note": pe.Msg}}, nil
		}
		return rep, err
	})
}
