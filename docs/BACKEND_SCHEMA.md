# screen-pilot: Backend Schema

No database and no config file: one local user, append-only JSONL.

## Files

```
$XDG_RUNTIME_DIR/screen-pilot/            0700, gone on logout
  target.json   0600  written by `attach` only
  paused        0600  reason text; presence = paused
  nag.pid       0600  handover bar pid, read by `resume`
$XDG_STATE_HOME/screen-pilot/sessions/    0700 (default ~/.local/state)
  <YYYYMMDD-HHMMSS>-<pid>/                one per `serve`
    actions.jsonl  0600
    00001.jpg …    0600, q75, named by seq
```

`target.json`: `{"id": 42, "pid": 5012, "app": "firefox", "title": "Docs", "attached_at": 1764400000}`

## Tools

Coordinates are pixels of the latest `screenshot` image.

| Tool | Input | Result JSON (+ PNG) |
|---|---|---|
| `screenshot` | `{}` | `window`, `image` + PNG |
| `focus_target` | `{}` | `focused: true` + after view |
| `click` | `{x, y, button?: left\|right\|middle, count?: 1–3}` | `clicked: [x, y]` + after view |
| `type` | `{text: 1–2000 chars, not_secret?: bool}` | `typed_chars` + after view |
| `key` | `{chord}`, e.g. `enter`, `ctrl+s`, `alt+f4` | `key` + after view |
| `handover` | `{reason}` | `status: resumed` + after view, or `status: still_paused` |

- `window` = `{id, app, title, kind: xdg_shell|xwayland, size: [w, h], focused}`; `image` = `{width, height}`.
- After view = `window` + `image` + PNG, or `note` + `window` (no image) if focus left the app.
- Errors: `isError: true`, text `"<CODE>: <message>"`. Codes in `internal/pilot/pilot.go`: `E_NO_TARGET`, `E_TARGET_GONE`, `E_NOT_FOCUSED`, `E_NOT_VISIBLE`, `E_STALE_SCREENSHOT`, `E_PAUSED`, `E_HANDOVER_REQUIRED`, `E_BAD_ARGUMENT`, `E_OCCLUDED`, `E_DEPENDENCY`, `E_LOG`, `E_NOT_RENDERING` (grim got no frame in 4 s: display off/locked/hidden), `E_INTERNAL`.

## Log record

```json
{"seq": 3, "ts": "2026-11-29T10:02:19.412+05:30", "tool": "click",
 "args": {"x": 412, "y": 530, "button": "left", "count": 1},
 "outcome": "ok", "result": {"clicked": [412, 530], "window": {…}, "image": {…}}, "screenshot": "00003.jpg"}
```

- `outcome`: `ok` · `refused` (guard or bad input) · `error` (`E_INTERNAL`, `E_DEPENDENCY`). `error` holds `CODE: message`; `result` only on `ok`.
- `args.text` is masked; `not_secret` is recorded.
- Order: JPEG (O_EXCL), then the JSONL line.

## Retention

On `serve` start, delete oldest sessions until ≤ 19 old + the new one, then until total ≤ 1 GiB.
