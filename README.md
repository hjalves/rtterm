# rtterm

A terminal-only server for [rtty](https://github.com/zhaojh329/rtty) devices.

rtty is a small client for embedded Linux devices (OpenWrt routers and the like). It connects *out* to a server, so you can reach a device behind NAT or a firewall. Its usual server, rttys, offers a web interface with terminals, remote commands, file transfer, serial ports and HTTP/TCP proxies. rtterm does one thing: it gives you the device's terminal **in your own terminal**:

```console
$ rtterm list
DEVICE   ADDRESS        CONNECTED SINCE   DESCRIPTION  TERMINALS
router   203.0.113.7    2026-12-01 22:47  my router    0
$ rtterm connect router
router login: root
Password:
root@router:~#
```

From another machine, go through SSH: `ssh -t server rtterm connect router`. SSH then handles who may open terminals, and protects that half of the path.

## How it works

```
your terminal ── rtterm connect ── Unix socket ── rtterm serve ◀── TCP :5912 ── rtty (device)
```

- **`rtterm serve`** accepts rtty devices over TCP, as rttys does (same port, token and protocol), and keeps their connections.
- **`rtterm connect DEVICE`** and **`rtterm list`** talk to the daemon over a local Unix socket. Only its owner and the group given with `-group` can use it.
- **The terminal:** the device runs its login program (`login`, found on the device's `PATH`) on a pseudo-terminal, so a password is needed. rtterm passes your keystrokes, output and window size. `~.` at the start of a line disconnects, as in ssh; `~~` sends a `~`.
- **Nothing else:** rtterm never sends commands, files, proxy or serial requests, and ignores those messages from devices. There's no web interface.

## Protocol

It implements the terminal part of rtty's device protocol, version 6 (rtty 9.x); devices with protocol 3 or newer are accepted, as by rttys. Every message is a type (1 byte), a length (2 bytes, big endian) and a payload:

| Message | Direction | Payload |
|---|---|---|
| register | device → server | protocol version, then attributes: heartbeat, device ID, description, token, group |
| register | server → device | status (0 = OK), then an error text |
| heartbeat | both ways | the server answers each one (within 3 s, or rtty reconnects) |
| termopen | server → device | a new 32-character session ID |
| termopen | device → server | session ID, status (0 = OK; else busy, or no login program) |
| termdata | both ways | session ID, bytes |
| winsize | server → device | session ID, columns (2 bytes), rows (2 bytes) |
| ack | server → device | session ID, bytes received (2 bytes). rtty pauses a terminal after 4 KB unacknowledged |
| logout | both ways | session ID |

rtty closes a terminal after 10 minutes without activity, and allows 10 at a time.

## Build

Go 1.27 or newer:

```sh
go build -trimpath -ldflags="-s -w" -o rtterm .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o rtterm-amd64 .   # static, for another machine
```

The only dependency is `golang.org/x/term`.

## Install

**Arch Linux:** the `PKGBUILD` builds the tagged release from GitHub:

```sh
makepkg -si                          # in a directory with PKGBUILD and rtterm.install
sudo usermod -aG rtterm "$USER"      # who may open terminals (log in again)
sudo systemctl enable --now rtterm
```

The package installs `/usr/bin/rtterm` and `rtterm.service`, and creates the `rtterm` user and group (sysusers.d). On first install it creates `/etc/rtterm/token` with a random token, readable by root and the `rtterm` group. To use an existing token, write it there instead.

**Debian, Ubuntu:** `packaging/deb/build-deb.sh [TAG] [ARCH]` builds a `.deb` of a release tag (default: the newest tag, `amd64`; also `arm64`, `armhf`). It needs `go`, `git` and `dpkg-deb`, and cross-compiles, so it can run on any machine:

```sh
packaging/deb/build-deb.sh v0.1.0 amd64      # rtterm_0.1.0-1_amd64.deb
sudo apt install ./rtterm_0.1.0-1_amd64.deb
sudo usermod -aG rtterm "$USER"
sudo systemctl enable --now rtterm
```

It installs the same files and creates the user, group and token the same way. A fresh install doesn't enable or start the service; an upgrade restarts it if it's running; `apt purge` also removes `/etc/rtterm`.

**Other systems:** build as above, then:

```sh
sudo groupadd --system rtterm
sudo useradd --system --gid rtterm --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin rtterm
sudo usermod -aG rtterm "$USER"
sudo install -m 755 rtterm /usr/bin/rtterm
sudo install -d -m 750 -g rtterm /etc/rtterm
od -An -N16 -tx1 /dev/urandom | tr -d ' \n' | sudo tee /etc/rtterm/token >/dev/null
sudo chown root:rtterm /etc/rtterm/token && sudo chmod 640 /etc/rtterm/token
sudo install -m 644 rtterm.service /etc/systemd/system/
sudo systemctl enable --now rtterm
```

`rtterm.service` runs the daemon as the `rtterm` user, with systemd's sandboxing options, on port 5912. Its socket is `/run/rtterm/rtterm.sock` (`-socket` changes it for every command).

On the device, start rtty with the same token: `rtty -a -h SERVER -p 5912 -I DEVICE-ID -t TOKEN`.

## Security

- **No TLS yet.** The link between devices and rtterm is plain TCP, as with rtty built without TLS: the terminal session, including the password typed at the login prompt, can be read on the way. Use it on a trusted network, or over a VPN or SSH tunnel.
- **Token:** devices must present the token (`-token-file`). Without one, any rtty can register under any ID. A device that reconnects with an ID already in use replaces the old connection.
- **Login on the device:** keep rtty running `login` (no `-f` or `--shell`), so a terminal always needs the device's password.
- **Stock rtty does more than terminals.** For rttys it also runs remote commands as any user without a password, opens serial ports and proxies HTTP/TCP. rtterm never asks for those, but anyone who can pose as the server could. Without TLS, that means anyone who can intercept the connection. Consider a build of rtty with those features disabled.

## Test

`test/connect_test.py` drives `rtterm connect` against a real device: login, window size and resize, ~280 KB of output through the flow control, logout, `~.` and an unknown device. See its header for how to run it. `test/winsize.c` prints the terminal size on devices without `stty`.
