package server

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/2SSK/screen-pilot/internal/actlog"
	"github.com/2SSK/screen-pilot/internal/pilot"
	"github.com/2SSK/screen-pilot/internal/run"
	"github.com/2SSK/screen-pilot/internal/sway"
)

type noop struct{}

func (noop) Run(context.Context, []string, time.Duration) (run.Result, error) {
	return run.Result{Stdout: []byte(`{"type":"root"}`)}, nil
}

func TestToolsOverMCP(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	lg, err := actlog.Open(filepath.Join(t.TempDir(), "actions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p := &pilot.Pilot{Sway: sway.Client{R: noop{}, Sock: "/x"}, R: noop{}, Log: lg, MaxEdge: 1280, RecordDir: t.TempDir()}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := New(p, "test").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	slices.Sort(names)
	if want := []string{"batch", "click", "key", "record_start", "record_stop", "screenshot", "status", "type"}; !slices.Equal(names, want) {
		t.Fatalf("tools = %v", names)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "screenshot", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || !strings.HasPrefix(text, "E_NO_TARGET") {
		t.Fatalf("want E_NO_TARGET tool error, got %v %q", res.IsError, text)
	}
	for _, call := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"record_start", map[string]any{"file": "demo.gif", "speed": 2}, "E_NO_TARGET"},
		{"record_start", map[string]any{"file": "../x.gif"}, "E_BAD_ARGUMENT"},
		{"record_stop", map[string]any{}, "E_BAD_ARGUMENT"},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: call.name, Arguments: call.args})
		if err != nil {
			t.Fatal(err)
		}
		if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || !strings.HasPrefix(text, call.want) {
			t.Errorf("%s %v: want %s, got %q", call.name, call.args, call.want, text)
		}
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "status", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; res.IsError || !strings.Contains(text, `"attached":false`) {
		t.Fatalf("status = %v %q", res.IsError, text)
	}
}
