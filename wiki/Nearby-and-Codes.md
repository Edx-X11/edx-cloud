Three ways to get files to another device. All of them go straight from one to the other.

## To a device nearby

EDX Drives on the same network find each other. Choose files, then **Send to a device**, and pick it. The person there is asked first, and the files go in their **Received** folder.

**Always accept files from this device** saves being asked again. The device is remembered by its key, not its name, so another can't pretend to be it. Take it back in **Settings → Nearby**.

You can also send a message, or choose **Open its files** to add the other drive as a location.

If a device doesn't show, choose **Look**. Some networks, guest Wi-Fi especially, stop devices seeing each other. Then type its address, or use a link.

## With a code

Choose files, then **Send to a device → Make a code**. On the other device, open **Nearby and codes** and type the code, such as `42-amber-otter`.

- A code works once, for 30 minutes.
- Nobody listening on the network can work out the code, and after five wrong tries it stops working.
- If the sender is on another network, the receiver opens **The sender is on another network** and gives the sender's address. That only works if the sender can be [reached from outside](From-Anywhere). There's no server in the middle to pass files on.

From a terminal: `edx-drive send photo.jpg` and `edx-drive receive 42-amber-otter`.

These codes look like Magic Wormhole's, but the two don't work together.

## With the LocalSend app

EDX Drive can also swap files with [LocalSend](https://localsend.org/) on phones and computers. LocalSend devices show in the same list, marked "with LocalSend". Switch it off in **Settings → Nearby**.

- Only one program can use LocalSend's port, so close the LocalSend app on the same computer.
- LocalSend senders don't prove who they are, so they can't be marked as always accepted.
