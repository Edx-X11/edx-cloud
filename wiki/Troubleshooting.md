**Another device can't open the address.** Check they're on the same network, and not a guest one. Then the firewall: allow TCP 8443 on private networks. On Windows, look for EDX Drive under **Allow an app through Windows Firewall**.

**The browser says the connection isn't private.** The drive made its own certificate. See [Getting started](Getting-Started).

**"Too many wrong passwords."** Wait. The first wait is five seconds and it doubles, up to 15 minutes. At the computer itself you never need the password.

**I've forgotten my password.** On the computer, open EDX Drive and change it in **Settings → People**. With no screen, stop it and run `edx-drive password NAME`.

**Devices don't show in Nearby.** Choose **Look**. A VPN on either device often hides it. The firewall needs UDP 53427 too.

**A location says "Not connected".** Its disk or server isn't there. Plug it in and open the location again.

**LocalSend devices can't reach it.** Close the LocalSend app on the same computer: only one program can have its port.

**Port 8443 is taken.** EDX Drive uses the next free one and shows it in Settings. Choose another under **Settings → Port**, then restart it.

**A film won't play.** Browsers play some kinds of film and not others: MP4 with H.264 is safest. Download it and use VLC for the rest.

**It won't start: "config.json can't be read".** The settings file is damaged. Move it out of the [settings folder](Security) to start afresh. Your files aren't touched.

Still stuck? [Open an issue](https://github.com/Edx-X11/edx-cloud/issues) with your version and system.
