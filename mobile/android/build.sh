#!/bin/bash
# Builds EDX Drive for Android with the SDK's own tools: no Gradle, nothing downloaded.
# Needs ANDROID_HOME (platform 34 or later, build-tools), an NDK, Go and a JDK.
#   mobile/android/build.sh VERSION OUT.apk
# ABIS (such as x86_64) builds for fewer kinds of phone; TEST_FLAGS is for try.sh.
# Signs with ANDROID_KEYSTORE (a file), ANDROID_KEY_ALIAS and ANDROID_KEY_PASSWORD, or a throwaway key without them.
set -euo pipefail
version=${1:?version} out=$(realpath -m "${2:?output}")
cd "$(dirname "$0")"
root=$(realpath ../..)
sdk=${ANDROID_HOME:?set ANDROID_HOME}
steady=; [ -n "${ANDROID_KEYSTORE:-}" ] && steady=yes
tools=$(ls -d "$sdk"/build-tools/*/ | grep -E '/[0-9.]+/$' | sort -V | tail -1)
platform=$(ls -d "$sdk"/platforms/android-[0-9]* | grep -E 'android-[0-9]+$' | sort -V | tail -1)
ndk=${ANDROID_NDK_LATEST_HOME:-${ANDROID_NDK_HOME:-$(ls -d "$sdk"/ndk/* | sort -V | tail -1)}}
clang=$(ls -d "$ndk"/toolchains/llvm/prebuilt/*/bin | head -1)
echo "tools $tools, platform $platform, ndk $ndk"
w=$(mktemp -d); trap 'rm -rf "$w"' EXIT
mkdir -p "$w"/{classes,dex,gen}

for a in arm64:arm64-v8a:aarch64-linux-android29 arm:armeabi-v7a:armv7a-linux-androideabi29 amd64:x86_64:x86_64-linux-android29; do
  IFS=: read -r arch abi target <<< "$a"
  case ",${ABIS:-$abi}," in *",$abi,"*) ;; *) continue ;; esac
  mkdir -p "$w/apk/lib/$abi"
  # with C, so that names are looked up the phone's way
  (cd "$root" && CC="$clang/$target-clang" CGO_ENABLED=1 GOOS=android GOARCH=$arch GOARM=7 go build -trimpath -buildmode=pie \
    -ldflags "-s -w -X github.com/Edx-X11/edx-cloud/internal/drive.Version=$version -X github.com/Edx-X11/edx-cloud/internal/drive.AndroidKey=$steady ${TEST_FLAGS:-} -extldflags=-Wl,-z,max-page-size=16384" -o "$w/apk/lib/$abi/libedxdrive.so" ./cmd/edx-drive)
done

# 1.2.345 becomes 1020345: always going up
IFS=. read -r a b c <<< "${version%%-*}"
code=$(( ${a:-0} * 1000000 + ${b:-0} * 1000 * 10 + ${c:-0} ))
[ "$code" -gt 0 ] || code=1
"$tools/aapt2" compile --dir res -o "$w/res.zip"
"$tools/aapt2" link -I "$platform/android.jar" --manifest AndroidManifest.xml --java "$w/gen" --min-sdk-version 29 --target-sdk-version 34 \
  --version-code "$code" --version-name "$version" -o "$w/base.apk" "$w/res.zip"
javac -Xlint:-options -source 11 -target 11 -encoding UTF-8 -classpath "$platform/android.jar" -d "$w/classes" $(find src "$w/gen" -name '*.java')
"$tools/d8" --release --min-api 29 --lib "$platform/android.jar" --output "$w/dex" $(find "$w/classes" -name '*.class')
cp "$w/dex/classes.dex" "$w/apk/"
cp "$w/base.apk" "$w/all.apk"
(cd "$w/apk" && zip -qr "$w/all.apk" classes.dex lib)
"$tools/zipalign" -f -p 4 "$w/all.apk" "$w/aligned.apk"

if [ -n "${ANDROID_KEYSTORE:-}" ]; then
  key=$ANDROID_KEYSTORE alias=${ANDROID_KEY_ALIAS:?} pass=${ANDROID_KEY_PASSWORD:?}
else
  echo "No key given: signing with a throwaway one. Phones will want the old app removed before a new one goes on."
  key=$w/key.jks alias=edx pass=throwaway
  keytool -genkeypair -keystore "$key" -alias $alias -storepass $pass -keypass $pass -keyalg RSA -keysize 3072 -validity 10000 -dname "CN=EDX Drive (test key)" 2>/dev/null
fi
mkdir -p "$(dirname "$out")"
KEYPASS=$pass "$tools/apksigner" sign --ks "$key" --ks-key-alias "$alias" --ks-pass env:KEYPASS --key-pass env:KEYPASS --out "$out" "$w/aligned.apk"
"$tools/apksigner" verify --verbose "$out" | head -5
ls -l "$out"
