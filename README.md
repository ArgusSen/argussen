<p align="center"><img src="argussen/logo.png" alt="ArgusSen" width="250"></p>

<h1 align="center">Your cameras. Your hardware. Live in a blink.</h1>

<p align="center">A free, open-source video recorder (NVR) for <b>Home Assistant</b> – or on its own server.<br>
It records around the clock, tells you when a person or a car arrives, and never sends a picture to a cloud.</p>

<p align="center"><a href="#install"><b>Install</b></a> · <a href="argussen/DOCS.md">Documentation</a> · <a href="argussen/CHANGELOG.md">What's new in 1.3</a></p>

<p align="center"><img src="docs/screenshots/live.webp" alt="The Live page: a small camera is dragged onto the large one and they change places, then the layout is changed" width="1000"></p>

<table align="center">
  <tr>
    <td align="center"><h3>0.3 s</h3>behind, live</td>
    <td align="center"><h3>17 %</h3>of one CPU core</td>
    <td align="center"><h3>340&nbsp;MB</h3>of memory</td>
    <td align="center"><h3>0</h3>clouds or fees</td>
  </tr>
</table>

<p align="center"><sub>Measured CPU and memory on a 2015 PC with an Intel i3-6100 running Home Assistant. <b>6 cameras</b> recorded in both HD and SD at once, with built-in AI running on the integrated graphics chip (iGPU).</sub></p>

## See everything at once

Every camera is real, smooth video. Choose one, two or four large ones – or all the same size – and drag a camera to where you want it.

<p align="center">
  <img src="docs/screenshots/phone-live.jpg" alt="Live video on a phone" width="24%">
  <img src="docs/screenshots/phone-overview.jpg" alt="The overview with all cameras on a phone" width="24%">
  <img src="docs/screenshots/phone-events.jpg" alt="The list of events on a phone" width="24%">
  <img src="docs/screenshots/phone-playback.jpg" alt="Playing an event on a phone" width="24%">
</p>

## Know who came by

The built-in AI finds **people, cars, vans and bicycles** – on your own machine, on the processor or an Intel graphics chip.

<p align="center"><img src="docs/screenshots/events.jpg" alt="Events on a time axis, with a picture, what was seen and in which zone" width="900"></p>

## Find the moment

Drag along the day and the video follows. Every event is marked on the timeline, and a clip is one click away.

<p align="center"><img src="docs/screenshots/timeline.jpg" alt="The timeline of a day with the events marked, beside the day&#39;s events" width="900"></p>

## Only where it matters

Draw zones on the picture – "Person · Driveway" – and areas to ignore, such as the road or a tree in the wind.

<p align="center"><img src="docs/screenshots/zones.jpg" alt="Drawing zones on the camera picture" width="900"></p>

## At home in Home Assistant

<p align="center"><img src="docs/screenshots/ha.jpg" alt="ArgusSen in the sidebar of Home Assistant: the cameras and the latest events" width="900"></p>

- **In the sidebar**, with Home Assistant's own login. No extra passwords.
- **Live cameras and sensors** for your dashboards: motion, person, car, van, bicycle, zones and Reolink doorbells.
- **A message on your phone with the picture** when someone comes – a ready-made blueprint, no YAML.
- **Night mode from sunset to sunrise**, so headlights cannot switch a camera to day mode (Reolink, and ONVIF cameras that allow it).

## Ready in minutes

Press *Search the network for cameras*, type the camera's password, done.

<p align="center"><img src="docs/screenshots/search.jpg" alt="Searching the network for cameras" width="900"></p>

<a name="install"></a>
## Install

**Home Assistant** (OS or Supervised)

[![Add repository to Home Assistant](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FArgusSen%2Fargussen)

Install **ArgusSen**, start it, and turn on *Show in sidebar*. No button? Add `https://github.com/ArgusSen/argussen` under
*Settings → Apps → App store → ⋮ → Repositories*.

**Docker** (amd64 and 64-bit ARM)

```sh
mkdir argussen && cd argussen
curl -fsSLO https://raw.githubusercontent.com/ArgusSen/argussen/main/argussen/standalone/docker-compose.yml
# set your time zone and where the recordings go, then:
docker compose up -d
```

**Debian 13 or Ubuntu 24.04** (or newer) – a PC, a virtual machine or an LXC container

```sh
wget -O install.sh https://github.com/ArgusSen/argussen/releases/latest/download/install.sh
sudo bash install.sh
```

With Docker and Linux, open `http://<the machine's address>:8080` afterwards. More in the
[server guide](argussen/standalone/README.md).

## Which cameras?

- **Tested**: Reolink (with Reolink's own protocol) and D-Link.
- **Should work**: cameras with ONVIF or RTSP. Presets for Hikvision, Dahua, Axis, TP-Link, Uniview and Foscam.
- **Needed**: a main stream and a small sub stream, H.264 or H.265 (H.265 plays on devices that can decode it).

Does yours work – or not? [Tell us](https://github.com/ArgusSen/argussen/issues), so others can know.

## More

<details><summary><b>All features</b></summary>

- **24/7 recording** in two qualities: low resolution (SD) for days, full resolution (HD) for
  hours – and kept longer around events.
- **Events with AI**: person, car, van/truck, bicycle – with snapshot, the video before and after,
  download as MP4, and "protect" so it is never deleted.
- **Zones**: up to 3 zones and 3 areas to ignore per camera, drawn on the camera picture. Events show where
  something happened ("Person · Driveway"), and areas to ignore (a road, a tree in the wind) give fewer false events.
- **Fast live view** – about 0.3 seconds behind the camera – and a **timeline** with zoom, speed from ½× to
  16× and jumping between cameras. On a PC: one player for live, the timeline and events, the mouse wheel to zoom and
  to jump, and the day's events next to the video.
- **Events on a time axis** (PC) or as a list, with filters, *Pick day*, one camera at a time, and *Select* to protect
  or delete several at once. **Save image** from any video.
- **Sound (optional)** per camera, in live view, recordings and clips – off by default, with a warning about the law
  before it is switched on.
- **Two looks**, chosen per device: Classic and Classic – rounded.
- **PTZ**: turn and zoom cameras that can (Reolink E1, ONVIF), with saved positions.
- **Your own camera order** – every user holds a camera in the overview and drags it into place.
- **Find cameras on the network** (ONVIF discovery and RTSP) when adding a camera.
- **Login through Home Assistant** – no extra users or passwords. HA administrators are ArgusSen
  administrators; others can be let in and limited to certain cameras.
- **Storage on Home Assistant's disk, a NAS or a USB drive**, chosen inside ArgusSen, with an optional limit for how much
  space ArgusSen may use – the oldest recordings are deleted first, never protected events. If the NAS or USB drive stops
  responding (or is unplugged), recording continues locally and is moved over when it is back (in the Home Assistant app).
- **Built-in AI (optional)** – ArgusSen's own small AI program on ONNX Runtime – or use your own Blue Onyx / CodeProject.AI server, or no AI at all.
- **A real Home Assistant integration** – set up with one click: cameras with live video for every
  Home Assistant card, motion and person/car/van/bicycle sensors, a sensor per zone, event entities, the
  latest event, a "home mode" switch, an **"Active" switch per camera**, **day/night mode** and **IR lights** per camera,
  a **doorbell** sensor for Reolink doorbells, and event recordings in Home Assistant's media browser. Also for
  ArgusSen on a separate server (via HACS).
- **Easy automations**: device triggers such as *"Person detected"*, *"Person came into Driveway"* or *"Someone rang
  the doorbell"*, a **blueprint** that sends a notification with the camera picture to your phone, and a blueprint that
  keeps cameras in **night mode from sunset to sunrise** (so car lights cannot switch them to day mode) – no YAML needed.
- **Seven languages**: English, German, French, Danish, Swedish, Norwegian and Dutch – both the app
  and the entity names in Home Assistant.
- **Light**: written in Go; about 9 % of one CPU core for six cameras (measured, without AI).

</details>

<details><summary><b>What the built-in AI needs</b></summary>

A fairly fast 64-bit PC. A Raspberry Pi 3 is too slow; a Raspberry Pi 4 or 5 is not tested yet. You can also use your own
Blue Onyx or CodeProject.AI server, or no AI at all – then motion makes the events.

</details>

<details><summary><b>How it works</b></summary>

ArgusSen connects to each camera once per stream and uses the same connection for recording,
live view and motion detection. Recordings are stored as one-minute MPEG-TS files; the video is
never re-encoded. When motion is seen, a frame is sent to the AI about once per second. Events,
users and settings are stored in a small SQLite database in the app's data folder (included in
Home Assistant backups – the recordings themselves are not).

</details>

<details><summary><b>Build it from source</b></summary>

Everything is in the app folder `argussen/`, and its `Dockerfile` builds it all from source – the server, the
built-in AI (with ONNX Runtime from Microsoft's official wheel, checked with SHA-256)
and the app image. The GitHub workflow builds a ready multi-arch image for amd64 and aarch64 (`ghcr.io/argussen/argussen`),
which Home Assistant downloads – and the standalone server.

| Folder | Contents |
|---|---|
| `argussen/` | The Home Assistant app (Dockerfile, configuration, documentation) |
| `argussen/server/` | The ArgusSen server (Go, no cgo) |
| `argussen/web/` | The user interface (plain HTML/JS) |
| `argussen/i18n/` | Translations – see [argussen/i18n/README.md](argussen/i18n/README.md) to add or fix a language |
| `argussen/ai/` | The built-in AI (Go + a little C) – see [argussen/ai/README.md](argussen/ai/README.md) |

```sh
(cd argussen/server && CGO_ENABLED=0 go build -o argus . && go test ./...)   # the tests need ffmpeg
python3 argussen/i18n/build.py   # after changing a translation
```

</details>

## Support ArgusSen

ArgusSen is free and stays free. It is made in spare time, and every new camera brand means buying a camera to test with.
If it keeps an eye on your home, a coffee is a lovely way to say thanks:

<a href="https://buymeacoffee.com/argussen"><img src="https://cdn.buymeacoffee.com/buttons/v2/default-yellow.png" alt="Buy me a coffee" height="40"></a>

## License

[MIT](LICENSE). ArgusSen uses other open-source projects – see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Special thanks to
[Blue Onyx](https://github.com/xnorpx/blue-onyx), which was the built-in AI until 1.3.0 and prepared the models ArgusSen uses.

ArgusSen is an independent project and is not affiliated with Reolink or Home Assistant.

<sub>The camera pictures on this page are made-up scenes, not a real home.</sub>
