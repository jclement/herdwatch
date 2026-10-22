#!/usr/bin/env bash
# Render demo-mode frames to docs/: PNG (freeze -> SVG -> rsvg-convert) and plain text.
set -euo pipefail
cd "$(dirname "$0")/.."
go build -o bin/herdwatch .
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
shot() { # name width height
  local name=$1 w=$2 h=$3
  ./bin/herdwatch --demo --once --width "$w" --height "$h" > "docs/$name.txt"
  ./bin/herdwatch --demo --once --color --width "$w" --height "$h" > "$tmp/$name.ansi"
  # freeze's own PNG writer hangs on this machine; its SVG is fine.
  freeze "$tmp/$name.ansi" --language ansi --window --padding 20 --background "#1e1e2e" --font.family "BitstromWera Nerd Font Mono" \
    --output "$tmp/$name.svg" < /dev/null > /dev/null
  rsvg-convert --zoom 1.5 "$tmp/$name.svg" -o "docs/$name.png"
  echo "docs/$name.png"
}
shot demo-120x40 120 40
shot demo-80x30 80 30
shot demo-170x45 170 45
