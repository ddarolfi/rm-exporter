# rm-exporter (SSH fork)

> Fork of [chopikus/rm-exporter](https://github.com/chopikus/rm-exporter) that talks to the tablet
> over **SSH instead of the USB web interface**, so exports work over Wi-Fi with no cable plugged in.

https://github.com/user-attachments/assets/0996b7c3-85a7-45ea-90d7-cfabd989c5dc

As you might know, reMarkable supports exporting notes locally through the USB connection.

Unfortunately, the default local export has a few flaws:
  * Large notes (10MB+) often can't be exported, **the UI doesn't wait for long enough for a note to download**;
  * Downloading a folder is not possible; only notes one-by-one.

This tool aims to fix those problems.

## Features
* Connects over **SSH** (Wi-Fi, Ethernet, USB gadget networking or a tunnel) — no USB cable, and the
  tablet's web interface is never exposed on the network;
* Still supports the original USB web interface mode;
* Supports exporting as many folders & notes as you want;
* Can download both .pdf and .rmdoc;
* Retries the download **from the last failed note**;
* Waits for large notes long enough (the timeout can be specified);
* Doesn't require reMarkable account or internet connection;
* Works with out of the box reMarkable software;
* Has a nice GUI, plus a headless CLI (`cmd/rm-export`).

## Usage
Releases for Windows/MacOS/Linux are available on the 'Releases' tab of the repository.

The tool is built with [wailsv2](https://github.com/wailsapp/wails). The UI is implemented in Typescript/Svelte, file downloading itself is done in Golang.

### SSH mode

The tablet only renders PDFs and packs `.rmdoc` archives inside its own `xochitl` process, which
exposes them through a small local HTTP server. This fork keeps using that API but reaches it through
an SSH session: every HTTP request is carried inside an SSH `direct-tcpip` channel, so no TCP port of
the tablet is reachable from your computer and no cable is involved.

What you need on the tablet:
* SSH access enabled — `Settings → Help → About → Copyrights and licenses`, then scroll to the bottom.
  The password shown there is the SSH password (`root` user);
* "USB web interface" enabled in `Settings → Storage` (this is the switch that makes `xochitl` serve
  the export API at all — SSH only replaces the transport, not the export engine).

The app then:
1. connects over SSH (password, private key, or your ssh-agent);
2. finds the export API among the tablet's own addresses;
3. if the API is not running — the tablet thinks no cable is attached — it optionally assigns
   `10.11.99.1/32` to `usb0` for the duration of the session (removed again on disconnect), which is
   what makes `xochitl` start the server without a cable.

Host keys follow OpenSSH semantics: an unknown key is trusted on first use and remembered in
`~/.ssh/known_hosts`; a *changed* key is always refused. Tick "Strict host key checking" to require
an existing entry instead.

### Headless CLI

```bash
go build ./cmd/rm-export

# list what is on the tablet
./rm-export -host remarkable.local -password "$RM_PASSWORD" -list

# export everything as PDF + rmdoc over SSH
./rm-export -host remarkable.local -key ~/.ssh/id_ed25519 -all -pdf -rmdoc -out ~/exports

# only one folder
./rm-export -host 192.168.1.42 -password "$RM_PASSWORD" -path "Work" -pdf -out ~/exports

# original USB mode
./rm-export -usb 10.11.99.1 -all -pdf -out ~/exports
```

Run `./rm-export -h` for all flags. `RM_HOST`, `RM_USER` and `RM_PASSWORD` are picked up from the
environment when the matching flag is omitted.

### Supported rM software version
Around 3.10+, around that version the local server requests got updated.

Tested on Version 3.22.0.64 on reMarkable 2.

### Steps before running the `rm-exporter`
* **SSH mode:** enable SSH on the tablet (see above). The USB web interface switch must be on as well;
* **USB mode:** enable USB connection in the Storage settings. Without the permission the app can't find the tablet;
* For long exports with large number of files, turn off Sleep Mode in the Battery settings. For some reason the local export doesn't prevent the tablet from going to sleep.

### Building steps
1. Install [wails v2](https://wails.io/docs/gettingstarted/installation).
2. Clone the project
3. `wails build`

Linux needs `libgtk-3-dev` and `libwebkit2gtk-4.1-dev` (plus `pkg-config`) to link the GUI; use
`wails build -tags webkit2_41` on distributions that ship webkit2gtk 4.1.

### Testing

```bash
go test ./backend/
```

The SSH tests run a real SSH server and a stand-in export API in-process, so they exercise the
transport (auth, host keys, channel forwarding, listing, downloads) without a tablet.

### Troubleshooting: `internal error: package "net" without types was imported from ...`

The error comes from the Wails CLI's binding generator, not from this app. The generator ships a
`golang.org/x/tools` that can be too old for the Go toolchain on your machine, and it then fails to
load type information for any dependency.

1. Upgrade the CLI and make sure it is first in `PATH`:
   `go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1` (or later), then
   `type -a wails && wails version`.
2. If it persists, skip the generator — `frontend/wailsjs/` is committed in this fork for exactly
   that reason:

   ```bash
   wails build -clean -skipbindings
   ```

   Those bindings only change when the Go methods exposed to the UI change; regenerate them later
   with a working CLI (`wails generate module`).
