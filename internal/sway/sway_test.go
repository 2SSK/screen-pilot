package sway

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/2SSK/screen-pilot/internal/run"
)

func TestParseTree(t *testing.T) {
	data := []byte(`{"type":"root","nodes":[{"type":"workspace","nodes":[
	 {"type":"con","id":5,"shell":"xwayland","name":"tk","pid":11,"window_properties":{"class":"Tk"},
	  "rect":{"x":0,"y":26,"width":1280,"height":774},"focused":false,"visible":true,"nodes":[]},
	 {"type":"con","id":6,"name":"split container","nodes":[
	  {"type":"con","id":7,"shell":"xdg_shell","app_id":"gtk","name":"gtk","pid":12,
	   "rect":{"x":0,"y":0,"width":10,"height":10},"focused":true,"visible":true,"nodes":[]}]}],
	 "floating_nodes":[{"type":"floating_con","id":9,"shell":"xdg_shell","app_id":"dlg","pid":12,
	   "rect":{"x":1,"y":1,"width":5,"height":5},"nodes":[]}]}]}`)
	ws, err := ParseTree(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 3 || ws[0].App != "Tk" || !ws[0].XWayland() || ws[1].ID != 7 || !ws[2].Floating || ws[1].Floating {
		t.Fatalf("windows = %+v", ws)
	}
	if f, ok := Focused(ws); !ok || f.ID != 7 {
		t.Fatalf("focused = %+v", f)
	}
	if _, err := ParseTree([]byte("nope")); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestRectContains(t *testing.T) {
	r := Rect{X: 10, Y: 10, Width: 5, Height: 5}
	for _, c := range []struct {
		x, y int
		in   bool
	}{{10, 10, true}, {14, 14, true}, {15, 10, false}, {9, 12, false}} {
		if r.Contains(c.x, c.y) != c.in {
			t.Errorf("Contains(%d,%d) != %v", c.x, c.y, c.in)
		}
	}
}

type fakeRunner struct {
	out   string
	code  int
	calls [][]string
}

func (f *fakeRunner) Run(_ context.Context, argv []string, _ time.Duration) (run.Result, error) {
	f.calls = append(f.calls, argv)
	return run.Result{Code: f.code, Stdout: []byte(f.out)}, nil
}

func TestClientCommands(t *testing.T) {
	ctx := context.Background()
	f := &fakeRunner{out: `[{"name":"seat0","active":true,"scale":2}]`}
	c := Client{R: f, Sock: "/s"}
	if s, err := c.Seat(ctx); err != nil || s != "seat0" {
		t.Fatalf("seat %q %v", s, err)
	}
	if sc, err := c.MaxScale(ctx); err != nil || sc != 2 {
		t.Fatalf("scale %v %v", sc, err)
	}
	if err := c.Focus(ctx, 42); err != nil || f.calls[len(f.calls)-1][4] != "[con_id=42] focus" {
		t.Fatalf("focus argv %v %v", f.calls, err)
	}
	start := time.Now()
	if err := c.Click(ctx, "seat0", 5, 6, "left", 2, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 100*time.Millisecond {
		t.Fatalf("two 50 ms clicks took only %v", d)
	}
	n := len(f.calls)
	if got := []string{f.calls[n-4][7], f.calls[n-3][7], f.calls[n-2][7], f.calls[n-1][7]}; !slices.Equal(got,
		[]string{"press", "release", "press", "release"}) {
		t.Fatalf("press/release order %v", f.calls[n-4:])
	}
	if err := c.Click(ctx, "seat0", 5, 6, "back", 1, 0); err == nil {
		t.Fatal("unknown button must fail")
	}
	f.code = 2
	if _, err := c.Windows(ctx); err == nil {
		t.Fatal("swaymsg failure must surface")
	}
}

func TestNewWindow(t *testing.T) {
	old := []Window{{ID: 1, PID: 10}}
	tests := []struct {
		name   string
		after  []Window
		pid    int
		wantID int64
		ok     bool
	}{
		{"by pid", []Window{{ID: 1, PID: 10}, {ID: 2, PID: 20, Focused: true}, {ID: 3, PID: 30}}, 30, 3, true},
		{"single-instance app: focused new window", []Window{{ID: 1, PID: 10}, {ID: 4, PID: 10, Focused: true}}, 99, 4, true},
		{"any new window", []Window{{ID: 1, PID: 10}, {ID: 5, PID: 50}}, 99, 5, true},
		{"nothing new", []Window{{ID: 1, PID: 10}}, 10, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, ok := NewWindow(old, tc.after, tc.pid)
			if ok != tc.ok || w.ID != tc.wantID {
				t.Fatalf("got %d %v", w.ID, ok)
			}
		})
	}
}

func TestMatch(t *testing.T) {
	ws := []Window{
		{ID: 24, App: "Stardew Valley", Title: "Stardew Valley"},
		{ID: 33, App: "kitty", Title: "stardew notes"},
		{ID: 40, App: "firefox", Title: "Docs"},
		{ID: 41, App: "firefox", Title: "Mail"},
	}
	ids := func(ws []Window) []int64 {
		var out []int64
		for _, w := range ws {
			out = append(out, w.ID)
		}
		return out
	}
	tests := []struct {
		q    string
		want []int64
	}{
		{"stardew", []int64{24}},     // an app-name match beats a title match
		{"NOTES", []int64{33}},       // falls back to titles, any case
		{"firefox", []int64{40, 41}}, // ambiguous: the caller lists them
		{"mail", []int64{41}},
		{"gimp", nil},
		{"  ", nil},
	}
	for _, tc := range tests {
		t.Run(tc.q, func(t *testing.T) {
			if got := ids(Match(ws, tc.q)); !slices.Equal(got, tc.want) {
				t.Fatalf("Match(%q) = %v, want %v", tc.q, got, tc.want)
			}
		})
	}
}
