#!/usr/bin/env bash
# Record docs/demo.gif (sped up 2×): on a free sway workspace (default 10), Claude drives a fresh Firefox through
# screen-pilot to https://sskbtw.xyz, switches its theme and opens a project, while a side pane shows the live action
# log. The whole screen is recorded with gpu-screen-recorder.
# Runs on your real desktop and records the whole screen: don't switch workspaces or touch the mouse or keyboard
# until it finishes.
# Needs gpu-screen-recorder, ffmpeg, foot, jq, firefox and a logged-in claude. Usage: scripts/record-demo.sh [WORKSPACE]
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
ws=${1:-10}
bin=$repo/bin/screen-pilot
work=$(mktemp -d)
state=$work/state
mkdir -p "$state/screen-pilot" "$work/profile"
: >"$state/screen-pilot/actions.jsonl"
home_ws=$(swaymsg -t get_workspaces | jq -r '.[] | select(.focused) | .name')
output=$(swaymsg -t get_outputs | jq -r '.[] | select(.focused) | .name')
if [[ -n $(swaymsg -t get_tree | jq -r --arg w "$ws" '.. | objects | select(.type? == "workspace" and .name == $w) | .. | objects | select(.pid?) | .pid') ]]; then
  echo "workspace $ws is not empty; pass a free one" >&2
  exit 1
fi

# A clean Firefox profile: no welcome pages, no personal data in the recording.
cat >"$work/profile/user.js" <<'PREFS'
user_pref("browser.aboutwelcome.enabled", false);
user_pref("browser.startup.homepage_override.mstone", "ignore");
user_pref("startup.homepage_welcome_url", "");
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("datareporting.policy.dataSubmissionPolicyBypassNotification", true);
user_pref("browser.newtabpage.enabled", false);
user_pref("browser.startup.page", 0);
user_pref("browser.search.suggest.enabled", false);
user_pref("browser.urlbar.suggest.trending", false);
user_pref("browser.urlbar.suggest.topsites", false);
user_pref("browser.urlbar.suggest.quicksuggest.sponsored", false);
PREFS
cat >"$work/feed.sh" <<FEED
#!/usr/bin/env bash
printf '\e[1mscreen-pilot action log\e[0m\n(every tool call, written before it runs)\n\n'
tail -n0 -F "$state/screen-pilot/actions.jsonl" 2>/dev/null | jq --unbuffered -r '
  "\(.ts[11:19]) \u001b[36m\(.tool)\u001b[0m \(.args // {} | del(.button, .count) | with_entries(select(.value != 0)) | to_entries | map("\(.key)=\(.value|tostring)") | join(" "))\n         → \(if .outcome=="ok" then "\u001b[32mok\u001b[0m" else "\u001b[31m\(.outcome) \(.error)\u001b[0m" end)"'
FEED
chmod +x "$work/feed.sh"

cleanup() {
  "$bin" detach >/dev/null 2>&1 || true
  swaymsg "[workspace=\"^$ws\$\"] kill" >/dev/null 2>&1 || true
  swaymsg workspace "$home_ws" >/dev/null
}
trap cleanup EXIT

# Pin both windows to the demo workspace by id: new windows open wherever focus is when they map.
swaymsg workspace number "$ws" >/dev/null
XDG_STATE_HOME=$state "$bin" launch -- firefox --new-instance --profile "$work/profile" about:blank
ff=$("$bin" status | jq -r .target.id)
swaymsg "[con_id=$ff] move container to workspace number $ws; workspace number $ws; [con_id=$ff] focus; splith" >/dev/null
swaymsg "exec foot --app-id=screen-pilot-log -o font=monospace:size=10 $work/feed.sh" >/dev/null
for _ in $(seq 50); do
  swaymsg -t get_tree | jq -e '.. | objects | select(.app_id? == "screen-pilot-log")' >/dev/null && break
  sleep 0.1
done
swaymsg "[app_id=screen-pilot-log] move container to workspace number $ws; workspace number $ws" >/dev/null
swaymsg "[app_id=screen-pilot-log] resize set width 30 ppt; [con_id=$ff] focus" >/dev/null
sleep 1

gpu-screen-recorder -w "$output" -f 30 -cursor yes -o "$work/demo.mp4" >"$work/gsr.log" 2>&1 &
rec=$!
sleep 2
mcp=$(jq -nc --arg bin "$bin" --arg st "$state" '{mcpServers:{"screen-pilot":{command:$bin,args:["serve"],env:{XDG_STATE_HOME:$st}}}}')
claude -p "Use the screen-pilot tools on the attached Firefox. Open https://sskbtw.xyz (ctrl+l, type the URL, enter). \
Then explore the portfolio like a visitor: scroll with the page_down key a few times, switch the site's colour theme \
with its theme toggle button in the top navigation, and click into one project. Use at most 16 tool calls. Finish with one line saying who the site belongs to and what they do." \
  --mcp-config "$mcp" --strict-mcp-config \
  --allowedTools "mcp__screen-pilot__screenshot,mcp__screen-pilot__click,mcp__screen-pilot__type,mcp__screen-pilot__key" </dev/null
sleep 2
kill -INT $rec
wait $rec || true

mkdir -p "$repo/docs"
ffmpeg -v error -y -i "$work/demo.mp4" -vf "setpts=PTS/2,fps=8,scale=1024:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=96:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle" -loop 0 "$repo/docs/demo.gif"
echo "wrote $repo/docs/demo.gif ($(du -h "$repo/docs/demo.gif" | cut -f1)); raw video: $work/demo.mp4"
