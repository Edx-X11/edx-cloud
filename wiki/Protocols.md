For anyone who wants to write something that talks to EDX Drive.

## Nearby

**Finding.** Devices send JSON to UDP multicast `239.255.42.99:53427`:

```json
{"edx":"hello","id":"…","name":"Desk PC","system":"Linux","kind":"computer","port":8443}
```

`id` is the SHA-256, in hex, of the public key (SPKI) in the device's own certificate. Hearing a `hello`, a device calls the sender's port, or answers with the same thing as `"hi"`.

**Talking.** TLS 1.3 to the device's port, with the server name `nearby.edx-drive.internal`. Both sides show their own certificate, and each checks the other's `id` against its key.

| Request | |
|---|---|
| `POST /n/hello` | my card, for yours |
| `POST /n/offer` | `{"from":card,"files":[{"name","size"}],"text":"","pin":""}`. Answered when the person decides: `{"ticket":"…"}`, 401 for a PIN, 403 for no |
| `PUT /n/file/{ticket}/{number}` | one file, with its exact length. 503 means try again |
| `POST /n/stop/{ticket}` | give up |

## Codes

`42-amber-otter`: the number finds the sender, the words prove both sides know the code. The words are never sent.

The receiver asks the multicast group `{"edx":"find","n":42}` and is answered `{"edx":"here","n":42,"port":8443}`. Over HTTPS, `POST /x/meet` then carries SPAKE2 on P-256, with the fingerprint of the certificate each side sees mixed in, so somebody in between is noticed. `POST /x/list`, `GET /x/file` and `POST /x/done` each carry a proof made with the agreed key.

## Everything else

- **WebDAV** at `/dav/`, with each location as a folder. Basic sign-in, class 1 and 2. Locks are given but not enforced.
- **FTP** with explicit TLS, passive mode only.
- **LocalSend** protocol 2.1.
