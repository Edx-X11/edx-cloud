#!/bin/bash
# Installs the app on a simulated iPhone, opens it, and checks that the drive answers and takes a picture.
set -euxo pipefail
app=$1; mkdir -p screens
id=$(xcrun simctl list devices available -j | python3 -c 'import json,sys; d=json.load(sys.stdin)["devices"]; print([x["udid"] for k in sorted(d) if "iOS" in k for x in d[k] if x["name"].startswith("iPhone")][-1])')
xcrun simctl boot "$id" || true
xcrun simctl bootstatus "$id" -b
xcrun simctl install "$id" "$app"
xcrun simctl launch "$id" xyz.etworks.edxdrive
ok=
for i in $(seq 60); do if curl -fsk --max-time 3 https://127.0.0.1:8443/api/hello; then ok=1; break; fi; sleep 1; done
sleep 10
xcrun simctl io "$id" screenshot screens/ios.png
sips -Z 1000 screens/ios.png --out screens/small.png >/dev/null
set +x; echo PICTURE; base64 -b 4000 -i screens/small.png; echo ENDPICTURE; set -x
[ -n "$ok" ] || { xcrun simctl spawn "$id" log show --last 3m --predicate 'process == "EDXDrive"' | tail -60; exit 1; }
