Get the newest version from [Releases](https://github.com/Edx-X11/edx-cloud/releases/latest). It's one program with nothing else to install.

## Windows

1. Download `EDX-Drive-…-windows-x64.zip` and unzip it somewhere it can stay.
2. Open **EDX Drive.exe**. If Windows says it protected your PC, choose **More info**, then **Run anyway**: it says that about any program without a paid certificate.
3. If Windows Firewall asks, allow **private networks**. Without that, your other devices can't reach it.

Your browser opens with your files. There's no other window. To stop it: **Settings → Turn off EDX Drive**.

It keeps itself up to date if you let it: see [Updates](Updates).

`edx-drive-cli.exe` in the same folder is for the [command line](Command-Line).

## Mac

1. Download `EDX-Drive-…-mac.dmg`, open it and drag **EDX Drive** to **Applications**. It works on Apple silicon and Intel, macOS 12 or later.
2. Open it. The first time, macOS refuses because it isn't from a paid developer account. Go to **System Settings → Privacy & Security**, scroll down and choose **Open Anyway**.
3. If macOS asks about devices on your local network, allow it.

It has no Dock icon: its page in your browser is all there is. To stop it: **Settings → Turn off EDX Drive**.

## Linux

Debian, Ubuntu, Mint and Raspberry Pi OS:

```
sudo apt install ./edx-drive_*_amd64.deb
```

Use the `_arm64.deb` file on a 64-bit Raspberry Pi and `_armhf.deb` on a 32-bit one. Then open **EDX Drive** from your menu, or run `edx-drive`.

Anything else: unpack the `.tar.gz` and run `./edx-drive`.

If you have a firewall, open TCP 8443 and UDP 53427 to your own network. For the LocalSend app too, TCP and UDP 53317.

## FreeBSD

Unpack the `.tar.gz` and run `./edx-drive`. To run it as a service, see [Servers and NAS](Servers).

## Android and iPhone

See [Phones](Phones).

## Checking a download

Each release has a `SHA256SUMS` file. With it in the same folder: `sha256sum -c SHA256SUMS --ignore-missing`.
