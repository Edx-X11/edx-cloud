EDX Drive is written in Go with nothing but Go's own library. The page is plain JavaScript and CSS, built into the program.

```
git clone https://github.com/Edx-X11/edx-cloud
cd edx-cloud
go test ./...
go run ./cmd/edx-drive --data /tmp/drive --files /tmp/files
```

You need Go 1.25 or later.

| Folder | |
|---|---|
| `cmd/edx-drive` | the program and its command line |
| `cmd/edx-drive-ios` | the same, as a library for the iPhone app |
| `internal/drive` | locations, people, links, sync, the web server, WebDAV and FTP |
| `internal/drive/web` | the page |
| `internal/nearby` | finding devices and sending to them |
| `internal/localsend` | the bridge to the LocalSend app |
| `internal/pake` | codes |
| `internal/cloud`, `internal/netdrive` | other people's drives |
| `internal/nat` | asking the router for a port |
| `mobile` | the Android and iPhone apps |

**Android:** `mobile/android/build.sh 1.0.0 drive.apk`, with the Android SDK and NDK. No Gradle.

**iPhone:** `mobile/ios/build.sh 1.0.0 drive.ipa`, on a Mac with Xcode. No Xcode project.

Every push to `main` that changes the program is tested on Windows, macOS, Linux and FreeBSD, opened on an Android emulator and an iPhone simulator, and released.

## Signing the Android app

Without a key of your own, each release is signed with a new throwaway one, and phones ask for the old app to be removed first. To fix that once, make a key and keep a copy safe:

```
keytool -genkeypair -keystore edx.jks -alias edx -keyalg RSA -keysize 3072 -validity 10000
base64 -w0 edx.jks
```

In the repository's **Settings → Secrets and variables → Actions**, add `ANDROID_KEYSTORE_BASE64` with that text and `ANDROID_KEY_PASSWORD` with the password.
