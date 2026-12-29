On a computer with no screen, make a password and start it:

```
edx-drive password maddie
edx-drive serve
```

Then open `https://its-address:8443` from another device.

## Linux, with systemd

The `.deb` has a service for your own user:

```
systemctl --user enable --now edx-drive
sudo loginctl enable-linger $USER    # so it runs when you're not signed in
```

From the `.tar.gz`, put `edx-drive` in `/usr/bin` and `edx-drive.service` in `~/.config/systemd/user/` first.

## FreeBSD

```
install -m 755 edx-drive /usr/local/bin/
install -m 755 edx-drive.rc /usr/local/etc/rc.d/edx_drive
sysrc edx_drive_enable=YES edx_drive_runas=maddie
service edx_drive start
```

Settings are in `/var/db/edx-drive`. To make a password, stop it, run `su -m maddie -c 'edx-drive password --data /var/db/edx-drive maddie'` and start it again.

## Behind another web server

Prefer giving EDX Drive its own port. If it has to sit behind nginx or Caddy, pass on to `https://127.0.0.1:8443`, allow long uploads, and don't buffer. All visitors then look like one address, so wrong passwords from one slow down everyone.
