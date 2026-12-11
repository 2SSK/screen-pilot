package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/2SSK/screen-pilot/internal/record"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/sandbox"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

const recordUsage = "usage: screen-pilot record [--speed N] [--bg IMAGE] OUT.gif|OUT.mp4"

// recordWindow films the attached window as a styled GIF or MP4 until Ctrl+C, `detach`, or the window closes.
func recordWindow(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	speed := fs.Float64("speed", 1, "playback speed, e.g. 2 for twice as fast")
	bg := fs.String("bg", "", "background image, e.g. your wallpaper (default: a blue to pink gradient)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(recordUsage)
	}
	opts := record.Options{Out: fs.Arg(0), Speed: *speed, BG: *bg}
	if _, err := record.ComposeArgv("", opts, 2, 2, 1, time.Second); err != nil { // check the options before filming
		return err
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return errors.New("record needs ffmpeg (Arch: sudo pacman -S ffmpeg)")
	}
	t, ok, err := state.LoadTarget()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("no window attached: run `screen-pilot launch`, `attach` or `sandbox` first")
	}
	sc, r, err := client(ctx)
	if err != nil && t.Sandbox == nil {
		return err
	}
	var grimR run.Runner = r
	if t.Sandbox != nil {
		sc, grimR = sandbox.Tools(*t.Sandbox)
	}
	w, err := liveWindow(ctx, sc, t)
	if err != nil {
		return err
	}
	if t.Sandbox == nil && !w.Visible {
		return fmt.Errorf("%s is not on screen: switch to its workspace first (only what is shown can be recorded)", w.App)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return fmt.Errorf("find cache dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(cache, "screen-pilot"), 0o700); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}
	dir, err := os.MkdirTemp(filepath.Join(cache, "screen-pilot"), "rec-")
	if err != nil {
		return fmt.Errorf("create frame dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	var checked time.Time
	stop := func() bool { // at most once a second: still attached to the same, living window?
		if time.Since(checked) < time.Second {
			return false
		}
		checked = time.Now()
		now, ok, err := state.LoadTarget()
		if err != nil || !ok || now.ID != t.ID || now.PID != t.PID {
			fmt.Fprintln(os.Stderr, "detached: stopping")
			return true
		}
		if _, err := liveWindow(ctx, sc, t); err != nil {
			fmt.Fprintln(os.Stderr, "window closed: stopping")
			return true
		}
		return false
	}
	g := record.Grabber{R: grimR, Dir: dir, FPS: record.FPS, Max: record.MaxDuration, Stop: stop,
		Geom: fmt.Sprintf("%d,%d %dx%d", w.Rect.X, w.Rect.Y, w.Rect.Width, w.Rect.Height)}
	fmt.Fprintf(os.Stderr, "recording %s (%dx%d, at most %s); stop with Ctrl+C or `screen-pilot detach`\n",
		w.App, w.Rect.Width, w.Rect.Height, record.MaxDuration)
	if err := record.Record(ctx, g, opts, run.Exec{Env: run.HostEnv()}); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "wrote", opts.Out)
	return nil
}

// liveWindow returns the attached window if it still exists with the same process.
func liveWindow(ctx context.Context, sc sway.Client, t state.Target) (sway.Window, error) {
	ws, err := sc.Windows(ctx)
	if err != nil {
		return sway.Window{}, err
	}
	w, ok := sway.ByID(ws, t.ID)
	if !ok || w.PID != t.PID {
		return sway.Window{}, fmt.Errorf("the attached window (%s) is gone", t.App)
	}
	return w, nil
}
