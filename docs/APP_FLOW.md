# screen-pilot: App Flow

## Map

```
human ── screen-pilot attach | launch ──> target.json (one window: container id + pid)
human ── pause | resume | detach | status | log
Claude Code ── stdio ──> screen-pilot serve ──> tools ──> attached app only
                                         └──> action log (JSONL + JPEG)
```

States as tools see them (only the human moves out of NO TARGET and PAUSED):

```
NO TARGET ──attach──> ATTACHED ──handover / pause──> PAUSED ──resume──> ATTACHED
    ^                    │
    └─ detach / window closed (E_TARGET_GONE until re-attach)
```

## Setup

1. `make install` (`scripts/install.sh`): checks binaries, builds, installs to `~/.local/bin`.
2. `claude mcp add screen-pilot -- ~/.local/bin/screen-pilot serve`.
3. Optional pause key in sway config: `bindsym $mod+Shift+p exec screen-pilot pause`.

## Attach

1. Human runs `screen-pilot attach`; slurp shows boxes of visible windows; human clicks one (Esc cancels). Or `screen-pilot launch -- CMD…` starts an app and attaches its new window (matched by pid, else the new focused window for single-instance apps).
2. Or `screen-pilot attach --id N` with a container id from `swaymsg -t get_tree`.
3. `target.json` written (0600, atomic). Prints app, title, id.

## Agent loop

| Step | Agent calls | Server does |
|---|---|---|
| 1 | `screenshot` | Pause check → scope → grim of acting window → log → image + window |
| 2 | `focus_target` (if needed) | `[con_id=N] focus` → settle → screenshot |
| 3 | `click {x, y}` | Guards → map → seat cursor set/press/release → settle → screenshot |
| 4 | `type {text}` | Focus + login guard → wtype / xdotool → settle → screenshot |
| 5 | `key {chord}` | Focus → wtype / xdotool → settle → screenshot |

Order of checks: **log open → not paused → (click: arguments) → target attached and alive → tool guards**. `handover` skips the pause check. Every outcome is logged.

## Handover

1. Agent calls `handover {reason}` (or got `E_HANDOVER_REQUIRED` from `type`).
2. Server writes `paused` and shows a swaynag bar: `screen-pilot paused: <reason>. Do it yourself, then run: screen-pilot resume`.
3. Human does the step, runs `screen-pilot resume` (removes `paused`, closes the bar).
4. `handover` returns `resumed` + screenshot; after 10 min, `still_paused`.

## Human takeover

| Human does | Effect |
|---|---|
| `screen-pilot pause [reason]` / pause key | Next tool call returns `E_PAUSED`; an in-flight action finishes |
| Focuses another app | Actions return `E_NOT_FOCUSED` |
| Moves or resizes the window | Next click returns `E_STALE_SCREENSHOT` |
| Closes the window | `E_TARGET_GONE` |
| `screen-pilot detach` | `E_NO_TARGET` |

## Review

`screen-pilot log [-n 50]` prints the latest session; `status` prints its directory. Retention runs when `serve` starts.

## Errors

| Code | Agent should |
|---|---|
| `E_NO_TARGET` | Ask the user to run `screen-pilot attach` |
| `E_TARGET_GONE` | Window closed; ask the user to re-attach |
| `E_NOT_FOCUSED` | Call `focus_target`, or ask the user |
| `E_NOT_VISIBLE` | Hidden workspace or tab; call `focus_target` |
| `E_STALE_SCREENSHOT` | Take a screenshot |
| `E_PAUSED` | Stop and tell the user; do not retry in a loop |
| `E_HANDOVER_REQUIRED` | Call `handover` |
| `E_OCCLUDED` | Another app covers the point; ask the user to move it |
| `E_BAD_ARGUMENT` | Fix the input |
| `E_NOT_RENDERING` | Screen gave no frame (off, locked, hidden): tell the user |
| `E_DEPENDENCY` / `E_LOG` / `E_INTERNAL` | Tell the user |
