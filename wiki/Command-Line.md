On Windows, use `edx-drive-cli.exe`. On a Mac, `"/Applications/EDX Drive.app/Contents/MacOS/edx-drive"`.

| Command | What it does |
|---|---|
| `edx-drive` | start, and open it in the browser |
| `edx-drive serve` | start without opening a browser |
| `edx-drive password NAME` | make or change a password while it's stopped |
| `edx-drive send FILE...` | send files or folders, showing a code |
| `edx-drive receive CODE` | receive them into this folder |
| `edx-drive version` | which version this is |

Options for starting:

| Option | |
|---|---|
| `--data FOLDER` | where settings are kept |
| `--files FOLDER` | the first location, if there are none yet |
| `--port N` | the port for other devices, 8443 unless you say |
| `--local` | this computer only: nothing on the network |

For `receive`: `--to FOLDER`, `--from ADDRESS` for a sender on another network, and `--yes` to not be asked.

`send` and `receive` work without EDX Drive running, and need no setup.
