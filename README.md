<p align="center"><img src="internal/drive/web/icon-192.png" alt="" width="96"></p>

<h1 align="center">EDX Drive</h1>

<p align="center">Your files, on all your devices, from your own computer.<br>
A file manager, storage manager and personal cloud for Windows, macOS, Linux, FreeBSD, Android and iPhone, themed with <a href="https://github.com/Edx-X11/E_DX-Rose">E_DX Rose</a>.</p>

<p align="center">
<a href="https://github.com/Edx-X11/edx-cloud/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/Edx-X11/edx-cloud?style=for-the-badge&labelColor=160c12&color=e7a3ad&label=download"></a>
<a href="https://github.com/Edx-X11/edx-cloud/actions/workflows/ci.yml"><img alt="Build" src="https://img.shields.io/github/actions/workflow/status/Edx-X11/edx-cloud/ci.yml?branch=main&style=for-the-badge&labelColor=160c12&color=8fd6a5&label=build"></a>
<a href="https://edx-x11.github.io/edx-cloud/"><img alt="Website" src="https://img.shields.io/badge/website-open-e7a3ad?style=for-the-badge&labelColor=160c12"></a>
<a href="https://github.com/Edx-X11/edx-cloud/wiki"><img alt="Wiki" src="https://img.shields.io/badge/wiki-read%20me-f3c1c9?style=for-the-badge&labelColor=160c12"></a>
</p>

![EDX Drive showing a folder of photos](site/static/img/photos.jpg)

## Download

From **[Releases](https://github.com/Edx-X11/edx-cloud/releases/latest)**. It's one small program with nothing else to install.

| System | File | How |
|---|---|---|
| Windows 10 and 11 | `EDX-Drive-…-windows-x64.zip` | Unzip it and open `EDX Drive.exe` |
| Mac, any kind | `EDX-Drive-…-mac.dmg` | Drag EDX Drive to Applications |
| Debian, Ubuntu, Mint | `edx-drive_…_amd64.deb` | `sudo apt install ./edx-drive_…_amd64.deb` |
| Other Linux, Raspberry Pi | `EDX-Drive-…-linux-….tar.gz` | Unpack it and run `./edx-drive` |
| FreeBSD | `EDX-Drive-…-freebsd-….tar.gz` | Unpack it and run `./edx-drive` |
| Android 10 and later | `EDX-Drive-…-android.apk` | Open it on the phone |
| iPhone and iPad | `EDX-Drive-…-ios-unsigned.ipa` | Put it on with AltStore or Sideloadly, which sign it |

Windows and macOS ask before opening it the first time: [what to click](https://github.com/Edx-X11/edx-cloud/wiki/Installing).

## What it does

- **Files:** upload, move, rename, search, preview and edit, across folders, USB disks, clouds and other computers. Deleted and replaced files wait in a bin for 30 days.
- **Storage:** what fills a disk, the biggest files, and exact duplicates.
- **Nearby:** your devices find each other and send files straight across. Trust one and it needn't ask. Works with the LocalSend app too.
- **Codes:** `edx-drive send photo.jpg`, then `edx-drive receive 42-amber-otter` on the other device, or the same on the page.
- **Links:** with a password, an end date or a number of downloads, or as a drop box.
- **Sync and backup:** two-way or one-way, on a schedule, between any two places.
- **Clouds:** the folders OneDrive, Google Drive, Dropbox and iCloud Drive keep, or the first three directly.
- **Network drives:** finds and opens a NAS or Windows share, WebDAV, FTP and other EDX Drives, and is a WebDAV and FTP server itself.
- **In Explorer and Finder:** all of it as one ordinary drive on your computer.
- **From anywhere:** asks your router for a port over HTTPS, only when you switch it on.
- **People:** invite someone with a QR code, choose what they see, and add two-step sign-in with Google Authenticator, app passwords and an activity log.
- **Updates:** keeps itself up to date on Windows, macOS, Linux, FreeBSD and Android, and through AltStore on iPhone.

![Two sync jobs](site/static/img/sync.jpg)

## What it can't do

- Get through a provider that shares one address between homes. [What to do then](https://github.com/Edx-X11/edx-cloud/wiki/From-Anywhere).
- Run in the background on an iPhone: Apple doesn't allow it.
- Sign in to a cloud directly without an app ID of your own, which is free. [How](https://github.com/Edx-X11/edx-cloud/wiki/Cloud-Drives).
- SFTP, yet.

It's new, and nobody has audited it from outside. Keep a backup. [How it protects you, and where it doesn't](https://github.com/Edx-X11/edx-cloud/wiki/Security).

## Building

```
go test ./...
go run ./cmd/edx-drive
```

Go 1.25 or later, with no other libraries. [More](https://github.com/Edx-X11/edx-cloud/wiki/Building).

MIT licence. The fonts have their own [open licences](internal/drive/web/fonts).
