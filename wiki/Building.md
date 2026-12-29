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

Android only updates an app from one signed with the same key. That takes one secret, once:

1. Make up a long password, at least 20 characters, and keep a copy somewhere safe. A password manager's is best.
2. In the repository, go to **Settings → Secrets and variables → Actions → New repository secret**. The name is `ANDROID_KEY_PASSWORD`, and the secret is that password.

The next release makes a key and keeps it in the repository as `packaging/android-key.enc`, encrypted with the password. **Lose the password, or change it, and phones have to remove the app before the next update.**

Without the secret, each release is signed with a throwaway key.

## Version numbers

`VERSION` holds the first two numbers, such as `2.0`. The first release in it is `2.0.0` and each one after adds one.
