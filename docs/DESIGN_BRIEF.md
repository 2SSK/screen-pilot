# screen-pilot: Design Brief

No GUI of its own. Surfaces: the **CLI**, the **handover bar**, the **action log**, and the **tool interface** the agent reads.

## Feel

Quiet and obvious: short plain-text output, no colour-dependent meaning, no spinners, no emoji.

## CLI

| Command | Output |
|---|---|
| `launch -- CMD…` | starts the app (your normal environment, own session), waits ≤ 15 s for its new window, then `launched and attached: <app> — "<title>" (id N)` |
| `attach [--id N]` | `click the window the agent may use (Esc to cancel)` on stderr, then `attached: <app> — "<title>" (id N). …` |
| `detach` | nothing |
| `status` | JSON: `attached`, `paused`, `pause_reason`, `target`, `target_alive`, `missing_dependencies`, `log` |
| `pause [reason]` | nothing |
| `resume` | `resumed` or `was not paused` |
| `log [-n N]` | `# <session dir>`, then one line per record: `seq tool outcome args-or-error` |
| `serve` | MCP on stdout, slog JSON on stderr |

Errors: `screen-pilot: <message>` on stderr, exit 1. Usage errors exit 2.

## Handover bar

`swaynag -t warning` on the user's desktop: `screen-pilot paused: <reason>. Do it yourself, then run: screen-pilot resume`. Closed by `resume`.

## Action log

- Answers "what did the agent do and what did it see".
- One record per call; a JPEG of the after-action screenshot when there was one.
- Typed text with token-like strings masked; chords as written.

## Agent interface

- **Names:** short verbs, one meaning each: `screenshot`, `focus_target`, `click`, `type`, `key`, `handover`.
- **Server instructions:** one window only; loop screenshot → one action → read result; coordinates are latest-screenshot pixels; user shares the mouse and keyboard; never type secrets; what to do on `E_NO_TARGET`, `E_TARGET_GONE`, `E_PAUSED`.
- **Descriptions** state what it does, the coordinate space, what it returns, and the safety rule.

| Result rule | Why |
|---|---|
| Actions return a small JSON object + the after-screenshot | Agent sees the effect without another call |
| JSON: `window {id, app, title, kind, size, focused}`, `image {width, height}`, plus a tool field (`clicked`, `typed_chars`, `key`, `focused`, `status`) | Cheap in tokens |
| Coordinates always in the latest image | One space, no conversion |
| Errors: `isError`, text `CODE: what happened; what to do` | Agent acts without guessing |
| Nothing about other windows is returned | Nothing to misuse |
