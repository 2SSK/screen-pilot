// Package server exposes the pilot as MCP tools over stdio.
package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/2SSK/screen-pilot/internal/pilot"
)

// Instructions are sent to the client once.
const Instructions = `You operate ONE window on the user's sway desktop that the user attached with ` +
	"`screen-pilot attach`" + ` (plus its own dialogs). You see only that window.
Loop: screenshot -> decide -> one action -> read the returned screenshot. Coordinates are pixels of the latest
screenshot. The user shares this mouse and keyboard: keep actions few and purposeful.
Never type passwords, tokens or payment data: call handover. On E_NO_TARGET or E_TARGET_GONE ask the user to run
` + "`screen-pilot attach`" + `. On E_PAUSED stop and tell the user; do not retry in a loop.`

func reply(r pilot.Reply, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		var pe *pilot.Error
		if errors.As(err, &pe) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: pe.Error()}}}, nil, nil
		}
		return nil, nil, err
	}
	text, jerr := json.Marshal(r.Result)
	if jerr != nil {
		return nil, nil, jerr
	}
	content := []mcp.Content{&mcp.TextContent{Text: string(text)}}
	if r.PNG != nil {
		content = append(content, &mcp.ImageContent{Data: r.PNG, MIMEType: "image/png"})
	}
	return &mcp.CallToolResult{Content: content}, nil, nil
}

type none struct{}

// ClickIn is the click tool input.
type ClickIn struct {
	X      float64 `json:"x" jsonschema:"x in pixels of the latest screenshot"`
	Y      float64 `json:"y" jsonschema:"y in pixels of the latest screenshot"`
	Button string  `json:"button,omitempty" jsonschema:"left (default), right or middle"`
	Count  int     `json:"count,omitempty" jsonschema:"1 (default), 2 for double click, 3 for triple"`
}

// TypeIn is the type tool input.
type TypeIn struct {
	Text      string `json:"text" jsonschema:"text to type, max 2000 characters; use key for Enter"`
	NotSecret bool   `json:"not_secret,omitempty" jsonschema:"set only for visible non-secret fields (e.g. a username) on a login screen; logged"`
}

// KeyIn is the key tool input.
type KeyIn struct {
	Chord string `json:"chord" jsonschema:"key or chord, e.g. enter, tab, ctrl+s, alt+f4, ctrl+shift+t"`
}

// HandoverIn is the handover tool input.
type HandoverIn struct {
	Reason string `json:"reason" jsonschema:"what the user must do, e.g. 'log in to the bank'"`
}

// New builds the MCP server.
func New(p *pilot.Pilot, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "screen-pilot", Version: version},
		&mcp.ServerOptions{Instructions: Instructions})

	mcp.AddTool(s, &mcp.Tool{Name: "screenshot",
		Description: "Capture the attached window (or its focused dialog). Returns the image, its size and the window."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return reply(p.Screenshot(ctx))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "focus_target",
		Description: "Bring the attached window to the front and give it keyboard focus. Returns a screenshot."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return reply(p.FocusTarget(ctx))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "click",
		Description: "Click at (x, y) in pixels of the LATEST screenshot. Needs the attached app focused. Returns a new screenshot."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ClickIn) (*mcp.CallToolResult, any, error) {
			if in.Button == "" {
				in.Button = "left"
			}
			if in.Count == 0 {
				in.Count = 1
			}
			return reply(p.Click(ctx, in.X, in.Y, in.Button, in.Count))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "type",
		Description: "Type text into the attached app's focused field. Refused on login/password/payment screens: call handover."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in TypeIn) (*mcp.CallToolResult, any, error) {
			return reply(p.Type(ctx, in.Text, in.NotSecret))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "key",
		Description: "Press a key or chord in the attached app. Returns a screenshot."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in KeyIn) (*mcp.CallToolResult, any, error) {
			return reply(p.Key(ctx, in.Chord))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "handover",
		Description: "Pause and ask the user to do a step themselves (logins, passwords, 2FA, payments, CAPTCHAs, anything " +
			"risky). Waits until the user runs `screen-pilot resume` (up to 10 min). Returns resumed or still_paused."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in HandoverIn) (*mcp.CallToolResult, any, error) {
			return reply(p.Handover(ctx, in.Reason))
		})
	return s
}
