#!/bin/bash
# Builds EDX Drive for iPhone and iPad on a Mac with Xcode and Go. No Xcode project is needed.
#   mobile/ios/build.sh VERSION OUT.ipa          for devices: not signed, so a sideloading app has to sign it
#   mobile/ios/build.sh VERSION OUT.app sim      for the simulator
set -euo pipefail
cd "$(dirname "$0")"
version=${1:?version} out=${2:?output} root=$(cd ../.. && pwd)
case $out in /*) ;; *) out=$OLDPWD/$out ;; esac
sdk=iphoneos target=arm64-apple-ios15.0
[ "${3:-}" = sim ] && sdk=iphonesimulator target=arm64-apple-ios15.0-simulator
sys=$(xcrun --sdk $sdk --show-sdk-path)
w=$(mktemp -d); trap 'rm -rf "$w"' EXIT
app="$w/Payload/EDXDrive.app"; mkdir -p "$app"
(cd "$root" && CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="$(xcrun --sdk $sdk -f clang)" CGO_CFLAGS="-isysroot $sys -target $target" CGO_LDFLAGS="-isysroot $sys -target $target" \
  go build -trimpath -buildmode=c-archive -ldflags "-s -w -X github.com/Edx-X11/edx-cloud/internal/drive.Version=$version" -o "$w/libedxdrive.a" ./cmd/edx-drive-ios)
xcrun --sdk $sdk swiftc -O -parse-as-library -target $target -sdk "$sys" -import-objc-header EDXDrive.h App.swift "$w/libedxdrive.a" \
  -framework UIKit -framework WebKit -framework Security -framework CoreFoundation -lresolv -o "$app/EDXDrive"
cp Info.plist Icon-*.png "$app/"
printf APPL???? > "$app/PkgInfo"
plutil -replace CFBundleShortVersionString -string "${version%%-*}" "$app/Info.plist"
plutil -replace CFBundleVersion -string "${version%%-*}" "$app/Info.plist"
platform=iPhoneOS; [ $sdk = iphonesimulator ] && platform=iPhoneSimulator
plutil -insert CFBundleSupportedPlatforms -json "[\"$platform\"]" "$app/Info.plist"
plutil -convert binary1 "$app/Info.plist"
mkdir -p "$(dirname "$out")"
if [ "${3:-}" = sim ]; then
  codesign -s - "$app"; rm -rf "$out"; cp -R "$app" "$out"
else
  rm -f "$out"; (cd "$w" && zip -qry "$out" Payload)
fi
ls -ld "$out"
