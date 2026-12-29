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
