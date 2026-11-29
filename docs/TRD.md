# screen-pilot: Technical Requirements

## Stack

| Part | Choice |
|---|---|
| Language | Go (module `github.com/2SSK/screen-pilot`), bash for scripts |
| MCP | official Go SDK `github.com/modelcontextprotocol/go-sdk` v1.8.0, stdio |
| Logging | `log/slog` JSON on stderr (stdout is MCP) |
| Images | stdlib `image/png`, `image/jpeg` |
| Binaries | `swaymsg`, `grim`, `slurp`, `wtype`, `xdotool`, `swaynag` |
| Forbidden | `ydotool`, `ydotoold`, `/dev/uinput`, `/dev/input/*` |

## Packages

| Package | Owns |
|---|---|
| `cmd/screen-pilot` | CLI dispatch, `attach` picker, `status`, `resume` (closes nag), `log`, `serve` wiring |
| `internal/run` | The only way to run a command: no shell, explicit env, timeout, forbidden list |
| `internal/sway` | `get_tree` parsing, focus, seat, output scale, seat-cursor click |
| `internal/keys` | Chord parsing; wtype / xdotool argv |
| `internal/state` | `$XDG_RUNTIME_DIR/screen-pilot`: target, pause flag, nag pid |
| `internal/actlog` | Session dir, JSONL, JPEG, token mask, retention |
| `internal/pilot` | Tool logic: scope, guards, capture, actions, logging |
| `internal/server` | MCP tool definitions and instructions |

`run.Runner` is the single seam; unit tests use a fake.

## Runner

- `exec.CommandContext(argv[0], argv[1:]...)`; never a shell.
- Env = `LANG=C.UTF-8` + only `PATH HOME XDG_RUNTIME_DIR WAYLAND_DISPLAY SWAYSOCK DISPLAY` from the session.
- Refuses `ydotool`/`ydotoold` and any argument containing `/dev/uinput` or starting `/dev/input/` (`ErrForbidden`).
- Missing binary → `ErrMissing` (`E_DEPENDENCY`); timeout → `ErrTimeout`.
- `make lint` greps `cmd/` and `internal/` (except `internal/run`) for `ydotool|/dev/uinput`.

## Scope

- Socket: `$SWAYSOCK`, else `sway --get-socketpath`. Every swaymsg call uses `-s <sock>`.
- Target = `{id, pid, app, title, attached_at}`. Each call re-reads `get_tree`.
- Target window missing, or its pid differs → `E_TARGET_GONE`.
- Acting window = focused window if its pid equals the target pid (dialogs, popups), else the target window.
- sway commands are built from integers only (`[con_id=N] focus`, `cursor set X Y`).

## Screenshot

- `grim -g "X,Y WxH" -s <scale> -t png -` of the acting window's rect.
- `scale = min(max active output scale, 1280 / longest edge)`.
- Exact scale read back from the PNG width (`width / rect.width`).
- Stored: window id, rect, scale. Window not visible → `E_NOT_VISIBLE`.

## Input

| Action | Mechanism |
|---|---|
| click | `swaymsg seat <seat> cursor set X Y`, 30 ms, then `press`/`release` `button1/2/3`, 60 ms between repeats |
| type (xdg_shell) | `wtype -s 80 -- <text>` |
| type (xwayland) | `xdotool sleep 0.05 key shift sleep 0.05 type --delay 12 -- <text>` |
| key (xdg_shell) | `wtype -s 80 -M <mod>… -k <keysym> -m <mod>…` (`super` → `logo`) |
| key (xwayland) | `xdotool sleep 0.05 key shift sleep 0.05 key -- mods+keysym` |

- Seat = first entry of `get_seats`.
- Text 1–2000 runes, valid UTF-8. Keyboard timeout 10 s + 30 ms per char.
- Chords: modifiers `ctrl alt shift super` (aliases `control win meta cmd`); key = one char, `f1`–`f12`, or a name (`enter esc tab backspace delete insert space up down left right home end pageup pagedown plus minus`).

## Click guards (in order)

1. Not paused; button `left|right|middle`, count 1–3.
2. Target alive; acting window visible and focused.
3. Latest screenshot is of the same window id and rect, else `E_STALE_SCREENSHOT`.
4. Mapped point `rect.origin + round(xy / scale)` inside the rect, else `E_BAD_ARGUMENT` (refused, not clamped).
5. No visible floating window of another pid contains the point, else `E_OCCLUDED`.

## After an action

Sleep `Settle` (300 ms), re-resolve scope. If still focused: return a fresh screenshot. If focus left: no image, `note` says call `focus_target`.

## Safety

| Rule | Enforcement |
|---|---|
| Pause | File `paused`; every tool except `handover` checks it first → `E_PAUSED`. Missing `XDG_RUNTIME_DIR` counts as paused |
| Resume | CLI only; also SIGTERMs the nag pid if `/proc/<pid>/comm` is `swaynag` |
| Login guard | `type` refused (`E_HANDOVER_REQUIRED`) if the acting window title matches `log ?in, sign ?in, password, passcode, passphrase, 2fa, otp, verification code, one.time code, payment, card number`; `not_secret=true` overrides (logged) |
| Token mask | Typed text logged through `actlog.Mask` (runs ≥ 20 chars of `[A-Za-z0-9_-+/=]` with letters and digits → `[masked]`) |
| Logging | Calls serialized by a mutex; record written before returning; write failure → `E_LOG`; log unopenable → every call `E_LOG` |

`handover(reason)`: writes `paused` (keeps an existing user pause and its reason), starts `swaynag -t warning`, saves its pid, polls every 500 ms for up to 10 min. Returns `resumed` + screenshot (or `resumed` + note if the target was detached meanwhile), or `still_paused`.

## Testing

| Level | What |
|---|---|
| Unit (`make test`, `-race`) | Fake runner: tree parsing, chords/argv, runner env and forbidden list, state fail-closed, log + mask + prune, scope/dialogs, coordinate mapping, every guard, pause, handover, E_LOG, MCP tool list over in-memory transport |
| Integration (`make test-integration`, `-tags integration`) | Disposable nested sway (`scripts/nested-sway.sh`) drives real GTK4 (Wayland) and Tk (Xwayland) logger apps (`tests/apps/*.py`): type incl. `é→`, keys, right-click within ±2 px, target gone after kill |
| Coverage (`make cover`) | Unit + integration merged, ~80% |
| Lint (`make lint`) | gofmt, go vet, golangci-lint, uinput grep |
