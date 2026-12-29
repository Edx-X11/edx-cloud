#!/bin/bash
# Builds two versions, serves the second the way GitHub would, and lets the first update itself into it. On a Mac it's
# done with real disk images, and the drive is shown as a disk first.
set -euo pipefail
cd "$(dirname "$0")/.."
w=$(mktemp -d); trap 'kill $(jobs -p) 2>/dev/null || true; pkill -f "$w" || true; rm -rf "$w"' EXIT
port=8977 p=github.com/Edx-X11/edx-cloud/internal/drive
flags() { echo "-X $p.Version=$1 -X $p.updateAPI=http://127.0.0.1:$port/latest.json -X $p.updateFrom=http://127.0.0.1:$port/"; }
mkdir -p "$w/www" "$w/on"
os=$(go env GOOS) arch=$(go env GOARCH)
build() { go build -ldflags "$(flags "$1")" -o "$2" ./cmd/edx-drive; }
if [ "$os" = darwin ]; then
  app() { local A="$2/EDX Drive.app/Contents"; mkdir -p "$A/MacOS"; build "$1" "$A/MacOS/edx-drive"; sed "s/@VERSION@/$1/" packaging/Info.plist > "$A/Info.plist"; codesign --force --deep -s - "$2/EDX Drive.app"; }
  app 9.0.1 "$w/on"; app 9.0.2 "$w/new"
  name=EDX-Drive-9.0.2-mac.dmg
  hdiutil create -quiet -volname "EDX Drive" -srcfolder "$w/new" -format UDZO "$w/www/$name"
  exe="$w/on/EDX Drive.app/Contents/MacOS/edx-drive"
else
  exe="$w/on/edx-drive"; build 9.0.1 "$exe"; mkdir -p "$w/new/edx-drive"; build 9.0.2 "$w/new/edx-drive/edx-drive"
  a=x86_64; [ "$arch" = arm64 ] && a=arm64
  name=EDX-Drive-9.0.2-$os-$a.tar.gz; tar -C "$w/new" -czf "$w/www/$name" edx-drive
fi
(cd "$w/www" && if command -v sha256sum >/dev/null; then sha256sum "$name"; else shasum -a 256 "$name"; fi > SHA256SUMS)
echo "{\"tag_name\":\"v9.0.2\",\"html_url\":\"http://127.0.0.1:$port/\",\"assets\":[{\"name\":\"$name\",\"browser_download_url\":\"http://127.0.0.1:$port/$name\"},{\"name\":\"SHA256SUMS\",\"browser_download_url\":\"http://127.0.0.1:$port/SHA256SUMS\"}]}" > "$w/www/latest.json"
(cd "$w/www" && exec python3 -m http.server $port --bind 127.0.0.1 >/dev/null 2>&1) &
mkdir -p "$w/files"; echo hello > "$w/files/a.txt"
"$exe" serve --data "$w/data" --files "$w/files" --port 8993 > "$w/log" 2>&1 &
for i in $(seq 50); do [ -f "$w/data/running.json" ] && break; sleep .2; done
jar=$w/jar
open_page() { local j; j=$(cat "$w/data/running.json"); base=http://127.0.0.1:$(python3 -c 'import json,sys;print(json.loads(sys.argv[1])["web"])' "$j"); curl -fsS --noproxy '*' -c "$jar" -o /dev/null "$base/open?token=$(python3 -c 'import json,sys;print(json.loads(sys.argv[1])["token"])' "$j")"; }
api() { curl -fsS --noproxy '*' -b "$jar" -H "X-EDX: 1" "$@"; }
want() { for i in $(seq 100); do api "$base/api/state" 2>/dev/null | grep -qE "$1" && return 0; sleep .3; done; echo "never saw $1"; api "$base/api/state" | head -c 1500; cat "$w/log"; return 1; }
open_page
if [ "$os" = darwin ]; then
  api -d '{"mount":true}' "$base/api/settings" >/dev/null; want '"mounted":"[^"]'
  d="$w/data/mounted/EDX Drive"; ls -la "$d" "$d/Files"; grep -q hello "$d/Files/a.txt"
  echo written > "$d/Files/b.txt"; sync; for i in $(seq 20); do grep -q written "$w/files/b.txt" 2>/dev/null && break; sleep .5; done; grep -q written "$w/files/b.txt"
  api -d '{"mount":false}' "$base/api/settings" >/dev/null; want '"mounted":""'; ! mount | grep -F "$w"
  echo "it shows as a disk, and lets go again"
fi
# a damaged download changes nothing
cp "$w/www/$name" "$w/good"; printf x >> "$w/www/$name"
api -d '{"do":"look"}' "$base/api/update" >/dev/null; want '"latest":"9.0.2"'; want '"how":"self"'
api -d '{"do":"fetch"}' "$base/api/update" >/dev/null; want 'was damaged'; "$exe" version | grep -q 9.0.1
cp "$w/good" "$w/www/$name"
api -d '{"do":"fetch"}' "$base/api/update" >/dev/null; want '"ready":true,?.*"checked"'
"$exe" version | grep -q 9.0.2
api -d '{"do":"start"}' "$base/api/update" >/dev/null; sleep 2
for i in $(seq 50); do [ -f "$w/data/running.json" ] && open_page 2>/dev/null && break; sleep .3; done
want '"version":"9.0.2"'
ls -A "$(dirname "$exe")" "$w/on"; [ ! -e "$exe.old" ] && [ ! -e "$w/on/.old-EDX Drive.app" ]
echo "updated itself from 9.0.1 to 9.0.2"
