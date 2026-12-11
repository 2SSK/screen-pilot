package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/2SSK/screen-pilot/internal/record"
)

const recordUsage = "usage: screen-pilot record [--speed N] [--bg IMAGE] OUT.gif|OUT.mp4"

// recordWindow films the attached window as a styled GIF or MP4 until Ctrl+C, `detach`, or the window closing or
// leaving the screen. It is the same recording the agent's record_start/record_stop make, to a path you choose.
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
	out, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("output path: %w", err)
	}
	p, err := newPilot(ctx)
	if err != nil {
		return err
	}
	rep, err := p.RecordStart(ctx, record.Options{Out: out, Speed: *speed, BG: *bg})
	if err != nil {
		return err
	}
	w, _ := rep.Result["window"].(map[string]any)
	fmt.Fprintf(os.Stderr, "recording %v (at most %s); stop with Ctrl+C or `screen-pilot detach`\n", w["app"], record.MaxDuration)
	select {
	case <-ctx.Done():
	case <-p.RecordDone():
	}
	rep, err = p.RecordStop(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %v (%v s, stopped: %v)\n", rep.Result["file"], rep.Result["seconds"], rep.Result["stopped"])
	return nil
}
