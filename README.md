# screen-pilot

Let an AI agent (Claude Code, via MCP) operate **one window you choose** on your sway desktop. It sees only that
app, focuses it before every action, and stops the moment you run `screen-pilot detach`.

```
make install                                                    # → ~/.local/bin/screen-pilot
claude mcp add screen-pilot -- ~/.local/bin/screen-pilot serve
screen-pilot launch -- gnome-calculator                         # or: screen-pilot attach (click a window)
```

Then ask Claude, e.g. "use screen-pilot to compute 12×34". Kill switch: `screen-pilot detach`
(bind it: `bindsym $mod+Shift+p exec screen-pilot detach`). Every action is logged to
`~/.local/state/screen-pilot/actions.jsonl`.

| Agent tools | `screenshot` · `click` · `type` · `key` |
|---|---|
| **Your commands** | `launch -- CMD` · `attach [--id N]` · `detach` · `status` |
| **Needs** | sway, grim, slurp, wtype, xdotool |
| **Build** | `make build` · `make test` · `make lint` · `make test-integration` · `make cover` |

The agent shares your mouse and keyboard: don't use the machine while it acts, and log in yourself when it asks.
Design and safety rules: [DESIGN.md](DESIGN.md).
