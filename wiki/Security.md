## How it starts

Closed. Until you make a password, only the computer it runs on can use it. Reaching it from the internet, FTP and unencrypted FTP are each off until you switch them on.

## People

**Settings → People.** An **admin** can do everything, including open any folder on the computer, so make few of them. Anyone else sees only the locations you give them, to look at or to change.

Changing someone's password signs them out everywhere.

## Two-step sign-in and app passwords

In **Settings**, signed in with your name (not as the computer's owner), turn on two-step sign-in and scan the code with an authenticator app. Keep the eight spare codes somewhere safe.

WebDAV and FTP programs can't ask for a second step, so they need an **app password**. Each can be removed by itself, and none of them work on the sign-in page.

Lost your phone and the codes? At the computer itself, go to **Settings → People → Change** and turn it off.

## Activity

**Settings → Activity** shows who signed in, what was shared and deleted, and failed tries.

## What protects what

- Everything between devices uses TLS 1.2 or later. The drive makes its own certificate, or uses yours.
- Passwords are kept only as salted PBKDF2 hashes with 600,000 rounds. After five wrong tries an address has to wait, longer each time.
- Files can't run as part of the page: HTML and SVG files that you or others put in the drive are shown safely or downloaded.
- No name or link in a location can lead outside it.
- The settings folder can't be opened through EDX Drive, even if it's inside a location.

## What doesn't

- **The settings folder is as private as your user account.** It holds the keys to cloud accounts and the passwords for network drives, because EDX Drive needs them to connect. Anyone who can sign in to the computer as you can read them.
- Files aren't encrypted on the disk. Use BitLocker, FileVault or LUKS for that.
- Nobody has audited it from outside. It's young: keep a backup.

Found a hole? Please [report it privately](https://github.com/Edx-X11/edx-cloud/security/advisories/new).

## Where settings are

| System | Folder |
|---|---|
| Windows | `%AppData%\EDX Drive` |
| macOS | `~/Library/Application Support/EDX Drive` |
| Linux, FreeBSD | `~/.config/edx-drive` |
