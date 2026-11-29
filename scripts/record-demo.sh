#!/usr/bin/env bash
# Record docs/demo.gif: Claude drives gnome-calculator through screen-pilot inside a disposable nested sway.
# Needs gpu-screen-recorder, ffmpeg, foot, jq, gnome-calculator and a logged-in claude. Usage: scripts/record-demo.sh
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
out=$(mktemp -d)
bin=$repo/bin/screen-pilot
dir=$XDG_RUNTIME_DIR/spdemo
rm -rf "$dir"
eval "$("$repo/scripts/nested-sway.sh" "$dir" | sed 's/^/export N_/')"
spid=$(pgrep -n -f "sway -c $dir/sway.conf")
W=1280 H=720 X=320 Y=200
swaymsg "[pid=$spid] resize set $W $H, move position $X $Y" >/dev/null
sleep 1
read -r X Y W H < <(swaymsg -t get_tree | jq -r --argjson p "$spid" '.. | objects | select(.pid? == $p) | .rect | "\(.x) \(.y) \(.width) \(.height)"' | head -1)
echo "nested window at ${W}x${H}+${X}+${Y}"

state=$dir/state
mkdir -p "$state/screen-pilot"
: >"$state/screen-pilot/actions.jsonl"
nenv=(env WAYLAND_DISPLAY="$N_WAYLAND_DISPLAY" DISPLAY="$N_DISPLAY" SWAYSOCK="$N_SWAYSOCK" XDG_RUNTIME_DIR="$dir" XDG_STATE_HOME="$state" DBUS_SESSION_BUS_ADDRESS=disabled: GSETTINGS_BACKEND=memory XDG_DATA_HOME="$dir/data" XDG_CONFIG_HOME="$dir/config" XDG_CACHE_HOME="$dir/cache")
ns() { swaymsg -s "$N_SWAYSOCK" "$@" >/dev/null; }


# Left: a live view of the action log.
cat >"$dir/feed.sh" <<FEED
#!/usr/bin/env bash
printf '\e[1mscreen-pilot action log\e[0m  (every tool call, written before it runs)\n\n'
tail -n0 -F "$state/screen-pilot/actions.jsonl" 2>/dev/null | jq --unbuffered -r '
  "\(.ts[11:19])  \u001b[36m\(.tool)\u001b[0m \(.args // {} | to_entries | map("\(.key)=\(.value|tostring)") | join(" "))  → \(if .outcome=="ok" then "\u001b[32mok\u001b[0m" else "\u001b[31m\(.outcome) \(.error)\u001b[0m" end)"'
FEED
chmod +x "$dir/feed.sh"
ns "exec foot -o font=monospace:size=11 -T feed $dir/feed.sh"
sleep 1.5
"${nenv[@]}" "$bin" launch -- gnome-calculator
sleep 2
ns 'layout splith'; sleep 0.5; ns '[app_id="foot"] resize set width 42 ppt'

# Record the nested sway window.
gpu-screen-recorder -w region -region "${W}x${H}+${X}+${Y}" -f 30 -cursor no -o "$out/demo.mp4" >"$dir/gsr.log" 2>&1 &
rec=$!
sleep 2

mcp=$(jq -nc --arg bin "$bin" --arg wd "$N_WAYLAND_DISPLAY" --arg d "$N_DISPLAY" --arg s "$N_SWAYSOCK" --arg r "$dir" --arg st "$state" \
  '{mcpServers:{"screen-pilot":{command:$bin,args:["serve"],env:{WAYLAND_DISPLAY:$wd,DISPLAY:$d,SWAYSOCK:$s,XDG_RUNTIME_DIR:$r,XDG_STATE_HOME:$st}}}}')
claude -p "Use the screen-pilot tools to compute 12×34 in the attached calculator by clicking its buttons (not typing), then take a screenshot and tell me the result in one line." \
  --mcp-config "$mcp" --strict-mcp-config --allowedTools "mcp__screen-pilot__screenshot,mcp__screen-pilot__click,mcp__screen-pilot__type,mcp__screen-pilot__key" \
  | tee "$out/claude.txt"
sleep 2
kill -INT $rec; wait $rec || true
swaymsg -s "$N_SWAYSOCK" exit >/dev/null 2>&1 || true
ffmpeg -v error -y -i "$out/demo.mp4" -vf "fps=12,scale=960:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=4:diff_mode=rectangle" -loop 0 "$repo/docs/demo.gif"
echo "wrote $repo/docs/demo.gif"
