## Opening a drive on another computer

Choose **+** beside Locations, then **Network drive**.

| What | Address |
|---|---|
| Another EDX Drive | `https://192.168.1.20:8443/dav/`, or **Nearby → Open its files** |
| Nextcloud | `https://cloud.example.com/remote.php/dav/files/NAME/` |
| Synology, QNAP, others with WebDAV | see the NAS's WebDAV settings, often `https://nas.local:5006/` |
| FTP with encryption | `ftp://nas.local/` (it asks for encryption) or `ftps://nas.local/` |

The first time, if nobody vouches for the server's certificate, EDX Drive shows its fingerprint and asks. It's remembered, and you're told if it ever changes. A server with no encryption at all needs you to agree.

**Windows and Samba shares:** connect the share in Windows, macOS or Linux first, and it's then listed when you add a location. On Windows you can choose **Folder** and type `\\server\share`.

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
