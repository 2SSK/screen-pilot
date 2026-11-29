#!/usr/bin/env bash
# Install screen-pilot to ~/.local/bin and print the two optional integration steps. Changes nothing else.
# Usage: scripts/install.sh [BINARY]   (no BINARY: download the latest release for this machine)
#   curl -fsSL https://raw.githubusercontent.com/2SSK/screen-pilot/main/scripts/install.sh | bash
set -euo pipefail
missing=()
for b in swaymsg grim slurp wtype xdotool; do command -v "$b" >/dev/null || missing+=("$b"); done
if ((${#missing[@]})); then
  echo "missing dependencies: ${missing[*]}  (Arch: sudo pacman -S sway grim slurp wtype xdotool)" >&2
  exit 1
fi
dest="${XDG_BIN_HOME:-$HOME/.local/bin}"
src=${1:-}
if [[ -z $src ]]; then
  case $(uname -m) in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64 ;;
    *) echo "no release binary for $(uname -m); build from source: make install" >&2; exit 1 ;;
  esac
  src=$(mktemp)
  trap 'rm -f "$src"' EXIT
  curl -fsSL -o "$src" "https://github.com/2SSK/screen-pilot/releases/latest/download/screen-pilot-linux-$arch"
fi
install -Dm755 "$src" "$dest/screen-pilot"
echo "installed $dest/screen-pilot"
cat <<MSG

Optional, run yourself:
  1. Register with Claude Code:
       claude mcp add screen-pilot -- $dest/screen-pilot serve
  2. Kill-switch key in your sway config (~/.config/sway/config), then reload sway:
       bindsym \$mod+Shift+p exec $dest/screen-pilot detach

Use:  screen-pilot launch -- CMD   or   screen-pilot attach   (click the window)
      screen-pilot detach | status
MSG
