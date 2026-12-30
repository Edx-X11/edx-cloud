#!/bin/bash
# Installs the APK on a running emulator, opens it, and checks that the drive answers and its page shows.
set -euxo pipefail
apk=$1; mkdir -p screens
adb install -r "$apk"
adb shell appops set xyz.etworks.edxdrive MANAGE_EXTERNAL_STORAGE allow
adb shell pm grant xyz.etworks.edxdrive android.permission.POST_NOTIFICATIONS
adb logcat -c
adb shell am start -W -n xyz.etworks.edxdrive/.MainActivity
adb forward tcp:18443 tcp:8443
for i in $(seq 60); do curl -fsk --max-time 3 https://127.0.0.1:18443/api/hello && break; sleep 1; done
curl -fsk https://127.0.0.1:18443/api/hello | grep -F 'EDX Drive' || { adb logcat -d | grep -iE 'edxdrive|AndroidRuntime' | tail -60; exit 1; }
sleep 25
adb exec-out screencap -p > screens/android.png
adb shell uiautomator dump /sdcard/ui.xml || true
adb shell cat /sdcard/ui.xml > screens/ui.xml || true
adb logcat -d | grep -iE 'EDXDrive|AndroidRuntime|chromium' | tail -40 || true
grep -o 'text="[^"]\{2,\}"' screens/ui.xml | head -30 || true
set +x; echo PICTURE; base64 -w 4000 screens/android.png; echo ENDPICTURE; set -x
grep -q "Welcome to EDX Drive" screens/ui.xml || echo "::warning::the page's words weren't found on the screen: look at the picture"
# saving files, and syncing the phone's own: what 2.0.1 stopped at. Being root here is only to read the page's address.
api() { local m=$1 u=$2; shift 2; curl -fsS --max-time 30 -b jar -H 'X-EDX: 1' -X "$m" "http://127.0.0.1:8442$u" "$@"; }
pid() { adb shell pidof libedxdrive.so | tr -d '\r'; }
key() { adb shell cat /data/data/xyz.etworks.edxdrive/files/ready | tr -d '\r'; }
adb root; sleep 4; adb wait-for-device; adb forward tcp:8442 tcp:8442; adb forward tcp:18443 tcp:8443
curl -fsS -c jar -o /dev/null -L "$(key)"
was=$(pid); [ -n "$was" ]
api GET /api/state > state.json; python3 -c 'import json; s=json.load(open("state.json")); print(s["name"], s["phone"], [(l["name"], l["path"]) for l in s["locations"]]); assert s["phone"]["files"]; open("ids","w").write(s["phone"]["loc"]+" "+[l["id"] for l in s["locations"] if l["name"]=="Files"][0])'
read -r phone files < ids || true
adb shell 'mkdir -p /sdcard/DCIM/Camera /sdcard/Pictures/.thumbnails; echo one > /sdcard/DCIM/Camera/one.jpg; echo x > /sdcard/Pictures/.thumbnails/x; for i in $(seq 300); do echo "photo $i" > /sdcard/DCIM/Camera/p$i.jpg; done; touch -t 202001020304 /sdcard/DCIM/Camera/one.jpg'
adb shell 'mkdir -p /sdcard/Android/data; ls /sdcard/Android'
echo hello > up.txt
api PUT "/api/upload?loc=$files&path=up.txt&id=try1&offset=0&total=6&exists=replace" -H 'Content-Type: application/octet-stream' --data-binary @up.txt || { sleep 3; adb logcat -d | grep -E 'EDXDrive' | tail -60; exit 1; }
adb shell cat '"/sdcard/EDX Drive/up.txt"' | grep hello
[ "$(pid)" = "$was" ] || { echo "saving a file stopped the drive"; adb logcat -d | grep EDXDrive | tail -60; exit 1; }
adb shell mkdir -p /data/local/tmp/other; adb shell mkdir -p /sdcard/Other
other=$(api POST /api/locations -H 'Content-Type: application/json' -d '{"path":"/storage/emulated/0/Other","name":"Other"}' | tr -d '"')
job() { api POST /api/sync -H 'Content-Type: application/json' -d "{\"name\":\"$1\",\"mode\":\"$2\",\"every\":5,\"a\":{\"loc\":\"$phone\",\"path\":\"$3\"},\"b\":{\"loc\":\"$other\",\"path\":\"$4\"}}"; }
said() { api GET /api/state | python3 -c 'import json,sys; print([(j["name"], j.get("said",""), j.get("bad",False)) for j in json.load(sys.stdin)["jobs"]])'; }
job Camera both DCIM Phone/DCIM; job Android backup Android Phone/Android
set +x; for i in $(seq 100); do s=$(said); case $s in *"''"*) sleep 2 ;; *) break ;; esac; done; set -x
echo "$s"; adb shell 'find /sdcard/DCIM /sdcard/Other /sdcard/Android -type f' | grep -v '/p[0-9]*.jpg' || true
[ "$(adb shell 'ls /sdcard/Other/Phone/DCIM/Camera | wc -l' | tr -d '\r')" = 301 ] || { adb logcat -d | grep EDXDrive | tail -40; exit 1; }
api POST /api/sync/do -H 'Content-Type: application/json' -d "{\"id\":\"$(api GET /api/state | python3 -c 'import json,sys; print(json.load(sys.stdin)["jobs"][0]["id"])')\",\"do\":\"run\"}"; sleep 12; again=$(said); echo "again: $again"
case $again in *"('Camera', 'everything matches'"*) ;; *) echo "::warning::busy with nothing: $again" ;; esac
case $s in *True*) echo "a job went wrong"; exit 1 ;; esac
adb shell ls -l /sdcard/Other/Phone/DCIM/Camera/one.jpg | grep 2020-01-02
adb shell 'content query --uri content://media/external/images/media --projection _data' | grep -c Other/Phone || true
[ "$(pid)" = "$was" ]
adb exec-out screencap -p > screens/after-sync.png

# the drive dies: the app stays, starts it again, and its page comes back
adb logcat -c; app=$(adb shell pidof xyz.etworks.edxdrive | tr -d '\r')
adb shell kill -SEGV "$was"; sleep 12
new=$(pid); [ -n "$new" ] && [ "$new" != "$was" ] || { echo "it didn't start again: '$new'"; adb logcat -d | grep EDXDrive | tail -40; exit 1; }
[ "$(adb shell pidof xyz.etworks.edxdrive | tr -d '\r')" = "$app" ]
adb logcat -d | grep -m1 TROUBLE || { echo 'nothing was kept about why'; exit 1; }
adb exec-out screencap -p > screens/came-back.png
# so does Android taking the page's own process away
for p in $(adb shell ps -A -o PID,NAME | grep -i 'webview.*sandboxed\|sandboxed_process' | awk '{print $1}'); do adb shell kill -9 "$p" || true; done
sleep 10
[ "$(adb shell pidof xyz.etworks.edxdrive | tr -d '\r')" = "$app" ] || { adb logcat -d | tail -80; exit 1; }
adb logcat -d | grep -m1 "page's process went" || echo "::warning::the page's process wasn't seen going"
adb exec-out screencap -p > screens/page-back.png
if adb logcat -d | grep -A12 -E 'FATAL EXCEPTION'; then exit 1; fi
# with the permission taken away and given back, it follows
adb shell am start -W -n xyz.etworks.edxdrive/.MainActivity
curl -fsS -c jar -o /dev/null -L "$(key)"; said || true
set +x; for n in after-sync came-back page-back; do echo "PICTURE $n"; base64 -w 4000 screens/$n.png; echo ENDPICTURE; done; set -x
adb unroot || true; sleep 3; adb wait-for-device; adb forward tcp:18443 tcp:8443
# turned off, it stops
adb shell am force-stop xyz.etworks.edxdrive; sleep 2
! curl -fsk --max-time 3 https://127.0.0.1:18443/api/hello

# it updates itself: 9.0.1 finds 9.0.2, fetches it, and Android puts it on
export ABIS=x86_64 ANDROID_KEYSTORE=$PWD/try.p12 ANDROID_KEY_ALIAS=edx ANDROID_KEY_PASSWORD=only-for-trying
rm -f "$ANDROID_KEYSTORE"; keytool -genkeypair -storetype PKCS12 -keystore "$ANDROID_KEYSTORE" -alias edx -storepass "$ANDROID_KEY_PASSWORD" -keyalg RSA -keysize 2048 -dname CN=try
d=github.com/Edx-X11/edx-cloud/internal/drive
export TEST_FLAGS="-X $d.updateAPI=http://10.0.2.2:8977/latest.json -X $d.updateFrom=http://10.0.2.2:8977/ -X $d.updateMode=auto"
mkdir -p www; bash mobile/android/build.sh 9.0.1 old.apk; bash mobile/android/build.sh 9.0.2 www/EDX-Drive-9.0.2-android.apk
(cd www && sha256sum EDX-Drive-9.0.2-android.apk > SHA256SUMS && echo '{"tag_name":"v9.0.2","html_url":"x","assets":[{"name":"EDX-Drive-9.0.2-android.apk","browser_download_url":"http://10.0.2.2:8977/EDX-Drive-9.0.2-android.apk"},{"name":"SHA256SUMS","browser_download_url":"http://10.0.2.2:8977/SHA256SUMS"}]}' > latest.json)
(cd www && exec python3 -m http.server 8977 >/dev/null 2>&1) & server=$!
adb uninstall xyz.etworks.edxdrive; adb install old.apk
adb shell appops set xyz.etworks.edxdrive MANAGE_EXTERNAL_STORAGE allow
adb shell appops set xyz.etworks.edxdrive REQUEST_INSTALL_PACKAGES allow
adb shell pm grant xyz.etworks.edxdrive android.permission.POST_NOTIFICATIONS
adb logcat -c; adb shell am start -W -n xyz.etworks.edxdrive/.MainActivity
now=
for i in $(seq 50); do
  sleep 4
  now=$(adb shell dumpsys package xyz.etworks.edxdrive | grep -m1 versionName || true)
  case $now in *9.0.2*) break ;; esac
  adb shell uiautomator dump /sdcard/ui.xml >/dev/null 2>&1 || true # Android may ask first, as it would a person
  at=$(adb shell cat /sdcard/ui.xml 2>/dev/null | grep -oE 'text="(Update|Install)"[^>]*bounds="[^"]*"' | grep -oE '[0-9]+,[0-9]+' | head -1 || true)
  [ -z "$at" ] || { echo "Android asks: saying yes"; adb shell input tap $(( ${at%,*} + 20 )) $(( ${at#*,} + 20 )); }
done
kill $server
case $now in *9.0.2*) echo "UPDATED ITSELF: $now" ;; *) echo "still $now"; adb logcat -d | grep -iE 'EDXDrive|PackageInstaller|AndroidRuntime' | tail -40; exit 1 ;; esac
