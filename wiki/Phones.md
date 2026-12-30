You don't need an app to use a drive that's running elsewhere: open its address in the phone's browser, and add it to your home screen. The apps are for making the phone a drive itself.

## Android

Android 10 or later.

1. Download `EDX-Drive-…-android.apk` on the phone and open it. Android asks you to allow installs from your browser.
2. It asks to use the phone's files. Allow it to manage everything on the phone, or let it keep a folder of its own.
3. Allow notifications: the one saying **EDX Drive is on** is how you turn it off.

It keeps running when you leave it, so other devices can reach the phone. Some phones stop apps to save battery: set EDX Drive to **Unrestricted** in the phone's battery settings.

In any other app, **Share → EDX Drive** copies files in.

It can keep itself up to date: see [Updates](Updates).

### Keep the phone's files in step

1. On your computer, open EDX Drive and make a password in **Settings** if you haven't.
2. On the phone, go to **Places → Sync and backup → Sync this phone**.
3. Choose your computer, sign in to it, and tick what to sync: the camera, pictures, documents, or everything.

- **Backup** copies new and changed files and never deletes. **Two-way sync** keeps both sides the same.
- Photos keep their dates.
- It waits for Wi-Fi unless you allow mobile data.
- Allow **Keep syncing in the background** when it asks. Without that, Android pauses it while the screen is off. Even with it, a sleeping phone may take 15 minutes or so to notice a new file.
- Android keeps `Android/data` and `Android/obb` closed to every app, so other apps' private data can't be synced.

Said no to all files at first? **Sync and backup → Allow all files** asks again.

### If it stops by itself

EDX Drive starts again and tells you next time you open it, with a report you can read and send.

## iPhone and iPad

iOS 15 or later. The `.ipa` isn't signed, because that takes a paid Apple developer account, so iOS won't open it by itself. A sideloading app signs it with your own Apple ID:

- [AltStore](https://altstore.io/) or [Sideloadly](https://sideloadly.io/). With a free Apple ID it has to be refreshed every seven days, which AltStore can do by itself.

With AltStore or SideStore, add EDX Drive's source and new versions come by themselves too: see [Updates](Updates).

What Apple doesn't allow:

- **Running in the background.** Other devices can reach the iPhone only while EDX Drive is open on it.
- **Hearing other devices' hellos.** Choose **Look** in Nearby and it asks each address instead.

Files are in the Files app too, under **On My iPhone → EDX Drive**.
