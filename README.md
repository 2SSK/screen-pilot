# screen-pilot

Let an AI agent (Claude Code, OpenCode, Codex or any MCP client) operate **one window you choose** on your sway desktop. It sees only that
app, focuses it before every action, and stops the moment you run `screen-pilot detach`.

![Claude browses a portfolio site in Firefox through screen-pilot; the right pane is the live action log (2× speed)](docs/demo.gif)

```
curl -fsSL https://raw.githubusercontent.com/2SSK/screen-pilot/main/scripts/install.sh | bash
```

That installs the latest release to `~/.local/bin` (or build from source: `make install`). Then connect your agent
(below), hand it a window, and ask, e.g. "use screen-pilot to open sskbtw.xyz and summarize it":

```
screen-pilot launch -- firefox            # start an app and attach it, or: screen-pilot attach firefox (by name), or attach (click a window)
```

Want to keep using your desktop while the agent works (long runs, games)? Give the app its own nested sway instead;
the agent then never moves your focus, mouse or keyboard, and the app still renders on your GPU:

```
screen-pilot sandbox -- ~/.local/share/Steam/steamapps/common/Stardew\ Valley/StardewValley   # a normal window you can watch
screen-pilot sandbox --headless -- CMD     # no window: keeps running when you are not looking
screen-pilot detach --kill                 # stop the agent and the sandbox
```

A sandbox window only draws while it is visible (on screen on some workspace); use `--headless` to keep the app
running while you look elsewhere.

## Connect an agent

screen-pilot is a standard MCP server over stdio: any MCP client runs `~/.local/bin/screen-pilot serve`. Start the
agent from a terminal inside your sway session so the server inherits `SWAYSOCK` and `WAYLAND_DISPLAY`.

| Agent | Setup |
|---|---|
| Claude Code | `claude mcp add screen-pilot -- ~/.local/bin/screen-pilot serve` |
| OpenCode | `opencode mcp add screen-pilot -- ~/.local/bin/screen-pilot serve` |
| Codex CLI | `codex mcp add screen-pilot -- ~/.local/bin/screen-pilot serve` |

Or by hand in the agent's config file (use the absolute path; `~` is not expanded there):

<details><summary>OpenCode — <code>~/.config/opencode/opencode.json</code></summary>

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "screen-pilot": { "type": "local", "command": ["/home/YOU/.local/bin/screen-pilot", "serve"] }
    }
  }
}
```
</details>

<details><summary>Codex CLI — <code>~/.codex/config.toml</code></summary>

```toml
[mcp_servers.screen-pilot]
command = "/home/YOU/.local/bin/screen-pilot"
args = ["serve"]
```
</details>

<details><summary>Gemini CLI, Cursor, Claude Desktop and most other clients — their <code>mcpServers</code> JSON</summary>

```json
{ "mcpServers": { "screen-pilot": { "command": "/home/YOU/.local/bin/screen-pilot", "args": ["serve"] } } }
```
</details>

## Use

The agent gets five tools: `screenshot`, `click`, `type`, `key` and `batch` (several keys/clicks/waits in one call). Each one focuses the attached window, acts, and
returns a fresh screenshot, so the agent works in a look → act → look loop on that one window only.

Kill switch: `screen-pilot detach`
(bind it: `bindsym $mod+Shift+p exec screen-pilot detach`). Every action is logged to
`~/.local/state/screen-pilot/actions.jsonl`.

| Agent tools | `screenshot` · `click` · `type` · `key` (optionally held) · `batch` · `record_start` · `record_stop` · `status` |
|---|---|
| **Your commands** | `launch -- CMD` · `sandbox [--headless] -- CMD` · `attach [NAME \| --id N]` · `windows` · `detach [--kill]` · `status` · `record [--speed N] [--bg IMAGE] OUT.gif\|OUT.mp4` |
| **Needs** | sway, grim, slurp, wtype, xdotool (`record`: ffmpeg) |
| **Build** | `make build` · `make test` · `make lint` · `make test-integration` · `make cover` · `scripts/record-demo.sh` |

The agent shares your mouse and keyboard: don't use the machine while it acts, and log in yourself when it asks.
**Record a demo:** ask the agent ("record a demo.gif while you do it": it calls `record_start` / `record_stop` and
saves to `~/Videos/screen-pilot/`), or run `screen-pilot record --speed 2 demo.gif` yourself and stop with Ctrl+C.
Either way you get the attached window only, with rounded corners and a soft shadow on a gradient (CLI: or your
wallpaper with `--bg ~/wallpaper.jpg`). `scripts/record-demo.sh` makes the GIF above in a headless sandbox.

Design and safety rules: [DESIGN.md](DESIGN.md).
