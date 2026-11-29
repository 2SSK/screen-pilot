# screen-pilot

Let an AI agent (Claude Code, via MCP) operate **one window you choose** on your sway desktop: it sees only that
window, clicks only inside it, and stops the moment the window loses focus, closes, or you pause it.

```
screen-pilot attach          # click the window the agent may use
claude mcp add screen-pilot -- ~/.local/bin/screen-pilot serve
```

| Tool (agent) | What it does |
|---|---|
| `screenshot` | PNG of the attached window (or its focused dialog), long edge ≤ 1280 px |
| `click` | x, y in pixels of the latest screenshot; left/right/middle, 1–3 clicks |
| `type` / `key` | text (≤ 2000 chars) or a chord like `ctrl+s`; typing and pasting refused on login/password screens |
| `focus_target` | bring the attached window to the front |
| `handover` | pause and let you do a step (logins, 2FA, payments); waits for `screen-pilot resume` |

| Command (you) | |
|---|---|
| `launch -- CMD…` | start an app and attach its new window |
| `attach [--id N]` / `detach` | choose / forget the window |
| `pause [reason]` / `resume` | block / allow all agent actions (bind `pause` to a key) |
| `status` / `log [-n N]` | state, missing dependencies, the action log |

**Safety.** No shell, no `/dev/uinput`, explicit minimal environment, timeouts on every command; input goes through
sway's own seat (`swaymsg seat … cursor`), `wtype` and `xdotool`. Every action is written to
`~/.local/state/screen-pilot/sessions/*/actions.jsonl` with a screenshot *before* it returns; if the log can't be
written nothing runs. Typed tokens are masked in the log. The agent shares your mouse and keyboard: don't use the
machine while it acts.

**Needs:** sway, grim, slurp, wtype, xdotool, swaynag. **Build:** `make build` · `make test` · `make lint` ·
`make test-integration` (opens a throwaway nested sway window for ~10 s) · `make install`.

Docs: `docs/` (PRD, TRD, APP_FLOW, DESIGN_BRIEF, BACKEND_SCHEMA, IMPLEMENTATION_PLAN, SPIKES).
