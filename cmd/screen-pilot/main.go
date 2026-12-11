// Command screen-pilot lets an AI agent operate one window you attach on your sway desktop.
//
// You: launch, attach, detach (the kill switch), status. The agent client: serve (MCP over stdio).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/2SSK/screen-pilot/internal/actlog"
	"github.com/2SSK/screen-pilot/internal/pilot"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/sandbox"
	"github.com/2SSK/screen-pilot/internal/server"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

var version = "dev"

const usage = `screen-pilot: let an AI agent operate one window you choose on your sway desktop.

  screen-pilot launch -- CMD...  start an app and attach to its new window
  screen-pilot attach [NAME]     pick the window the agent may use: by app name or title (e.g. stardew), else click it
  screen-pilot attach --id N     attach by container id (see windows)
  screen-pilot windows           list windows on every workspace: id, app, title
  screen-pilot sandbox [--headless [--size WxH]] [--wait 90s] -- CMD...
                                 run an app in its own nested sway and attach it: the agent never moves your focus,
                                 mouse or keyboard. A normal window you can watch (it draws only while shown), or
                                 --headless: no window, keeps running off screen. Both render on the GPU
  screen-pilot view               watch the sandbox in a viewer window (watch only; close it any time, the app keeps
                                 running). Needs wayvnc and gvncviewer
  screen-pilot detach [--kill]   stop the agent: no window attached, every action refused (bind to a key);
                                 --kill also shuts a sandbox down
  screen-pilot record [--speed N] [--bg IMAGE] OUT.gif|OUT.mp4
                                 film the attached window with rounded corners and a shadow on a background, until
                                 Ctrl+C, detach or the window closes (at most 5 min). Needs ffmpeg
  screen-pilot status            attached window, log file, missing dependencies
  screen-pilot serve             MCP server on stdio (started by the agent client)
`

var deps = []string{"swaymsg", "grim", "slurp", "wtype", "xdotool", "sway", "dbus-run-session", "wayvnc", "gvncviewer", "ffmpeg"}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := dispatch(ctx, os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "screen-pilot:", err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, cmd string, args []string) error {
	switch cmd {
	case "launch":
		return launch(ctx, args)
	case "attach":
		return attach(ctx, args)
	case "windows":
		return windows(ctx)
	case "detach":
		return detach(args)
	case "sandbox":
		return startSandbox(ctx, args)
	case "view":
		return view(ctx)
	case "record":
		return recordWindow(ctx, args)
	case "status":
		return status(ctx)
	case "serve":
		return serve(ctx)
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func client(ctx context.Context) (sway.Client, run.Exec, error) {
	r := run.Exec{Env: run.HostEnv()}
	if s := os.Getenv("SWAYSOCK"); s != "" {
		return sway.Client{R: r, Sock: s}, r, nil
	}
	res, err := r.Run(ctx, []string{"sway", "--get-socketpath"}, 2*time.Second)
	if err != nil || res.Code != 0 {
		return sway.Client{}, r, errors.New("cannot find the sway socket: run inside a sway session")
	}
	return sway.Client{R: r, Sock: strings.TrimSpace(string(res.Stdout))}, r, nil
}

func save(w sway.Window, verb string) error {
	if err := state.SaveTarget(state.Target{ID: w.ID, PID: w.PID, App: w.App, Title: w.Title}); err != nil {
		return err
	}
	fmt.Printf("%s: %s — %q (id %d). The agent can now see and use this app's windows.\n", verb, w.App, w.Title, w.ID)
	return nil
}

func attach(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	id := fs.Int64("id", 0, "container id (see `screen-pilot windows`)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 && *id != 0 {
		return errors.New("give a NAME or --id, not both")
	}
	sc, _, err := client(ctx)
	if err != nil {
		return err
	}
	ws, err := sc.Windows(ctx)
	if err != nil {
		return err
	}
	switch {
	case fs.NArg() > 0:
		name := strings.Join(fs.Args(), " ")
		m := sway.Match(ws, name)
		if len(m) != 1 {
			var list bytes.Buffer
			printWindows(&list, m)
			if len(m) == 0 {
				return fmt.Errorf("no window matches %q; see `screen-pilot windows`", name)
			}
			return fmt.Errorf("%d windows match %q; be more specific or use --id:\n%s", len(m), name, list.String())
		}
		*id = m[0].ID
	case *id == 0:
		if *id, err = pick(ctx, ws); err != nil {
			return err
		}
	}
	w, ok := sway.ByID(ws, *id)
	if !ok {
		return fmt.Errorf("no window with id %d", *id)
	}
	return save(w, "attached")
}

func windows(ctx context.Context) error {
	sc, _, err := client(ctx)
	if err != nil {
		return err
	}
	ws, err := sc.Windows(ctx)
	if err != nil {
		return err
	}
	printWindows(os.Stdout, ws)
	return nil
}

func printWindows(out io.Writer, ws []sway.Window) {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tAPP\tTITLE")
	for _, w := range ws {
		_, _ = fmt.Fprintf(tw, "%d\t%s\t%s\n", w.ID, w.App, w.Title)
	}
	_ = tw.Flush()
}

// pick lets you click a visible window with slurp; the box label is the container id.
func pick(ctx context.Context, ws []sway.Window) (int64, error) {
	var boxes bytes.Buffer
	for _, w := range ws {
		if w.Visible {
			fmt.Fprintf(&boxes, "%d,%d %dx%d %d\n", w.Rect.X, w.Rect.Y, w.Rect.Width, w.Rect.Height, w.ID)
		}
	}
	fmt.Fprintln(os.Stderr, "click the window the agent may use (Esc to cancel)")
	cmd := exec.CommandContext(ctx, "slurp", "-r", "-f", "%l")
	cmd.Stdin, cmd.Env = &boxes, run.HostEnv()
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("no window picked: %w", err)
	}
	return strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
}

// launch starts an app as you would (your full environment, own session) and attaches its new window.
func launch(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return errors.New("usage: screen-pilot launch -- CMD [ARGS...]")
	}
	sc, _, err := client(ctx)
	if err != nil {
		return err
	}
	before, err := sc.Windows(ctx)
	if err != nil {
		return err
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives this command
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", args[0], err)
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		time.Sleep(200 * time.Millisecond)
		after, err := sc.Windows(ctx)
		if err != nil {
			return err
		}
		if w, ok := sway.NewWindow(before, after, pid); ok {
			return save(w, "launched and attached")
		}
	}
	return fmt.Errorf("%s started (pid %d) but no new window appeared within 15 s; use `screen-pilot attach`", args[0], pid)
}

func startSandbox(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sandbox", flag.ContinueOnError)
	headless := fs.Bool("headless", false, "no window: run off screen")
	size := fs.String("size", sandbox.DefaultSize, "headless screen size WIDTHxHEIGHT (a window takes its own size)")
	wait := fs.Duration("wait", 90*time.Second, "how long to wait for the app's window")
	if err := fs.Parse(args); err != nil {
		return err
	}
	app := fs.Args()
	if len(app) == 0 {
		return errors.New("usage: screen-pilot sandbox [--headless [--size WxH]] -- CMD [ARGS...]")
	}
	st, err := sandbox.Start(ctx, *headless, *size, app, *wait)
	if err != nil {
		return err
	}
	w := st.Window
	if err := state.SaveTarget(state.Target{ID: w.ID, PID: w.PID, App: w.App, Title: w.Title, Sandbox: &st.Sandbox}); err != nil {
		sandbox.Stop(st.Sandbox)
		return err
	}
	where := "in a window"
	if *headless {
		where = "headless"
	}
	fmt.Printf("sandbox (%s): %s — %q. The agent can now use it without touching your desktop.\n", where, w.App, w.Title)
	fmt.Println("Stop it with: screen-pilot detach --kill")
	return nil
}

// view streams the attached sandbox to a watch-only viewer window until the viewer is closed.
func view(ctx context.Context) error {
	t, ok, err := state.LoadTarget()
	if err != nil {
		return err
	}
	if !ok || t.Sandbox == nil {
		return errors.New("no sandbox attached: start one with `screen-pilot sandbox [--headless] -- CMD`")
	}
	addr, stop, err := sandbox.Stream(ctx, *t.Sandbox, t.App)
	if err != nil {
		return err
	}
	defer stop()
	_, port, _ := strings.Cut(addr, ":")
	n, _ := strconv.Atoi(port)
	viewer := exec.CommandContext(ctx, "gvncviewer", fmt.Sprintf("127.0.0.1:%d", n-5900))
	viewer.Stdout, viewer.Stderr = os.Stdout, os.Stderr
	fmt.Printf("watching %s (watch only) at %s; close the viewer window to stop\n", t.App, addr)
	if err := viewer.Run(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("gvncviewer (install gtk-vnc, or open %s in any VNC viewer): %w", addr, err)
	}
	return nil
}

func detach(args []string) error {
	fs := flag.NewFlagSet("detach", flag.ContinueOnError)
	kill := fs.Bool("kill", false, "also shut the sandbox down")
	if err := fs.Parse(args); err != nil {
		return err
	}
	t, ok, err := state.LoadTarget()
	if err != nil {
		return err
	}
	if err := state.ClearTarget(); err != nil {
		return err
	}
	if *kill && ok && t.Sandbox != nil {
		sandbox.Stop(*t.Sandbox)
	}
	return nil
}

func logPath() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(base, "screen-pilot", "actions.jsonl")
}

func status(ctx context.Context) error {
	t, attached, err := state.LoadTarget()
	if err != nil {
		return err
	}
	info := map[string]any{"attached": attached, "log": logPath()}
	switch {
	case attached && t.Sandbox != nil:
		info["target"] = t
		sc, _ := sandbox.Tools(*t.Sandbox)
		ws, err := sc.Windows(ctx)
		w, ok := sway.ByID(ws, t.ID)
		info["target_alive"] = err == nil && ok && w.PID == t.PID
	case attached:
		info["target"] = t
		if sc, _, err := client(ctx); err == nil {
			if ws, err := sc.Windows(ctx); err == nil {
				w, ok := sway.ByID(ws, t.ID)
				info["target_alive"] = ok && w.PID == t.PID
			}
		}
	}
	missing := []string{}
	for _, d := range deps {
		if _, err := exec.LookPath(d); err != nil {
			missing = append(missing, d)
		}
	}
	info["missing_dependencies"] = missing
	out, _ := json.MarshalIndent(info, "", "  ")
	fmt.Println(string(out))
	return nil
}

// newPilot is the tool logic as serve and record use it: your sway, the action log, the recording folder.
func newPilot(ctx context.Context) (*pilot.Pilot, error) {
	sc, r, err := client(ctx)
	if err != nil {
		return nil, err
	}
	lg, logErr := actlog.Open(logPath())
	return &pilot.Pilot{Sway: sc, R: r, Nested: sandbox.Tools, Log: lg, LogErr: logErr, MaxEdge: 1280,
		Settle: 300 * time.Millisecond, RecordDir: recordDir()}, nil
}

// recordDir is where agents' recordings go: ~/Videos/screen-pilot.
func recordDir() string {
	return filepath.Join(os.Getenv("HOME"), "Videos", "screen-pilot")
}

func serve(ctx context.Context) error {
	p, err := newPilot(ctx)
	if err != nil {
		return err
	}
	err = server.New(p, version).Run(ctx, &mcp.StdioTransport{})
	if p.Recording() { // the session ended mid-recording: keep what was filmed
		_, _ = p.RecordStop(context.WithoutCancel(ctx))
	}
	return err
}
