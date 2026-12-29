# ArgusSen as a standalone server

The same ArgusSen as the Home Assistant app – recording, events, live view, the timeline and the web interface,
with the **built-in AI** – as a Docker container on any Linux machine: a small PC, a virtual machine or container,
or a NAS with Docker – or [without Docker](#without-docker) on Debian and Ubuntu. You do not need Home Assistant, but it can still be connected with the
[integration](#home-assistant).

## Requirements

- Linux with Docker and Docker Compose, amd64 or aarch64 (a 64-bit Raspberry Pi 3 is too slow for the AI; a Pi 4 or 5 is not tested yet) – or Debian 13 /
  Ubuntu 24.04 or newer without Docker.
- 1 GB of RAM is enough for a handful of cameras with the built-in AI (measured with six cameras: 200–420 MB, depending on
  what the AI runs on).
- The built-in AI needs a fairly fast processor or an Intel graphics chip. On a small NAS (measured on a Celeron J3160 from 2016) recording is no
  problem, but the AI takes about 3 seconds per picture and keeps the processor busy while something moves. Choose no AI (events from motion) or
  your own AI server there.
- Disk space for the recordings – see *Settings → Storage* in ArgusSen for an estimate.

## Installation

```sh
mkdir argussen && cd argussen
curl -fsSLO https://raw.githubusercontent.com/ArgusSen/argussen/main/argussen/standalone/docker-compose.yml
# edit docker-compose.yml: the time zone, the AI and where the recordings go
docker compose up -d
```

Open `http://<the machine's address>:8080` from a computer on the same network. The first time, ArgusSen asks
you to **create the first administrator** (this is only possible from the local network). The page then leads you on:
check the storage → find your cameras → see the first one live. Later: *Settings → Cameras → Add camera*.

## Settings

Everything is set in `docker-compose.yml`:

| Variable | Default | |
|---|---|---|
| `ARGUSSEN_AI` | `builtin` | the AI until another is chosen in ArgusSen (*Settings → General → AI*): `builtin` (its model, 27 MB, is downloaded the first time), `external` (your own Blue Onyx / CodeProject.AI) or `none` |
| `ARGUSSEN_AI_URL` | | your AI server, for `external` – e.g. `http://192.168.1.10:32168` |
| `ARGUSSEN_PORT` | `8080` | the web port |
| `ARGUSSEN_LANGUAGE` | `en` | `en`, `de`, `fr`, `nl`, `da`, `sv`, `nb` – each user can still choose their own |
| `ARGUSSEN_WEB_EVERYWHERE` | `false` | `true`: also show the web interface through a reverse proxy or tunnel (see below) |
| `ARGUSSEN_TRUSTED_PROXIES` | | your reverse proxy's address(es), comma separated |
| `TZ` | | your time zone, e.g. `Europe/Berlin` |

Volumes: `/data` (the database, settings and AI model – **back it up**) and `/recordings` (the recordings).
Advanced settings can be put in `data/argus.local.json` – it is merged into the configuration at every start.

**Network**: the example uses `network_mode: host`, which is needed to *search the network for cameras*. Without it,
cameras can still be added by their address.

## Without Docker

For a virtual machine, an LXC container or a PC with **Debian 13** or **Ubuntu 24.04** (or newer):

```sh
wget -O install.sh https://github.com/ArgusSen/argussen/releases/latest/download/install.sh
sudo bash install.sh      # as root (e.g. in an LXC container): bash install.sh
```

It installs ffmpeg from your system, ArgusSen in `/opt/argus` and a service that starts with the machine. Run it again to **update** – if
the new version does not start, the previous one is put back. `sudo bash install.sh --remove` removes the program and leaves your settings
and recordings.

- **Settings**: `/etc/argussen.env` has the variables from the table above, and the folders: `ARGUSSEN_DATA` (`/var/lib/argussen` – back it
  up) and `ARGUSSEN_RECORDINGS`. After a change: `sudo systemctl restart argussen`; after changing a folder, run `install.sh` again.
- **A NAS or a second disk**: mount it in `/etc/fstab`, set `ARGUSSEN_RECORDINGS` to a folder on it, and run `install.sh` again. If the
  drive is missing later, ArgusSen waits for it instead of filling the machine's own disk.
- **The log**: `journalctl -u argussen` – or *Settings → Log* in ArgusSen.
- **Proxmox**: an ordinary unprivileged container with *nesting* (the default for new ones) works. Use the `amd64` template on a PC, and give it
  1–2 processors, 1 GB of memory and room for the recordings.

## The AI on an Intel graphics chip

Processors from Intel have a graphics chip that can do the AI's work: 5th generation or newer (for example Core i3-6100, i5-8500T, Celeron
J4125, N100). The processor is then almost free of it. Give ArgusSen the chip, and switch it on in
*Settings → General → AI → AI on the graphics chip*:

- **Docker**: remove the `#` in front of `devices` in `docker-compose.yml`.
- **A PC with Debian or Ubuntu**: nothing more.
- **A container in Proxmox**: `pct set <number> -dev0 /dev/dri/renderD128`, then restart the container. Several containers can share the chip.
- **A virtual machine**: the chip must be handed over to it (PCI passthrough), and only one machine can then use it.

The first time, 170–230 MB are downloaded in the background (Intel's driver, OpenVINO and the model); it takes up to 600 MB on the disk.
*Status* in ArgusSen shows whether the chip is used. If it is not possible, or fails, the processor is used instead.

## Storing the recordings on a NAS

Mount the NAS share on the machine (for example in `/etc/fstab`) and point the `/recordings` volume at it:

```yaml
    volumes:
      - ./data:/data
      - /mnt/nas/argussen:/recordings
```

Keep `/data` on the machine's own disk – the database should not be on a network drive. Sharing the NAS with other
things? Give ArgusSen a limit under *Settings → Storage → Most space for ArgusSen*.

## Users and access from outside

ArgusSen has its own users: *Settings → Users* (administrators can add users and limit them to certain cameras).
Logins are locked for 15 minutes after repeated wrong passwords.

By default the web interface is only shown to computers on the local network (and over a VPN). To use ArgusSen
from outside, the safest is a VPN such as WireGuard. (Tailscale's own addresses do not count as
a local network: with Tailscale, set `ARGUSSEN_WEB_EVERYWHERE: "true"`.) With a reverse proxy (nginx, Caddy, Traefik) or a
tunnel, set `ARGUSSEN_WEB_EVERYWHERE: "true"` and `ARGUSSEN_TRUSTED_PROXIES` to the proxy's address, and always use
HTTPS.

## Home Assistant

Install the **ArgusSen integration** through HACS (custom repository `https://github.com/ArgusSen/argussen`,
type *Integration*), restart Home Assistant, and add ArgusSen under *Settings → Devices & services* with the
server's address (e.g. `http://192.168.1.20:8080`) and an ArgusSen administrator's login (with another user, the switches for the
cameras and their day/night mode and IR lights are not made). You get the same cameras with live
video, sensors, events and recordings as with the app.

## Updating

```sh
docker compose pull && docker compose up -d     # Docker
sudo bash install.sh                            # without Docker
```

The database is updated automatically. See the [changelog](../CHANGELOG.md).
