#!/usr/bin/env bash
# Render herdwatch-gui in demo mode, once per theme and size, with headless
# Chromium. The demo server lives only as long as this script.
set -euo pipefail
cd "$(dirname "$0")/.."

browser=$(command -v chromium || command -v google-chrome-stable || command -v google-chrome || true)
[ -n "$browser" ] || { echo "gui-screenshots: Chromium is not installed here" >&2; exit 1; }

mise run gui:build >/dev/null
port=$((20000 + RANDOM % 20000))
bin/herdwatch-gui --demo --serve "127.0.0.1:$port" >/dev/null &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
for _ in $(seq 50); do curl -fs "http://127.0.0.1:$port/api/state" >/dev/null && break; sleep 0.1; done

profile=$(mktemp -d)
trap 'kill $pid 2>/dev/null || true; rm -rf "$profile"' EXIT
shot() { # theme width height
  timeout 60 "$browser" --headless=new --disable-gpu --hide-scrollbars --user-data-dir="$profile" \
    --window-size="$2,$3" --virtual-time-budget=4000 \
    --screenshot="docs/gui-$1-$2x$3.png" "http://127.0.0.1:$port/?theme=$1&once=1" 2>/dev/null
  echo "docs/gui-$1-$2x$3.png"
}
for theme in lcars dusk paper phosphor; do shot "$theme" 1440 960; done
shot lcars 900 900
shot dusk 520 900
