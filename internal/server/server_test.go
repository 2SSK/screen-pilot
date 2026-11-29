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
	lg, err := actlog.Open(filepath.Join(t.TempDir(), "log"), 20, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	p := &pilot.Pilot{Sway: sway.Client{R: noop{}, Sock: "/x"}, R: noop{}, Log: lg, MaxEdge: 1280}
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
	if want := []string{"click", "focus_target", "handover", "key", "screenshot", "type"}; !slices.Equal(names, want) {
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
}
