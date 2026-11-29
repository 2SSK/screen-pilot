# screen-pilot: Product Requirements

> **Status:** v1 implemented · **Language:** Go + bash · **Command:** `screen-pilot`

| Doc | Answers |
|---|---|
| PRD (this) | What and why |
| [TRD](TRD.md) | How it behaves technically |
| [App Flow](APP_FLOW.md) | Step by step |
| [Design Brief](DESIGN_BRIEF.md) | What the human and the agent see |
| [Backend Schema](BACKEND_SCHEMA.md) | Tools, files, log |
| [Implementation Plan](IMPLEMENTATION_PLAN.md) | Done and next |
| [Spikes](SPIKES.md) | Measured facts behind the design |

## Summary

An MCP stdio server that lets an AI agent (Claude Code) operate **one window the user attaches** on the user's real sway desktop, plus that app's own dialogs. The user watches, can pause at any time, and does logins and secrets by hand.

## Principles

1. **Attach only.** The agent sees and acts on the attached app only. The human picks it; the agent cannot.
2. **The human controls it.** `attach` and `resume` are human-only CLI commands; no tool can call them.
3. **Never type secrets.** Logins, passwords, 2FA and payments go through `handover`.
4. **Nothing unlogged.** Every tool call is logged before it returns; no log, no action.
5. **Coordinates are what the model saw.** Image pixels of the latest screenshot.
6. **No uinput, no shell.** Input goes through sway IPC, wtype and xdotool only.

## Users

- **Primary:** the author, on Arch + sway, who wants an agent to test apps, fill forms and play turn-based games.
- **Secondary:** the agent. Tool names, results and error codes are its interface.

## v1 features

| Feature | Detail |
|---|---|
| CLI | `attach` (click to pick, or `--id`), `detach`, `status`, `pause [reason]`, `resume`, `log [-n]` |
| `serve` | MCP over stdio |
| Tools | `screenshot`, `focus_target`, `click`, `type`, `key`, `handover` |
| Scope | Target = container id + pid; acts on the focused window if it has the target's pid, else the target |
| Guards | Pause file, focus required, stale-screenshot check, occlusion check, login-title guard |
| Log | JSONL + JPEG per call, retention 20 sessions / 1 GiB |

## Non-goals

- Acting on any app other than the attached one.
- Starting apps (the user opens them).
- Process or filesystem isolation.
- Real-time games through tool calls.
- Other compositors, X11 hosts, macOS, Windows.
- Several targets at once, remote clients, metrics or tracing (the action log is the audit trail).

## Honest limits

- The agent **shares the user's real mouse and keyboard**. Do not use the machine during an action.
- Any keyboard focus change away from the target app makes actions refuse (`E_NOT_FOCUSED`) until `focus_target`.
- The login guard reads window titles only; a login form under a neutral title is not detected.
- Good at forms, business apps, browsers, turn-based games. Weak at real-time games and pixel-precise drawing.

## Success criteria

| Measure | Target |
|---|---|
| Inputs that reach another app | 0 |
| Tool calls without a log record | 0 |
| Characters typed into a login-titled window without `not_secret` | 0 |
| Screenshot capture | ~110 ms (measured, [Spikes](SPIKES.md)) |

## Open decisions

| # | Question | Default |
|---|---|---|
| D1 | Paste chords (`ctrl+v`, `ctrl+shift+v`, `shift+insert`) are refused on login titles; other keys (Tab, Enter) are allowed. Guard more keys? | Paste guarded |
| D2 | Licence and repository location | Unlicensed local project |
