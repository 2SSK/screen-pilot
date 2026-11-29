#!/usr/bin/env bash
# Start a disposable nested sway as a window on the current desktop, for integration tests only.
# Usage: nested-sway.sh DIR   -> prints WAYLAND_DISPLAY=, DISPLAY=, SWAYSOCK=, PID= and keeps sway running.
# Stop it with: swaymsg -s "$SWAYSOCK" exit
set -euo pipefail
dir=${1:?usage: nested-sway.sh DIR}
: "${WAYLAND_DISPLAY:?run inside a Wayland session}"
mkdir -p "$dir"
rm -f "$dir/ready" "$dir/sway.sock"
cat > "$dir/sway.conf" <<CONF
focus_follows_mouse no
mouse_warping none
xwayland force
workspace_layout tabbed
exec sh -c 'printf "%s\n%s\n" "\$WAYLAND_DISPLAY" "\$DISPLAY" > "$dir/ready"'
CONF
env -i HOME="$HOME" PATH="$PATH" LANG=C.UTF-8 XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" \
  WAYLAND_DISPLAY="$WAYLAND_DISPLAY" SWAYSOCK="$dir/sway.sock" WLR_BACKENDS=wayland WLR_WL_OUTPUTS=1 \
  setsid dbus-run-session -- sway -c "$dir/sway.conf" >"$dir/sway.log" 2>&1 </dev/null &
launcher=$!
for _ in $(seq 1 100); do
  [[ -s "$dir/ready" && $(wc -l <"$dir/ready") -ge 2 ]] && break
  sleep 0.1
done
[[ -s "$dir/ready" ]] || { echo "nested sway failed; see $dir/sway.log" >&2; exit 1; }
# A nested sway renders only while its window is visible: keep it floating and sticky (on every workspace).
sway_pid=$(pgrep -n -x -P "$launcher" sway || true)
[[ -n $sway_pid ]] && swaymsg "[pid=$sway_pid] floating enable, sticky enable, border none" >/dev/null
echo "WAYLAND_DISPLAY=$XDG_RUNTIME_DIR/$(sed -n 1p "$dir/ready")"
echo "DISPLAY=$(sed -n 2p "$dir/ready")"
echo "SWAYSOCK=$dir/sway.sock"
