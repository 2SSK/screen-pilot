// Package sway reads windows and drives the seat cursor through swaymsg. Commands are built from integers only.
package sway

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/2SSK/screen-pilot/internal/run"
)

const timeout = 3 * time.Second

// Rect is a box in sway layout coordinates (logical pixels).
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Contains reports whether the point lies inside the rect.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.Width && y < r.Y+r.Height
}

// Window is an application window from the tree.
type Window struct {
	ID       int64  `json:"id"`
	App      string `json:"app"`
	Title    string `json:"title"`
	Shell    string `json:"kind"`
	PID      int    `json:"pid"`
	Rect     Rect   `json:"rect"`
	Focused  bool   `json:"focused"`
	Visible  bool   `json:"visible"`
	Floating bool   `json:"floating"`
}

// X11 reports whether the window is an X11 client: under Xwayland, or in a screen-pilot sandbox X display.
func (w Window) X11() bool { return w.Shell == "xwayland" || w.Shell == "sandbox" }

type node struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	AppID    string `json:"app_id"`
	Shell    string `json:"shell"`
	PID      int    `json:"pid"`
	Rect     Rect   `json:"rect"`
	Focused  bool   `json:"focused"`
	Visible  bool   `json:"visible"`
	WinProps struct {
		Class string `json:"class"`
	} `json:"window_properties"`
	Nodes         []node `json:"nodes"`
	FloatingNodes []node `json:"floating_nodes"`
}

// ParseTree flattens a get_tree reply into application windows.
func ParseTree(data []byte) ([]Window, error) {
	var root node
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse tree: %w", err)
	}
	var out []Window
	var walk func(n node, floating bool)
	walk = func(n node, floating bool) {
		if (n.Type == "con" || n.Type == "floating_con") && n.Shell != "" {
			app := n.AppID
			if app == "" {
				app = n.WinProps.Class
			}
			out = append(out, Window{n.ID, app, n.Name, n.Shell, n.PID, n.Rect, n.Focused, n.Visible, floating})
		}
		for _, c := range n.Nodes {
			walk(c, floating)
		}
		for _, c := range n.FloatingNodes {
			walk(c, true)
		}
	}
	walk(root, false)
	return out, nil
}

// Client talks to one sway instance.
type Client struct {
	R    run.Runner
	Sock string // explicit IPC socket; never empty
}

func (c Client) msg(ctx context.Context, args ...string) ([]byte, error) {
	argv := append([]string{"swaymsg", "-s", c.Sock, "-r"}, args...)
	res, err := c.R.Run(ctx, argv, timeout)
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, fmt.Errorf("swaymsg %s: %s", strings.Join(args, " "), strings.TrimSpace(string(res.Stdout)+string(res.Stderr)))
	}
	return res.Stdout, nil
}

// Windows lists application windows.
func (c Client) Windows(ctx context.Context) ([]Window, error) {
	data, err := c.msg(ctx, "-t", "get_tree")
	if err != nil {
		return nil, err
	}
	return ParseTree(data)
}

// Focused returns the focused application window, if any.
func Focused(ws []Window) (Window, bool) {
	for _, w := range ws {
		if w.Focused {
			return w, true
		}
	}
	return Window{}, false
}

// ByID finds a window by container id.
func ByID(ws []Window, id int64) (Window, bool) {
	for _, w := range ws {
		if w.ID == id {
			return w, true
		}
	}
	return Window{}, false
}

// Match finds windows by name, ignoring case: those whose app name contains q, else those whose title does.
func Match(ws []Window, q string) []Window {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	var byApp, byTitle []Window
	for _, w := range ws {
		switch {
		case strings.Contains(strings.ToLower(w.App), q):
			byApp = append(byApp, w)
		case strings.Contains(strings.ToLower(w.Title), q):
			byTitle = append(byTitle, w)
		}
	}
	if len(byApp) > 0 {
		return byApp
	}
	return byTitle
}

// NewWindow picks the window that appeared since before: the one owned by pid if any (pid > 0), else a
// focused new window, else any new window. Single-instance apps (e.g. a browser already running) open
// their window from another process, hence the fallbacks.
func NewWindow(before, after []Window, pid int) (Window, bool) {
	var fresh []Window
	for _, w := range after {
		if _, old := ByID(before, w.ID); !old {
			fresh = append(fresh, w)
		}
	}
	for _, w := range fresh {
		if pid > 0 && w.PID == pid {
			return w, true
		}
	}
	if f, ok := Focused(fresh); ok {
		return f, true
	}
	if len(fresh) > 0 {
		return fresh[0], true
	}
	return Window{}, false
}

// Focus gives keyboard focus to a container.
func (c Client) Focus(ctx context.Context, id int64) error {
	_, err := c.msg(ctx, fmt.Sprintf("[con_id=%d] focus", id))
	return err
}

// Seat returns the first seat name.
func (c Client) Seat(ctx context.Context) (string, error) {
	data, err := c.msg(ctx, "-t", "get_seats")
	if err != nil {
		return "", err
	}
	var seats []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &seats); err != nil || len(seats) == 0 {
		return "", fmt.Errorf("no seat: %v", err)
	}
	return seats[0].Name, nil
}

// MaxScale is the largest output scale (image pixels per logical pixel for grim).
func (c Client) MaxScale(ctx context.Context) (float64, error) {
	data, err := c.msg(ctx, "-t", "get_outputs")
	if err != nil {
		return 0, err
	}
	var outs []struct {
		Active bool    `json:"active"`
		Scale  float64 `json:"scale"`
	}
	if err := json.Unmarshal(data, &outs); err != nil {
		return 0, fmt.Errorf("parse outputs: %w", err)
	}
	best := 1.0
	for _, o := range outs {
		if o.Active && o.Scale > best {
			best = o.Scale
		}
	}
	return best, nil
}

// Button names accepted by the seat cursor command.
var Button = map[string]string{"left": "button1", "middle": "button2", "right": "button3"}

// Click moves the seat cursor to (x, y) and clicks count times, holding the button down for hold each time.
func (c Client) Click(ctx context.Context, seat string, x, y int, button string, count int, hold time.Duration) error {
	b, ok := Button[button]
	if !ok {
		return fmt.Errorf("unknown button %q", button)
	}
	if _, err := c.msg(ctx, "seat", seat, "cursor", "set", strconv.Itoa(x), strconv.Itoa(y)); err != nil {
		return err
	}
	time.Sleep(30 * time.Millisecond)
	for i := range count {
		if _, err := c.msg(ctx, "seat", seat, "cursor", "press", b); err != nil {
			return err
		}
		time.Sleep(hold) // games poll once per frame and miss a press released within it
		// always release after a press, even if ctx was cancelled meanwhile
		if _, err := c.msg(context.WithoutCancel(ctx), "seat", seat, "cursor", "release", b); err != nil {
			return err
		}
		if i+1 < count {
			time.Sleep(60 * time.Millisecond)
		}
	}
	return nil
}
