There are two ways to use a cloud in EDX Drive.

## 1. The folder its own app keeps (simplest)

If OneDrive, Google Drive, Dropbox or iCloud Drive is set up on the computer, choose **+** beside Locations. Its folder is listed: choose **Add**.

It's an ordinary folder, and the service's own app does the syncing. This is the only way to use **iCloud Drive**, because Apple has no way in for other apps.

## 2. Signing in directly

Google Drive, OneDrive and Dropbox can be used without their app. Each asks every program to be registered. It's free, you do it once, and the app ID belongs to you.

Do this on the computer EDX Drive runs on.

### Google Drive

1. Go to [console.cloud.google.com](https://console.cloud.google.com/) and make a project.
2. **APIs & Services → Library**: find **Google Drive API** and enable it.
3. **OAuth consent screen**: choose External, give it a name and your email, and add yourself under **Test users**.
4. **Credentials → Create credentials → OAuth client ID**, type **Desktop app**.
5. Copy the client ID and secret into EDX Drive.

While the app is in testing, Google asks you to sign in again every seven days.

### OneDrive

1. Go to [entra.microsoft.com](https://entra.microsoft.com/) → **App registrations → New registration**.
2. For accounts, choose the one that includes **personal Microsoft accounts**.
3. **Authentication → Add a platform → Mobile and desktop applications**, with the address `http://localhost`.
4. Turn on **Allow public client flows**.
5. Copy the **Application (client) ID**. There's no secret.

### Dropbox

1. Go to [dropbox.com/developers/apps](https://www.dropbox.com/developers/apps) → **Create app**, **Scoped access**, **Full Dropbox**.
2. **Permissions**: tick `files.metadata.read`, `files.metadata.write`, `files.content.read` and `files.content.write`, then Submit.
3. **Settings → Redirect URIs**: add `http://localhost:53684/`.
4. Copy the **App key**. There's no need for the secret.

EDX Drive never sees your password. It keeps a key to the account in its settings folder, which only you can read. To disconnect, remove the location, and remove the app in the service's own security settings.

## Limits

- Direct accounts have been tested against stand-ins for these services. If yours misbehaves, please [report it](https://github.com/Edx-X11/edx-cloud/issues).
- Google's own documents (Docs, Sheets) aren't files, so they can't be downloaded this way.
- Storage counting and search work on folders, not direct accounts.
