// Command screen-pilot lets an AI agent operate one user-attached window on a sway desktop.
//
// Human commands: attach, detach, status, pause, resume, log. Agent client command: serve (MCP over stdio).
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/2SSK/screen-pilot/internal/actlog"
	"github.com/2SSK/screen-pilot/internal/pilot"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/server"
	"github.com/2SSK/screen-pilot/internal/state"
	"github.com/2SSK/screen-pilot/internal/sway"
)

var version = "dev"

const usage = `screen-pilot: let an AI agent operate one window you choose on your sway desktop.

  screen-pilot launch -- CMD...  start an app and attach to its new window
  screen-pilot attach [--id N]   pick the window the agent may use (click it), or give a container id
  screen-pilot detach            forget the attached window (agent actions stop)
  screen-pilot status            show attached window, pause state, missing dependencies
  screen-pilot pause [reason]    block all agent actions (bind it to a key in your sway config)
  screen-pilot resume            allow agent actions again
  screen-pilot log [-n N]        show the latest session's actions
  screen-pilot serve             MCP server on stdio (started by the agent client)
`

var deps = []string{"swaymsg", "grim", "slurp", "wtype", "xdotool", "swaynag"}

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
	case "attach":
		return attach(ctx, args)
	case "launch":
		return launch(ctx, args)
	case "detach":
		return state.ClearTarget()
	case "status":
		return status(ctx)
	case "pause":
		reason := strings.Join(args, " ")
		if reason == "" {
			reason = "paused by the user"
		}
		return state.Pause(reason)
	case "resume":
		return resume()
	case "log":
		return showLog(args)
	case "serve":
		return serve(ctx)
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func socket(ctx context.Context, r run.Runner) (string, error) {
	if s := os.Getenv("SWAYSOCK"); s != "" {
		return s, nil
	}
	res, err := r.Run(ctx, []string{"sway", "--get-socketpath"}, 2*time.Second)
	if err != nil || res.Code != 0 {
		return "", errors.New("cannot find the sway socket: run inside a sway session")
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

func client(ctx context.Context) (sway.Client, run.Exec, error) {
	r := run.Exec{Env: run.HostEnv()}
	sock, err := socket(ctx, r)
	return sway.Client{R: r, Sock: sock}, r, err
}

func attach(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	id := fs.Int64("id", 0, "container id (see `swaymsg -t get_tree`)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sc, _, err := client(ctx)
	if err != nil {
		return err
	}
	ws, err := sc.Windows(ctx)
	if err != nil {
		return err
	}
	if *id == 0 {
		if *id, err = pick(ctx, ws); err != nil {
			return err
		}
	}
	w, ok := sway.ByID(ws, *id)
	if !ok {
		return fmt.Errorf("no window with id %d", *id)
	}
	if err := state.SaveTarget(state.Target{ID: w.ID, PID: w.PID, App: w.App, Title: w.Title}); err != nil {
		return err
	}
	fmt.Printf("attached: %s — %q (id %d). The agent can now see and use this app's windows.\n", w.App, w.Title, w.ID)
	return nil
}

// launch starts an app as the user would (their full environment, own session) and attaches its new window.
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
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		after, err := sc.Windows(ctx)
		if err != nil {
			return err
		}
		if w, ok := sway.NewWindow(before, after, pid); ok {
			if err := state.SaveTarget(state.Target{ID: w.ID, PID: w.PID, App: w.App, Title: w.Title}); err != nil {
				return err
			}
			fmt.Printf("launched and attached: %s — %q (id %d)\n", w.App, w.Title, w.ID)
			return nil
		}
	}
	return fmt.Errorf("%s started (pid %d) but no new window appeared within 15 s; use `screen-pilot attach`", args[0], pid)
}

// pick lets the user click a visible window with slurp; the box label is the container id.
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

func status(ctx context.Context) error {
	t, attached, err := state.LoadTarget()
	if err != nil {
		return err
	}
	reason, paused := state.Paused()
	info := map[string]any{"attached": attached, "paused": paused}
	if paused {
		info["pause_reason"] = reason
	}
	if attached {
		info["target"] = t
		if sc, _, err := client(ctx); err == nil {
			if ws, err := sc.Windows(ctx); err == nil {
				w, ok := sway.ByID(ws, t.ID)
				info["target_alive"] = ok && w.PID == t.PID
			}
		}
	}
	var missing []string
	for _, d := range deps {
		if _, err := exec.LookPath(d); err != nil {
			missing = append(missing, d)
		}
	}
	info["missing_dependencies"] = missing
	if dir, ok := actlog.Latest(logRoot()); ok {
		info["log"] = dir
	}
	out, _ := json.MarshalIndent(info, "", "  ")
	fmt.Println(string(out))
	return nil
}

func resume() error {
	was, err := state.Resume()
	if err != nil {
		return err
	}
	if f, err := state.NagPIDFile(); err == nil {
		if data, err := os.ReadFile(f); err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
			comm, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
			if pid > 0 && strings.TrimSpace(string(comm)) == "swaynag" {
				_ = syscall.Kill(pid, syscall.SIGTERM)
			}
			_ = os.Remove(f)
		}
	}
	if was {
		fmt.Println("resumed")
	} else {
		fmt.Println("was not paused")
	}
	return nil
}

func logRoot() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(base, "screen-pilot", "sessions")
}

func showLog(args []string) error {
	fs := flag.NewFlagSet("log", flag.ContinueOnError)
	n := fs.Int("n", 50, "number of records")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, ok := actlog.Latest(logRoot())
	if !ok {
		return errors.New("no sessions yet")
	}
	f, err := os.Open(filepath.Join(dir, "actions.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	fmt.Println("#", dir)
	for _, l := range lines[max(0, len(lines)-*n):] {
		var r actlog.Record
		if json.Unmarshal([]byte(l), &r) != nil {
			continue
		}
		detail := r.Error
		if detail == "" {
			b, _ := json.Marshal(r.Args)
			detail = string(b)
		}
		fmt.Printf("%4d %-13s %-8s %s\n", r.Seq, r.Tool, r.Outcome, detail)
	}
	return sc.Err()
}

func startNag(msg string) error {
	cmd := exec.Command("swaynag", "-t", "warning", "-m", msg)
	cmd.Env = run.HostEnv()
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	f, err := state.NagPIDFile()
	if err != nil {
		return err
	}
	return os.WriteFile(f, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
}

func serve(ctx context.Context) error {
	sc, r, err := client(ctx)
	if err != nil {
		return err
	}
	lg, logErr := actlog.Open(logRoot(), 20, 1<<30)
	p := &pilot.Pilot{Sway: sc, R: r, Log: lg, LogErr: logErr, MaxEdge: 1280, Settle: 300 * time.Millisecond,
		HandoverTimeout: 10 * time.Minute, StartNag: startNag}
	return server.New(p, version).Run(ctx, &mcp.StdioTransport{})
}
