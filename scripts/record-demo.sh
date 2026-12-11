#!/usr/bin/env bash
# Re-record docs/demo.gif: Claude drives a fresh Firefox in a headless sandbox to https://sskbtw.xyz while
# `screen-pilot record` films its window. Nothing opens on your desktop. Needs firefox, ffmpeg and a logged-in claude.
set -euo pipefail
cd "$(dirname "$0")/.."
make build >/dev/null
sp=$PWD/bin/screen-pilot
profile=$(mktemp -d)
trap '"$sp" detach --kill; rm -rf "$profile"' EXIT

# A clean profile: no welcome pages or suggestions, nothing personal on screen.
for pref in browser.aboutwelcome.enabled browser.shell.checkDefaultBrowser browser.search.suggest.enabled \
  browser.urlbar.suggest.trending browser.urlbar.suggest.topsites; do
  echo "user_pref(\"$pref\", false);" >>"$profile/user.js"
done

"$sp" sandbox --headless --size 1600x1000 -- firefox --new-instance --profile "$profile" about:blank
"$sp" record --speed 2 docs/demo.gif &
rec=$!
claude -p "Use the screen-pilot tools on the attached Firefox. Open https://sskbtw.xyz (ctrl+l, type the URL, enter). \
Explore it like a visitor: scroll with page_down a few times, switch the colour theme with the toggle in the top \
navigation, and open one project. Use at most 16 tool calls." \
  --mcp-config "{\"mcpServers\":{\"screen-pilot\":{\"command\":\"$sp\",\"args\":[\"serve\"]}}}" --strict-mcp-config \
  --allowedTools "mcp__screen-pilot__screenshot,mcp__screen-pilot__click,mcp__screen-pilot__type,mcp__screen-pilot__key,mcp__screen-pilot__batch" \
  </dev/null
kill -INT "$rec"
wait "$rec"
