- Do not preserve backward compatibility. Remove obsolete paths instead of adding compatibility layers, fallbacks, or migrations.
- Choose the simplest implementation that fully meets the current requirements. Avoid speculative abstractions, configurations, and indirections.
- Grow the system in layers. Start from the smallest version that works end to end, and add each new capability on top of a product that already works. Never trade a working product for unfinished complexity.
- Keep components modular and concerns clearly separated.
- Prefer established, well-maintained libraries when they reduce overall complexity or improve reliability. Do not reimplement common functionality without a clear reason.
- Lean on the dependencies already in the project before writing your own implementation or adding packages. Do not assume a library lacks a capability without checking its documentation and types.
- Make architectural decisions for the long term. Do not accept a stopgap that only works for now and is meant to be replaced later.

## Project rules

- Attach only: the agent sees and acts on the one window the user attached and that app's own dialogs, nothing else.
- Never uinput: no `ydotool`, `/dev/uinput` or `/dev/input/*`.
- No shell: every command goes through `internal/run` as an argv with an explicit env and a timeout.
- Nothing unlogged: every tool call is written to the action log before it returns; if the log fails, nothing runs.
- `launch`, `attach` and `detach` are human-only CLI commands; no tool may attach or start apps.
- `DESIGN.md` is the spec; update it with the code.
