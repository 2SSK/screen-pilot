# screen-pilot: design

## What

An MCP server that lets an AI agent operate **one window you attach** on your sway desktop (plus that app's own
dialogs). You choose the window; `detach` stops the agent instantly. Go, one static binary, no daemon.

## Flow

```
you:    screen-pilot launch -- CMD   |   screen-pilot attach [NAME] (by app/title, else click)   →  target.json
        screen-pilot sandbox [--headless] -- CMD   (own X server: the agent never touches your desktop)
agent:  screenshot → decide → click / type / key / batch → (returned screenshot) → …
you:    screen-pilot detach  (kill switch, bind it to a key)
```

| Tool | Does |
|---|---|
| `screenshot` | focus the app, capture its focused window (`grim -g <rect>`, or `import -window root` in a sandbox), long edge ≤ 1280 px, JPEG q85 (~4× smaller than PNG) |
| `click x y [button] [count] [hold_ms]` | pixels of the latest screenshot → layout coords; `swaymsg seat … cursor set/press/release`, button held 60 ms (or `hold_ms` ≤ 5000) |
| `type text [not_secret]` | `wtype` (Wayland) or `xdotool` (Xwayland); ≤ 2000 chars |
| `key chord [hold_ms]` | e.g. `ctrl+s`, `enter`, `alt+f4`, `page_down` (`_`/`-` in names are ignored); `w+d` holds several keys together; held 60 ms, or `hold_ms` (≤ 5000), e.g. to walk in a game |
| `batch steps` | 1–30 steps, each one `key` (+`hold_ms`), `click [x,y]` (+`button`, `count`, `hold_ms`) or `wait_ms`; all validated first, run back to back, stop at the first failing step (`step N of M` in the error), one screenshot at the end; holds and waits ≤ 30 s in total |

Every action focuses the attached app first (up to 3 tries, 0/50/100 ms apart), then returns a fresh screenshot.

## Sandbox

`screen-pilot sandbox [--headless] [--size WxH] -- CMD` starts a private X server on the first free display from `:10`
(Xephyr: a normal tiled window whose screen follows its size, so the app always fills it; `--headless`: invisible Xvfb), runs CMD there with
`DISPLAY` set and `WAYLAND_DISPLAY` removed (`SDL_VIDEODRIVER=x11`), waits for its window, sizes it to fill the display,
and attaches it (`display` and `server_pid` in target.json). No window manager: one full-screen window needs none.

Every tool then acts on that display with its own pointer and keyboard (`xdotool`, `import`) and never calls sway, grim
or wtype, so your focus, mouse and keyboard stay yours. Access needs a fresh cookie in
`$XDG_RUNTIME_DIR/screen-pilot/xauth<N>` (no `-ac`, no TCP). The app is identified by its X window id (not reused
while the server runs; Tk sets no `_NET_WM_PID`). `detach --kill` also stops the server, after checking the pid still
runs Xephyr/Xvfb. GL apps render with Mesa llvmpipe (CPU); fine for 2D games.

## Safety

| Rule | How |
|---|---|
| One app only | Target = container id + pid (a reused id with another pid counts as gone). Acts on the focused window only if it has the target's pid |
| Clicks land where seen | Refused if no screenshot yet or the window moved/resized (`E_STALE_SCREENSHOT`), outside the window, or covered by another app's floating window (`E_OCCLUDED`) |
| No secrets | `type`, and paste chords in `key`, are refused on windows titled like login/password/2FA/payment (`E_SECRET`); the agent asks you in chat instead. `not_secret` exists for visible fields like a username |
| No raw input devices | Never `ydotool`, `/dev/uinput`, `/dev/input/*`; the runner refuses them |
| No shell | Every command is an argv with a minimal explicit env and a timeout (`internal/run`) |
| Everything logged | One JSON line per call in `~/.local/state/screen-pilot/actions.jsonl` (0600, rotates at 10 MB, one old file kept), written before the reply; tokens masked; unwritable log ⇒ nothing runs (`E_LOG`) |
| Kill switch | `detach` removes the target; every tool then returns `E_NO_TARGET` |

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
| `internal/sandbox` | private X server, free display, cookie, app window setup, stop |
| `internal/state` | `$XDG_RUNTIME_DIR/screen-pilot/target.json` |
| `internal/actlog` | action log, token masking, rotation |
| `internal/pilot` | the tools: focus, guards, coordinates, logging |
| `internal/server` | MCP stdio wiring (official Go SDK) |

Tests: `make test` (fakes, `-race`), `make test-integration` (a throwaway nested sway window drives real GTK and
Tk apps for ~10 s), `make cover` (combined ≥ 80 %), `make lint` (gofmt, vet, golangci-lint, uinput grep). `scripts/record-demo.sh` re-records `docs/demo.gif`: a real Claude run drives a fresh Firefox profile on a free workspace of your desktop, recorded full screen. Pushing a `v*` tag runs `.github/workflows/release.yml`: tests, static linux amd64/arm64 binaries, GitHub release (what `scripts/install.sh` downloads).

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
- Focus moving to the app on every action makes the desktop unusable during long sessions (games) → `sandbox`:
  a private X server with its own seat; no openbox needed for one full-screen window.
- Claude Code keeps every returned image on disk for the session → JPEG instead of PNG.
- Window borders change sizes → never assume sizes; read rects from the tree and the scale from the PNG.

## Next (only if needed)

scroll and drag · `find_text` (tesseract) · `wait_for_change` · a bot loop for real-time games.
