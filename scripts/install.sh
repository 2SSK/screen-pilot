#!/usr/bin/env bash
# Install screen-pilot to ~/.local/bin and print the two optional integration steps. Changes nothing else.
set -euo pipefail
cd "$(dirname "$0")/.."
missing=()
for b in swaymsg grim slurp wtype xdotool swaynag; do command -v "$b" >/dev/null || missing+=("$b"); done
if ((${#missing[@]})); then
  echo "missing dependencies: ${missing[*]}  (Arch: sudo pacman -S sway grim slurp wtype xdotool)" >&2
  exit 1
fi
make build >/dev/null
dest="${XDG_BIN_HOME:-$HOME/.local/bin}"
install -Dm755 bin/screen-pilot "$dest/screen-pilot"
echo "installed $dest/screen-pilot"
cat <<MSG

Optional, run yourself:
  1. Register with Claude Code:
       claude mcp add screen-pilot -- $dest/screen-pilot serve
  2. Pause key in your sway config (~/.config/sway/config), then reload sway:
       bindsym \$mod+Shift+p exec $dest/screen-pilot pause

Use:  screen-pilot attach   (click the window the agent may use)
      screen-pilot pause | resume | detach | status | log
MSG
