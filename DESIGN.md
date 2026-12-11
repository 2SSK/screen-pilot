# screen-pilot: design

## What

An MCP server that lets an AI agent operate **one window you attach** on your sway desktop (plus that app's own
dialogs). You choose the window; `detach` stops the agent instantly. Go, one static binary, no daemon.

## Flow

```
you:    screen-pilot launch -- CMD   |   screen-pilot attach [NAME] (by app/title, else click)   →  target.json
        screen-pilot sandbox [--headless] -- CMD   (own nested sway: the agent never touches your desktop)
agent:  screenshot → decide → click / type / key / batch → (returned screenshot) → …
you:    screen-pilot detach  (kill switch, bind it to a key)
```

| Tool | Does |
|---|---|
| `screenshot` | focus the app, capture its focused window (`grim -g <rect>`, on the sandbox's display for a sandbox), long edge ≤ 1280 px, JPEG q85 (~4× smaller than PNG) |
| `click x y [button] [count] [hold_ms]` | pixels of the latest screenshot → layout coords; `swaymsg seat … cursor set/press/release`, button held 60 ms (or `hold_ms` ≤ 5000) |
| `type text [not_secret]` | `wtype` (Wayland) or `xdotool` (Xwayland); ≤ 2000 chars |
| `key chord [hold_ms]` | e.g. `ctrl+s`, `enter`, `alt+f4`, `page_down` (`_`/`-` in names are ignored); `w+d` holds several keys together; held 60 ms, or `hold_ms` (≤ 5000), e.g. to walk in a game |
| `batch steps` | 1–30 steps, each one `key` (+`hold_ms`), `click [x,y]` (+`button`, `count`, `hold_ms`) or `wait_ms`; all validated first, run back to back, stop at the first failing step (`step N of M` in the error), one screenshot at the end; holds and waits ≤ 30 s in total |
| `record_start [file] [speed]` | film the attached window in the background (see Record); `file` is a name only, saved in `~/Videos/screen-pilot`, never overwriting (default: timestamped `.gif`) |
| `record_stop` | stop, write the GIF/MP4, return path, bytes, seconds and why it stopped (also collects a recording that stopped by itself) |
| `status` | what is attached (app, title, size, sandbox or desktop), whether it is alive, any recording; changes nothing |

Every action focuses the attached app first (up to 3 tries, 0/50/100 ms apart), then returns a fresh screenshot.

## Sandbox

`screen-pilot sandbox [--headless [--size WxH]] -- CMD` starts a nested sway in `$XDG_RUNTIME_DIR/screen-pilot/sb-*`
(own `SWAYSOCK`, Wayland display and Xwayland), runs CMD in it as an X11 client (`DISPLAY` of the nested Xwayland;
`WAYLAND_DISPLAY`/`SWAYSOCK` removed; `SDL_VIDEODRIVER=x11`, `GDK_BACKEND=x11`, `QT_QPA_PLATFORM=xcb`), waits for its
window and attaches it (`sandbox` in target.json). Both modes render on the GPU (wlroots picks it).

| Mode | How | Shows | Keeps running when hidden |
|---|---|---|---|
| default | `WLR_BACKENDS=wayland`: a normal, tiled window on your desktop; its output follows the window size | yes | no: a nested compositor only draws while shown (`E_NOT_RENDERING` explains) |
| `--headless` | `WLR_BACKENDS=headless`, `WLR_LIBINPUT_NO_DEVICES=1`, output `WxH@30Hz` | no | yes |

`screen-pilot view` lets you watch a sandbox: `wayvnc --disable-input` streams its screen to `127.0.0.1` and
`gvncviewer` shows it, watch only (your mouse and keyboard never reach the app); closing the viewer stops the stream.

Every tool then talks to the nested sway only: its IPC for windows and focus, `grim` on its Wayland display,
`xdotool` on its Xwayland for keys and clicks (a headless seat has no pointer; XTEST into Xwayland needs none). Your
focus, pointer and keyboard are never used. `detach --kill` asks the nested sway to exit over its socket (a pid is
signalled only if it still runs `sway`) and removes its directory. Measured with Stardew Valley: Xephyr + llvmpipe
(the previous design) ~600 % CPU; nested sway on the Intel GPU ~3 % (window), ~7 % (headless at 30 Hz).

## Record

Agents: `record_start` / `record_stop`. You: `screen-pilot record [--speed N] [--bg IMAGE] OUT.gif|OUT.mp4`, the same
recording (both are in the action log) to any path, ended by Ctrl+C. One recording at a time. It ends at
`record_stop`/Ctrl+C, `detach`, the window closing, the window leaving the screen (desktop only), 5 min, or the MCP
session ending (the file is still written). Twice a second it checks it may go on: on your desktop it films a fixed
area, so whatever replaced the window there must not end up in the video (up to 0.5 s can).

`grim -c -g <rect>` grabs JPEG frames at up to 12 fps on the target's display (your desktop, or the sandbox's: monitor
recorders like gpu-screen-recorder cannot see a sandbox) into `~/.cache/screen-pilot/rec-*`, each with its real
duration (an ffmpeg concat list), so playback speed is true even when a grab is slow. Then one ffmpeg run masks the
window with rounded corners and lays it, with a soft shadow, on a padded background: a blue→pink gradient, or `--bg`
scaled to cover (CLI only: agents name a file, never a path). Mask, shadow and gradient are drawn in Go (signed
distance to a rounded rectangle). GIF: 10 fps, ≤ 1280 px wide, own palette; MP4: H.264, 30 fps.

## Safety

| Rule | How |
|---|---|
| One app only | Target = container id + pid (a reused id with another pid counts as gone). Acts on the focused window only if it has the target's pid |
| Clicks land where seen | Refused if no screenshot yet or the window moved/resized (`E_STALE_SCREENSHOT`), outside the window, or covered by another app's floating window (`E_OCCLUDED`) |
| No secrets | `type`, and paste chords in `key`, are refused on windows titled like login/password/2FA/payment (`E_SECRET`); the agent asks you in chat instead. `not_secret` exists for visible fields like a username |
| No raw input devices | Never `ydotool`, `/dev/uinput`, `/dev/input/*`; the runner refuses them |
| No shell | Every command is an argv with a minimal explicit env and a timeout (`internal/run`) |
| Everything logged | One JSON line per call in `~/.local/state/screen-pilot/actions.jsonl` (0600, rotates at 10 MB, one old file kept), written before the reply; tokens masked; unwritable log ⇒ nothing runs (`E_LOG`) |
| Kill switch | `detach` removes the target; every tool then returns `E_NO_TARGET`, and a recording stops |
| Recordings | Only the attached window, and only while it is on screen; agents write only plain names into `~/Videos/screen-pilot`, never overwrite, never choose an input file |

Limits: the agent shares your real mouse and keyboard (don't use the machine while it acts, and focus moves to
the attached app). Notifications or bars drawn over the window show in screenshots and are not detected as
covering a click. Each look-act step takes ~0.5–1 s, so fast real-time games are out of reach this way.

## Code

| Package | Owns |
|---|---|
| `cmd/screen-pilot` | CLI: launch, attach, windows, detach, status, serve |
| `internal/run` | shell-free command runner, forbidden binaries |
| `internal/sway` | window tree, focus, seat cursor click, new-window lookup |
| `internal/keys` | chord parsing, wtype/xdotool argv |
| `internal/sandbox` | nested sway (window or headless), app environment, tools pointed at it, stop |
| `internal/record` | frame grabbing, rounded mask, shadow, gradient, ffmpeg composition |
| `internal/state` | `$XDG_RUNTIME_DIR/screen-pilot/target.json` |
| `internal/actlog` | action log, token masking, rotation |
| `internal/pilot` | the tools: focus, guards, coordinates, logging, recording lifecycle, status |
| `internal/server` | MCP stdio wiring (official Go SDK) |

Tests: `make test` (fakes, `-race`), `make test-integration` (a throwaway nested sway window drives real GTK and
Tk apps for ~10 s), `make cover` (combined ≥ 80 %), `make lint` (gofmt, vet, golangci-lint, uinput grep). `scripts/record-demo.sh` re-records `docs/demo.gif`: a real Claude run drives a fresh Firefox profile in a headless sandbox while `screen-pilot record` films it. Pushing a `v*` tag runs `.github/workflows/release.yml`: tests, static linux amd64/arm64 binaries, GitHub release (what `scripts/install.sh` downloads).

## Findings that shaped it

- Unix socket paths max 108 bytes → the test sway lives directly under `$XDG_RUNTIME_DIR`.
- A headless sway seat has no pointer (`seat cursor` does nothing); a real or nested seat does → no virtual-pointer code.
- `wtype` garbles text in Xwayland → `xdotool` there. A fresh input device drops the first key → `wtype -s 80`,
  and xdotool starts with a Shift press.
- `grim` waits for a frame: an idle nested output or a hidden nested window never produces one → capture by
  geometry, map a grim timeout to `E_NOT_RENDERING`, keep the test window floating and sticky.
- Games (Stardew Valley via Xwayland) poll input once per frame and drop a press released in the same frame
  → every key tap and click is held 60 ms; an Xwayland game can also take a moment to accept focus → focus is retried.
- Each look-act round-trip costs seconds; a game clock keeps running meanwhile → `batch` runs known sequences
  (a walking route, repeated tool use) in one call.
- Focus moving to the app on every action makes the desktop unusable during long sessions (games) → `sandbox`.
  A private X server (Xephyr/Xvfb) has no GPU: llvmpipe drew Stardew at ~600 % CPU, unthrottled → nested sway, which
  renders on the GPU. No window manager needed: sway is one.
- Claude Code keeps every returned image on disk for the session → JPEG instead of PNG.
- Looped still images never end in ffmpeg, so a composition with them never finishes → each loops for exactly the
  recording's length (`-t`).
- Window borders change sizes → never assume sizes; read rects from the tree and the scale from the PNG.

## Next (only if needed)

scroll and drag · `find_text` (tesseract) · `wait_for_change` · a bot loop for real-time games.
