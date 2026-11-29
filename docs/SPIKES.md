# screen-pilot: Spikes

Measured facts behind the design.

| # | Finding | Consequence |
|---|---|---|
| 1 | Unix socket paths are limited to 108 bytes | Integration test puts the nested sway dir directly under `$XDG_RUNTIME_DIR` (`spt-*`) |
| 2 | A headless sway seat has no pointer: `seat cursor` does nothing | A real or nested seat has one, so `seat cursor set/press/release` drives clicks; no virtual-pointer library, no uinput |
| 3 | wtype's per-call keymap garbles text in Xwayland clients | xdotool for `xwayland` windows, wtype for `xdg_shell` |
| 4 | The first key is dropped on a freshly announced input device | wtype `-s 80`; xdotool starts with `sleep 0.05`, a Shift press, `sleep 0.05` |
| 5 | `grim -o <output>` waits for a new frame on an idle nested output: 3.5 s vs 0.14 s | Capture by geometry, `grim -g <rect>` |
| 6 | Window borders made the nested output 1278×798, not the requested size | Never assume a size; read rects from the tree and scale from the PNG |
| 7 | `grim` capture takes ~110 ms | Fine for a look-act loop; too slow for real-time games via MCP |
| 8 | `grim` waits for a frame; a nested sway renders only while its host window is visible (seen as a flaky test when the user switched workspace) | Test window is floating + sticky; product maps a grim timeout to `E_NOT_RENDERING` |
