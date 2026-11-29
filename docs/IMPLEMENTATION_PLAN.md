# screen-pilot: Implementation Plan

Each step works end to end on top of the last. Tests first (fake runner for units, nested sway for integration).

## v1: done

- [x] Runner: no shell, explicit env, timeouts, uinput/ydotool refused
- [x] sway client: tree, focus, seat, output scale, seat-cursor click
- [x] Keys: chord parser, wtype (Wayland) / xdotool (Xwayland) argv
- [x] State: target, pause, nag pid; fail closed
- [x] Action log: JSONL + JPEG, token mask, retention
- [x] Pilot: scope by id + pid, dialogs of the same app, guards, handover
- [x] MCP server (Go SDK v1.8.0): six tools + instructions
- [x] CLI: attach (slurp / `--id`), detach, status, pause, resume, log, serve
- [x] `scripts/install.sh`, `scripts/nested-sway.sh`
- [x] Unit tests (race-clean), integration test on GTK + Tk, ~80% combined coverage, golangci-lint clean
- [x] Spikes recorded in [SPIKES.md](SPIKES.md)

## Next (in order)

| # | Step | Exit check |
|---|---|---|
| 1 | `scroll` and `drag` (drag always releases) | Scroll a long page; drag between two panes in the integration test |
| 2 | `find_text` OCR tool (tesseract TSV → boxes in image pixels) | Returns a clickable centre for a button label |
| 3 | `wait_for_change` (frame diff, timeout) | Replaces the fixed settle where used |
| 4 | HTML session report (thumbnails, click rings) | Opens offline for a 50-action session |
| 5 | AT-SPI password-field guard | Typing into a password field refused regardless of title |
| 6 | Optional nested-sandbox mode for unattended or risky work | Agent works without sharing the user's input |
| 7 | Bot loop for real-time games | A script plays a simple game at ≥ 10 actions/s, logged |

## Definition of done (every step)

`make test`, `make test-integration`, `make lint` pass; coverage ≥ 80%; no uinput/ydotool; docs updated with the code.

## Rollback

Withdraw (`claude mcp remove screen-pilot`) if any input reaches another app, any call is unlogged, or a secret is typed.
