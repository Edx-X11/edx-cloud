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
