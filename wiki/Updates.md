**Settings → Updates.** EDX Drive looks on GitHub once a day for a newer version. Nothing about you is sent. Choose:

- **By themselves:** fetched, checked and started when nothing is being sent.
- **Tell me:** it says when there's one, and you press the button.
- **Don't look.**

Version 2.0.0 is the finished EDX Drive. The numbers after it, 2.0.1 and on, are fixes, security ones among them, so it's worth having them.

| System | How it updates |
|---|---|
| Windows, Linux (`.tar.gz`), FreeBSD | replaces itself and starts again. The page comes back by itself |
| Mac | the same, for the app in Applications |
| Linux (`.deb`) | says when there's one. Fetch the new `.deb` and install it |
| Android | fetches it and hands it to Android, which may ask the first time |
| iPhone and iPad | through AltStore or SideStore, below |

A download that doesn't match its checksum, or a new version that won't start, is thrown away and nothing changes.

## Android

Updating only works between releases signed with the same key. If the app says it can't replace itself, that release wasn't: get the new `.apk` from [Releases](https://github.com/Edx-X11/edx-cloud/releases/latest) and remove the old app first.

## iPhone and iPad

Apple doesn't let an app replace itself. AltStore and SideStore do it instead, and also renew the app each week:

1. Set up [AltStore](https://altstore.io/) (it needs AltServer running on a computer on the same Wi-Fi) or [SideStore](https://sidestore.io/) (which doesn't, once it's set up).
2. In **Sources**, choose **+** and add:

   ```
   https://edx-x11.github.io/edx-cloud/altstore.json
   ```
3. Install EDX Drive from there. New versions appear under **My Apps → Updates**.
