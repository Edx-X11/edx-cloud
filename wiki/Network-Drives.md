## Seeing it all in Explorer or Finder

**Settings → In File Explorer** (or **In Finder**) shows everything in EDX Drive as an ordinary drive on that computer: your folders, clouds, NAS and other EDX Drives, in any program. It comes back each time EDX Drive starts, so turn on **Start with this computer** too.

- **Windows:** it gets a drive letter. Windows' own WebDAV stops at files over about 50 MB. To raise that to 4 GB, open Terminal **as administrator** and run:

  ```
  reg add HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters /v FileSizeLimitInBytes /t REG_DWORD /d 4294967295 /f
  net stop webclient & net start webclient
  ```

  EDX Drive's own page has no such limit.
- **Mac:** it's a disk in Finder.
- **Linux:** it needs a desktop with GVfs, such as GNOME, Cinnamon or Xfce.

Only programs on that computer, running as you, can reach it.

## A NAS or another Windows computer

Choose **+** beside Locations, then **Network drive**. EDX Drive looks for drives that announce themselves, which most NAS boxes, Macs and Linux computers do. Choose **Connect**, or type the address yourself.

For **shared folders** (SMB), type `\\nas\photos` with your name on the NAS. Windows is given the password and signed in again whenever it needs to be. On a Mac, Finder asks for it and can keep it in the keychain. On Linux, connect it in your file manager first, and it's then listed when you add a location.

## Opening a drive over the web (WebDAV) or FTP

In the same place, choose **WebDAV or FTP**.

| What | Address |
|---|---|
| Another EDX Drive | `https://192.168.1.20:8443/dav/`, or **Nearby → Open its files** |
| Nextcloud | `https://cloud.example.com/remote.php/dav/files/NAME/` |
| Synology, QNAP, others with WebDAV | see the NAS's WebDAV settings, often `https://nas.local:5006/` |
| FTP with encryption | `ftp://nas.local/` (it asks for encryption) or `ftps://nas.local/` |

The first time, if nobody vouches for the server's certificate, EDX Drive shows its fingerprint and asks. It's remembered, and you're told if it ever changes. A server with no encryption at all needs you to agree.

**SFTP** isn't supported yet.

Network drives have no bin: deleting is for good, and EDX Drive asks first.

## Opening EDX Drive as a drive (WebDAV)

The address is in **Settings → On your other devices**: `https://…:8443/dav/`. Use your name and password, or an [app password](Security) if you have two-step sign-in.

- **Mac:** Finder → Go → Connect to Server.
- **Linux:** Files → Other Locations, with `davs://` in place of `https://`.
- **Windows:** This PC → Map network drive. Windows refuses certificates it doesn't know, so install the drive's certificate or use your own. WinSCP and Cyberduck are easier.
- **Phones:** most file managers can add a WebDAV server.

## Letting older devices in (FTP)

For cameras, scanners, TVs and older programs, turn on **Settings → FTP**.

- The address is `ftp://` and the computer's address, port 2121. Choose **FTP over TLS (explicit)** and passive mode.
- It only answers your own network, whatever your router does.
- Many scanners can't encrypt. **Allow it without encryption** lets them in, but anyone on the network could read the password. Make the scanner a person of its own who can only see one location.
