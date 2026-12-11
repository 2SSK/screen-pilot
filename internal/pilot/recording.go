package pilot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/2SSK/screen-pilot/internal/record"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

// recordCheck is how often a recording checks that it may go on: still attached, the window alive and on screen.
const recordCheck = 500 * time.Millisecond

// recording is a running (or just finished) recording of the attached window.
type recording struct {
	out     string
	started time.Time
	cancel  context.CancelFunc
	done    chan struct{} // closed once the file is written (or failed)

	mu     sync.Mutex
	reason string // why it stopped
	ended  time.Time
	err    error
}

// stop records the first reason the recording stopped.
func (r *recording) stop(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reason == "" {
		r.reason, r.ended = reason, time.Now()
	}
}

// RecordPath turns an agent's file name into a path in RecordDir. Agents name a file, never a path, and never
// overwrite one; an empty name gets a timestamped GIF.
func (p *Pilot) RecordPath(name string) (string, error) {
	if p.RecordDir == "" {
		return "", fail(EInternal, "no recording folder configured")
	}
	if name == "" {
		name = "recording-" + time.Now().Format("20060102-150405") + ".gif"
	}
	if name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return "", fail(EBadArgument, "file must be a plain name like demo.gif (it is saved in %s)", p.RecordDir)
	}
	if ext := strings.ToLower(filepath.Ext(name)); ext != ".gif" && ext != ".mp4" {
		return "", fail(EBadArgument, "file must end in .gif or .mp4")
	}
	if err := os.MkdirAll(p.RecordDir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", p.RecordDir, err)
	}
	out := filepath.Join(p.RecordDir, name)
	if _, err := os.Stat(out); err == nil {
		return "", fail(EBadArgument, "%s already exists; choose another name", out)
	}
	return out, nil
}

// window resolves the attached window without focusing it, with the client of the compositor it lives in.
func (p *Pilot) window(ctx context.Context) (state.Target, sway.Window, sway.Client, error) {
	t, ok, err := state.LoadTarget()
	if err != nil {
		return t, sway.Window{}, sway.Client{}, err
	}
	if !ok {
		return t, sway.Window{}, sway.Client{}, fail(ENoTarget, "no window attached; ask the user to run `screen-pilot attach`")
	}
	sc, _ := p.desk(t)
	ws, err := sc.Windows(ctx)
	if err != nil {
		return t, sway.Window{}, sc, err
	}
	w, ok := sway.ByID(ws, t.ID)
	if !ok || w.PID != t.PID {
		return t, sway.Window{}, sc, fail(ETargetGone, "the attached window (%s) is gone; ask the user to re-attach", t.App)
	}
	return t, w, sc, nil
}

// whyStop says why a recording of t must end now, or "" if it may go on. On your desktop the window must stay on
// screen: the recording films a fixed area, and anything else there must not end up in it.
func whyStop(ctx context.Context, t state.Target, sc sway.Client) string {
	now, ok, err := state.LoadTarget()
	if err != nil || !ok || now.ID != t.ID || now.PID != t.PID {
		return "detached"
	}
	ws, err := sc.Windows(ctx)
	if err != nil {
		return "" // a failed query is not proof of anything; check again soon
	}
	w, ok := sway.ByID(ws, t.ID)
	switch {
	case !ok || w.PID != t.PID:
		return "window closed"
	case t.Sandbox == nil && !w.Visible:
		return "window left the screen"
	}
	return ""
}

// RecordStart films the attached window in the background until RecordStop, detach, the window closing or leaving
// the screen, or record.MaxDuration. It is the CLI's: o.Out and o.BG are any paths the user chose.
func (p *Pilot) RecordStart(ctx context.Context, o record.Options) (Reply, error) {
	args := map[string]any{"file": o.Out, "speed": o.Speed}
	if o.BG != "" {
		args["bg"] = o.BG
	}
	return p.do(ctx, "record_start", args, func(ctx context.Context) (Reply, error) { return p.startRecording(ctx, o) })
}

// RecordStartAs is RecordStart for agents: they name a file (see RecordPath), pick no background, and speed 0 means 1.
func (p *Pilot) RecordStartAs(ctx context.Context, name string, speed float64) (Reply, error) {
	return p.do(ctx, "record_start", map[string]any{"file": name, "speed": speed}, func(ctx context.Context) (Reply, error) {
		out, err := p.RecordPath(name)
		if err != nil {
			return Reply{}, err
		}
		if speed == 0 {
			speed = 1
		}
		return p.startRecording(ctx, record.Options{Out: out, Speed: speed})
	})
}

func (p *Pilot) startRecording(ctx context.Context, o record.Options) (Reply, error) {
	p.recMu.Lock()
	defer p.recMu.Unlock()
	if p.rec != nil {
		return Reply{}, fail(EBadArgument, "already recording to %s; call record_stop first", p.rec.out)
	}
	if _, err := record.ComposeArgv("", o, 2, 2, 1, time.Second); err != nil {
		return Reply{}, fail(EBadArgument, "%v", err)
	}
	if _, err := p.R.Run(ctx, []string{"ffmpeg", "-version"}, 5*time.Second); err != nil {
		return Reply{}, err
	}
	t, w, sc, err := p.window(ctx)
	if err != nil {
		return Reply{}, err
	}
	if t.Sandbox == nil && !w.Visible {
		return Reply{}, fail(EBadArgument, "%s is not on screen, and only what is shown can be recorded; "+
			"ask the user to switch to it", w.App)
	}
	_, grimR := p.desk(t)
	cache, err := os.UserCacheDir()
	if err != nil {
		return Reply{}, fmt.Errorf("find cache dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(cache, "screen-pilot"), 0o700); err != nil {
		return Reply{}, fmt.Errorf("create cache dir: %w", err)
	}
	dir, err := os.MkdirTemp(filepath.Join(cache, "screen-pilot"), "rec-")
	if err != nil {
		return Reply{}, fmt.Errorf("create frame dir: %w", err)
	}
	rctx, cancel := context.WithCancel(context.Background()) // outlives this tool call
	rec := &recording{out: o.Out, started: time.Now(), cancel: cancel, done: make(chan struct{})}
	var checked time.Time
	g := record.Grabber{R: grimR, Dir: dir, FPS: record.FPS, Max: record.MaxDuration,
		Geom: fmt.Sprintf("%d,%d %dx%d", w.Rect.X, w.Rect.Y, w.Rect.Width, w.Rect.Height),
		Stop: func() bool {
			if time.Since(checked) < recordCheck {
				return false
			}
			checked = time.Now()
			if why := whyStop(rctx, t, sc); why != "" {
				rec.stop(why)
				return true
			}
			return false
		}}
	go func() {
		defer close(rec.done)
		defer func() { _ = os.RemoveAll(dir) }()
		err := record.Record(rctx, g, o, p.R)
		rec.stop(fmt.Sprintf("%s limit", record.MaxDuration))
		rec.mu.Lock()
		rec.err = err
		rec.mu.Unlock()
	}()
	p.rec = rec
	return Reply{Result: map[string]any{"file": o.Out, "window": brief(w),
		"max_seconds": int(record.MaxDuration.Seconds())}}, nil
}

// RecordStop ends the recording, waits for the file and returns it, also when the recording already ended by itself.
func (p *Pilot) RecordStop(ctx context.Context) (Reply, error) {
	return p.do(ctx, "record_stop", nil, func(context.Context) (Reply, error) {
		p.recMu.Lock()
		rec := p.rec
		p.rec = nil
		p.recMu.Unlock()
		if rec == nil {
			return Reply{}, fail(EBadArgument, "nothing is being recorded; start with record_start")
		}
		rec.stop("record_stop")
		rec.cancel()
		<-rec.done // composing the file is the slow part: seconds for a short GIF
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if rec.err != nil {
			return Reply{}, fail(EInternal, "recording failed: %v", rec.err)
		}
		res := map[string]any{"file": rec.out, "stopped": rec.reason,
			"seconds": float64(rec.ended.Sub(rec.started).Round(100*time.Millisecond)) / float64(time.Second)}
		if fi, err := os.Stat(rec.out); err == nil {
			res["bytes"] = fi.Size()
		}
		return Reply{Result: res}, nil
	})
}

// RecordDone is closed when the current recording has ended and its file is written; with no recording it is closed.
func (p *Pilot) RecordDone() <-chan struct{} {
	p.recMu.Lock()
	defer p.recMu.Unlock()
	if p.rec == nil {
		c := make(chan struct{})
		close(c)
		return c
	}
	return p.rec.done
}

// Recording reports whether a recording is running or waiting for RecordStop.
func (p *Pilot) Recording() bool {
	p.recMu.Lock()
	defer p.recMu.Unlock()
	return p.rec != nil
}

// Status says what is attached, whether it is alive, and what is being recorded. It changes nothing.
func (p *Pilot) Status(ctx context.Context) (Reply, error) {
	return p.do(ctx, "status", nil, func(ctx context.Context) (Reply, error) {
		res := map[string]any{"attached": false, "recording": nil}
		t, w, _, err := p.window(ctx)
		var pe *Error
		switch {
		case err == nil:
			res["attached"], res["alive"], res["sandbox"], res["window"] = true, true, t.Sandbox != nil, brief(w)
		case asError(err, &pe) && pe.Code == ENoTarget:
		case asError(err, &pe) && pe.Code == ETargetGone:
			res["attached"], res["alive"], res["sandbox"] = true, false, t.Sandbox != nil
			res["window"] = map[string]any{"app": t.App, "title": t.Title}
		default:
			return Reply{}, err
		}
		p.recMu.Lock()
		if p.rec != nil {
			res["recording"] = map[string]any{"file": p.rec.out,
				"seconds": float64(time.Since(p.rec.started).Round(100*time.Millisecond)) / float64(time.Second)}
		}
		p.recMu.Unlock()
		return Reply{Result: res}, nil
	})
}
