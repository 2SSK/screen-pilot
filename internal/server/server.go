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
Every action focuses that app first. Loop: screenshot -> decide -> act -> read the returned screenshot.
Use batch to run several keys/clicks/waits in one call when you know the next moves (games, menus you know).
Coordinates are pixels of the latest screenshot. The user shares this mouse and keyboard: keep actions few.
Never type or paste passwords, tokens or payment data: ask the user in chat to do that step, then continue.
On E_NO_TARGET or E_TARGET_GONE ask the user to run ` + "`screen-pilot attach`" + ` (they may have detached on purpose).
To film what you do (a demo), call record_start before the steps and record_stop after: you get a GIF or MP4 of the
attached window only, saved in ~/Videos/screen-pilot. status says what is attached and whether a recording runs.`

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
	if r.Image != nil {
		content = append(content, &mcp.ImageContent{Data: r.Image, MIMEType: pilot.ImageMIME})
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
	HoldMS int     `json:"hold_ms,omitempty" jsonschema:"hold the button down this many ms (0..5000); 0 = a 60 ms tap"`
}

// TypeIn is the type tool input.
type TypeIn struct {
	Text      string `json:"text" jsonschema:"text to type, max 2000 characters; use key for Enter"`
	NotSecret bool   `json:"not_secret,omitempty" jsonschema:"set only for visible non-secret fields (e.g. a username) on a login screen; logged"`
}

// KeyIn is the key tool input.
type KeyIn struct {
	Chord  string `json:"chord" jsonschema:"key or chord, e.g. enter, tab, pagedown, ctrl+s, alt+f4, ctrl+shift+t; w+d holds several keys together"`
	HoldMS int    `json:"hold_ms,omitempty" jsonschema:"hold the keys down this many ms (0..5000), e.g. to walk in a game; 0 = a 60 ms tap"`
}

// BatchIn is the batch tool input.
type BatchIn struct {
	Steps []pilot.Step `json:"steps" jsonschema:"1..30 steps run in order; each has exactly one of key, click or wait_ms"`
}

// RecordStartIn is the record_start tool input.
type RecordStartIn struct {
	File  string  `json:"file,omitempty" jsonschema:"file name ending in .gif or .mp4, e.g. demo.gif; saved in ~/Videos/screen-pilot, never overwrites; default: a timestamped .gif"`
	Speed float64 `json:"speed,omitempty" jsonschema:"playback speed, e.g. 2 plays twice as fast; default 1"`
}

// New builds the MCP server.
func New(p *pilot.Pilot, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "screen-pilot", Version: version},
		&mcp.ServerOptions{Instructions: Instructions})

	mcp.AddTool(s, &mcp.Tool{Name: "screenshot",
		Description: "Focus the attached app and capture its window (or its open dialog). Returns the image, its size and the window."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return reply(p.Screenshot(ctx))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "click",
		Description: "Click at (x, y) in pixels of the LATEST screenshot of the attached app; hold_ms holds the button. Returns a new screenshot."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ClickIn) (*mcp.CallToolResult, any, error) {
			if in.Button == "" {
				in.Button = "left"
			}
			if in.Count == 0 {
				in.Count = 1
			}
			return reply(p.Click(ctx, in.X, in.Y, in.Button, in.Count, in.HoldMS))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "type",
		Description: "Type text into the attached app's focused field. Refused on login/password/payment screens: ask the user instead."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in TypeIn) (*mcp.CallToolResult, any, error) {
			return reply(p.Type(ctx, in.Text, in.NotSecret))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "key",
		Description: "Press a key or chord in the attached app; hold_ms holds it (walking in games), w+d holds several keys at once. Paste chords are refused on login screens. Returns a screenshot."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in KeyIn) (*mcp.CallToolResult, any, error) {
			return reply(p.Key(ctx, in.Chord, in.HoldMS))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "batch",
		Description: "Run several key presses, clicks and waits back to back in the attached app, then return ONE screenshot. " +
			"All steps are checked first; it stops at the first failing step. Clicks use the latest screenshot's pixels. " +
			"Holds and waits may add up to 30 s. Use it for known sequences, e.g. walking a route or using a tool repeatedly."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in BatchIn) (*mcp.CallToolResult, any, error) {
			return reply(p.Batch(ctx, in.Steps))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "record_start",
		Description: "Start filming the attached window (only it) in the background; returns at once. Do your steps, then " +
			"call record_stop for the file: a GIF or MP4 with rounded corners and a shadow on a background. It also stops " +
			"if the user detaches, the window closes or leaves the screen, or after 5 minutes."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in RecordStartIn) (*mcp.CallToolResult, any, error) {
			return reply(p.RecordStartAs(ctx, in.File, in.Speed))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "record_stop",
		Description: "Stop the recording and write the file; returns its path, size, length and why it stopped. " +
			"Also collects a recording that already stopped by itself."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return reply(p.RecordStop(ctx))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "status",
		Description: "What is attached (app, title, size, sandbox or desktop), whether it is still open, and any recording in progress. Changes nothing."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return reply(p.Status(ctx))
		})
	return s
}
