# ArgusSen – NVR for Home Assistant

ArgusSen records your surveillance cameras around the clock, finds people, cars, vans and
bicycles with AI, and shows live video, a 24/7 timeline and events directly in the Home Assistant
sidebar. Everything runs locally – no cloud, no subscription.

> ArgusSen is available in **English, German, French, Danish, Swedish, Norwegian and Dutch**.
> By default it uses the same language as Home Assistant – see [Language](#language).

> Using ArgusSen **without Home Assistant**? See the [standalone server's guide](https://github.com/ArgusSen/argussen/blob/main/argussen/standalone/README.md) for installing it; cameras, storage, AI and
> the rest work as described here, except where it says otherwise.

## Getting started

1. On the app page, turn on **Show in sidebar**, start the app and open **ArgusSen** in the sidebar. You are logged in with your Home Assistant
   user – Home Assistant administrators are also ArgusSen administrators. Other Home Assistant users
   have no access until an administrator allows it, and then see only the cameras chosen for them (see [Users](#users)).
2. Go to **Settings → Add camera**. Press **Search the network for cameras** and pick your camera
   (or type its address), choose the camera type, fill in username and password, press **Test connection**
   and save. Under **Settings**, press the camera to see its tiles: Connection, Who may see it and operation, Home Assistant,
   Motion and AI, Status and Zones.
3. Choose where recordings are stored and for how long under **Settings → Storage**.

## Cameras

ArgusSen records two streams from each camera: the **main stream** (full resolution, for recordings and HD
playback) and the **sub stream** (low resolution, at most 1280 pixels wide – used for motion detection, AI,
the 24/7 timeline and live view on phones). Almost all network cameras have both.

### Camera types

| Type | For | How |
|---|---|---|
| **Reolink** | Reolink cameras with a power supply (cable or wifi, not battery) | Optimised: Reolink's own protocol (bc, port 9000), HTTPS-FLV or RTSP, with automatic fallback. |
| **ONVIF** | Most other brands (Hikvision, Dahua, Amcrest, Axis, Uniview, TP-Link VIGI …) | ArgusSen logs in with ONVIF and finds the main and sub stream itself. ONVIF must be switched on in the camera (often port 80, 8000 or 8080); some brands need a separate ONVIF user. |
| **RTSP address** | Any camera with RTSP | Type the two addresses – or pick a brand preset (Hikvision, Dahua, Axis, TP-Link Tapo/VIGI, Uniview, Foscam). A path such as `/stream1` or a whole address `rtsp://…` / `rtsps://…` (e.g. from UniFi Protect). |

For Reolink cameras you can give a list of methods in order of preference (for example `bc,flv,rtsp`).
If a method fails, ArgusSen switches to the next one by itself and tries the preferred one again later.

### Searching the network

**Search the network for cameras** looks for cameras on the network Home Assistant is on (the /22 around its
address, e.g. 10.1.0.1–10.1.3.254): it sends an ONVIF discovery to every address and checks the RTSP port. Cameras that are already added
are shown greyed out. Cameras on another network (for example a separate camera VLAN) can be found by typing
the network, such as `192.168.20.0/24`.

### Video format

H.264 works everywhere. H.265 (HEVC, e.g. 4K Reolink cameras) is recorded as it is and can be watched live and
played back in browsers and apps that can decode H.265 – most newer PCs (Chrome, Edge) and phones can. If a device
cannot, ArgusSen says so; then choose H.264 for the camera's main stream (in the camera's own app) if possible.

**Home Assistant's Mac app** cannot use the player the rest of ArgusSen uses (it has no MediaSource), so there
ArgusSen uses Apple's own video player: live is a few seconds later than in a browser, and H.265 cannot be shown
(Apple's player plays H.265 only in another format than the one ArgusSen records) – choose SD, or use Safari.

**Still pictures**: *Overview* gets a new picture of a camera about every 2 seconds while something moves and about every
6 seconds while nothing does – every picture costs the server a little. *Live* shows real video (or a picture every 1.5–3
seconds, if *Settings → General → Display → The Live page as video* is off).

**Layouts on the Live page**: the four buttons at the top choose all the same size, or 1, 2 or 4 large cameras with the others
small around them. Hold a camera and drop it on another, and they change places. On a big screen one or two large ones play
in full resolution. Each device remembers its own layout and order; the order on *Overview* is not touched.

**Live delay**: in ArgusSen the live view is usually less than a second behind. Home Assistant's own camera cards and Apple's
video player get the video in another format and are a few seconds behind. There it is shortest when the camera sends a key frame
every second (the *I-frame interval* or *GOP* in the camera's stream settings – some newer Reolink models send one only every 2–4
seconds, which makes it 6–10 seconds late).

Battery-powered cameras cannot record 24/7 and are not supported.

### Sound

Sound is **off** for every camera. It can be switched on per camera under *Settings → Cameras → (the camera) →
Who may see it and operation → Sound*; ArgusSen asks first.

- **Check the law before you switch it on.** Recording sound is restricted in many countries: secretly recording
  conversations between other people is a crime e.g. in Denmark, and some countries require the consent of everyone
  who is recorded. Tell everyone who can be heard (e.g. with a sign) and check the rules where you live.
- The microphone must also be on in the camera (Reolink: *Record audio* in the camera's settings in the Reolink app).
  If the camera sends no sound, ArgusSen says so in the log.
- AAC sound (newer Reolink cameras, most others) is stored as it comes: no extra CPU. Other sound (e.g. G.711 from some
  cameras over RTSP) is converted to AAC, which uses a little CPU – choose AAC in the camera if it can.
- Over Reolink's own protocol (bc) only AAC comes through. Old Reolink models with another kind of sound get none
  over bc – choose RTSP for them.
- Sound takes about 0.7 GB more storage a day per camera for SD kept around the clock, and the same rate for the HD
  that is kept.
- **Switching sound off does not remove sound that is already recorded**: it stays in playback and clips until the
  recordings are cleaned up (see *Storage*), and in protected events until you delete them.
- ArgusSen's log shows who switched a camera's sound on or off.
- Live view and playback start muted (browsers only allow sound after a tap) – press the speaker button. Downloaded
  clips have the sound. The camera entity in Home Assistant (the integration) carries the sound too – and like the
  picture, **every Home Assistant user can hear it**, also users who may not see that camera in ArgusSen (see *Users*).

## Storage

Choose the location under **Settings → Storage**:

- **Home Assistant's own disk** (default) – recordings go to `/media/argus`.
- **A network share (NAS)** – first add it in Home Assistant under *Settings → System → Storage →
  Add storage* (older versions: *Add network storage*) with usage **Media**. It then appears in the list
  in ArgusSen, and recordings are stored in a folder called `argus` on the share.
- **A USB drive or another local disk** – useful when Home Assistant runs from a small SD card. Plug it in and
  add it in Home Assistant under *Settings → System → Storage → Add storage*, type **Local disk**, usage
  **Media** (needs Home Assistant OS with Supervisor 2026.10.1 or newer). The drive must use a file system Home
  Assistant can mount: ext4, exFAT, NTFS, FAT32, btrfs or f2fs. It then appears in the list in ArgusSen as
  *Local disk*. A USB drive or SSD is much better for 24/7 recording than an SD card or a cheap USB stick.

If the network share or USB drive stops responding (or is unplugged), ArgusSen keeps recording on Home Assistant's
own disk and moves the recordings to the drive when it is back. (The standalone server waits for the drive instead.)

A USB drive that is unplugged and plugged in again is mounted again by the ArgusSen integration (it asks Home Assistant
to do it). Without the integration (MQTT only), Home Assistant keeps the old, dead mount: restart the system
(*Settings → System → Restart → Reboot system*) to have the drive mounted again.

When you change the storage, existing recordings are not moved: they can still be played back and are
deleted when they expire.

### How long recordings are kept

Set under **Settings → Storage → Keep recordings** (applies within 10 minutes, no restart):

- **Days of 24/7 (SD)** – low resolution.
- **Hours of full resolution (HD)** – the full resolution of all hours (0 = only around events).
- **Days of events** – events with HD video around them. Protected events are never deleted.

Until you choose, the default follows the storage:

| Storage | SD | HD | Events |
|---|---|---|---|
| Home Assistant's own disk below 128 GB | 3 days | 0 hours (HD only around events) | 30 days |
| Home Assistant's own disk of 128 GB or more | 14 days | 24 hours | 30 days |
| Network drive (NAS) or USB / local disk | 14 days | 24 hours | 30 days |

**Use the default** goes back to it.

The page shows the expected space, calculated from your cameras' real file sizes, and warns if it does not fit.
Typical for one 4–5 MP camera: 3–6 GB SD and about 33 GB HD per day.

### Most space for ArgusSen

Under **Settings → Storage → Most space for ArgusSen** you can give ArgusSen a limit in GB (empty = no limit). When
the recordings take more, the oldest are deleted in the same order as below – never those around protected
events. How much ArgusSen uses is measured every 10 minutes and shown on the Storage page and the **Status** page
(the ring shows the use of the limit; the tiles show ArgusSen's use and the free space of the whole disk or share).

### Full disk protection

ArgusSen keeps free space on every storage place: on Home Assistant's own disk 10 % (at least 10 GB), so
Home Assistant's database, updates and backups always have room; on a network share or USB drive 1 % (at least 5 GB).
If there is less, the oldest recordings are deleted first – HD outside events, then SD outside events, then
recordings around events that are not protected. Recordings around protected events and the newest 10 minutes
are never deleted. If only those are left, the Status page and the Home Assistant sensor
*Storage almost full* (with MQTT: `binary_sensor.argussen_storage_low`) show a warning.

## AI (object detection)

Choose it in ArgusSen under *Settings → General → AI* (until 1.3.0 it was in the app's configuration in Home Assistant – what was chosen
there is kept until you choose in ArgusSen). It takes effect at once.

| Choice | What it does |
|---|---|
| **No AI** | Events come from motion. This is the default in the Home Assistant app (the standalone server starts with the built-in AI). |
| **Built-in AI** | Runs inside ArgusSen. Made for 64-bit PCs. It also runs on a Raspberry Pi – see below. |
| **My own AI server** | A server with a CodeProject.AI-compatible API, such as [Blue Onyx](https://github.com/xnorpx/blue-onyx) or CodeProject.AI, at the address you enter. |

The built-in AI uses `rf-detr-n`, ArgusSen's own fast version of RF-DETR nano. Measured on one modern PC: 0.11 s of CPU time per
picture and 100 MB of memory. The model (27 MB) is downloaded on first start and is kept out of Home Assistant backups. The AI only
works while there is motion: about one picture a second per camera.

**On an Intel graphics chip**: switch on *Settings → General → AI → AI on the graphics chip* in ArgusSen, and the chip in an Intel processor (5th generation or newer) does the AI's work
instead of the processor. Home Assistant must be able to see the chip: directly on a PC it can; in a virtual machine, the chip must be handed over to
it (PCI passthrough). The first time, 170–230 MB are downloaded, and it takes up to 600 MB on the disk. *Status* in ArgusSen shows what the AI runs on.

**More detail** (*Settings → Cameras → (camera) → Motion and AI*, off by default) is for cameras where people are far away. The AI
normally gets the camera's small picture; with this on it gets the full-resolution one in two overlapping halves. On 697 pictures
from real events it found 68 instead of 53 of 98 people who were small in the picture. It uses about three times as much CPU while
something moves, and nothing extra while nothing does. If the camera sends a key frame more rarely than about every second
(*I-frame interval*), some pictures are too old, and the small picture is used for those.

**Raspberry Pi**: a Raspberry Pi 3 is too slow for the built-in AI – about 2.5 s per picture, using the whole
processor, and slower when it gets hot (measured) – so use no AI (events from motion) or your own AI server there. A Raspberry Pi 4 or 5 is faster, but has
not been tested yet; give it cooling.

Per camera you choose which objects create events: person, car, van/truck, bicycle – and **Motion**, which
creates an event from motion alone (also without AI). Without AI, new cameras use Motion.

**Van/truck** covers vans, trucks and buses: the AI models cannot tell a van from a truck (both are "truck" to them).

## Home Assistant integration

ArgusSen comes with a Home Assistant integration, which the app installs (and keeps up to date) by itself:

1. After the first start, Home Assistant shows a notification: **restart Home Assistant** once.
2. Go to **Settings → Devices & services**. Under **Discovered** you see **ArgusSen** – press **Add**. (Pressing
   **Add integration → ArgusSen** yourself works too: it finds the app. Its form with an address and a password is
   only for ArgusSen on a separate server.)

That is all. For each camera you get a device with:

| Entity | What it is |
|---|---|
| Camera | Live video (in every Home Assistant camera card and the Home Assistant app) and a still image |
| Motion | On while there is motion |
| Person, Car, Van/truck, Bicycle | On while an event with that object is going on |
| Detection (event entity) | Fires `person`, `car`, `van`, `bicycle` or `motion` when one is found – for automations |
| Latest event / Latest event picture | The time and the picture of the newest event |
| Connection | Whether the camera is recording |

And for ArgusSen itself: **Home mode** (a switch) and **Storage almost full**.

Each camera also has the switch **Active** (for administrators – the app's integration user is one): off switches the
camera off in ArgusSen (no recording, no events – like *Active* in the camera's settings), on switches it on again.
Use it in automations, for example to switch indoor cameras off while you are home. While a camera is off, only this
switch is shown for it.

**Day/night mode** (a select, for administrators): *Auto* (the camera decides), *Color* (always day mode) or
*Black and white* (always night mode with infrared). Forcing night mode at night stops car lights, a lamp or a torch
from switching the camera to day mode in the middle of the night. It is shown for Reolink cameras (through the camera's
own HTTP API – HTTP or HTTPS must be switched on in the camera, which it is by default) and for ONVIF cameras with an
IR cut filter (only the modes the camera offers). ArgusSen never changes the mode by itself: it shows what the camera
has (read every 10 minutes, so a change in the camera's own app is seen too) and sets it when you choose. The camera
keeps the mode, also after a restart. The select appears a minute or so after ArgusSen has started (when the cameras
have been asked) and is under the camera's *Configuration* entities.

**Blueprint – day/night mode by the sun**: **"ArgusSen – day/night mode by the sun"** sets the chosen cameras to
black and white from a number of minutes after sunset (default 30) and back to color – or Auto, if you prefer – from a
number of minutes around sunrise (default 30 minutes before). It also sets the right mode when Home Assistant starts.
For an indoor camera, choose the room's lights (lights or switches) under *Lights in the room*: at night the camera
stays in color while one of them is on, and changes as soon as a light is switched on or off. Make one automation per
room.

**IR lights** (a select, for administrators, Reolink cameras): *Auto* (the infrared lights come on in the dark) or
*Off*. Useful for a camera that sits right next to another one whose infrared lights the place up – e.g. a doorbell
under a camera over the door: with its own IR lights off, its picture is not washed out. The IR lights are separate
from the day/night mode (a camera in black and white with its IR lights off uses the light that is there).

**Doorbell** (Reolink doorbells, found by ArgusSen itself): the binary sensor **Doorbell** is on while the button is
pressed (about 15 seconds), the event entity *Doorbell* fires *ring*, and the camera's device has the trigger *"Someone
rang the doorbell"*. Each press is also an event in ArgusSen (*Doorbell*), with a picture, that can be played back – or
the label is added to the event that is going on (e.g. a person at the door). The **notify blueprint** can send a
message with the picture when someone rings (choose *Doorbell* under *What*). ArgusSen listens on the connection it
already has to the doorbell when it uses Reolink's own protocol – no extra connection. ArgusSen finds out that a camera
is a doorbell through its HTTP API, as for the day/night mode, so HTTP or HTTPS must be switched on in the doorbell
(the default). You do not need Reolink's own integration for this.

The names follow Home Assistant's language. Recordings of events are in Home Assistant's **Media** browser
(ArgusSen → camera → event).

**Zones**: draw up to 3 zones and 3 areas to ignore per camera in ArgusSen under *Settings → Cameras → camera →
Zones* – tap the corners on the picture, drag a corner to move it, give the zone a name and choose which objects count
in it (none = all). An AI hit counts in a zone when its foot point (the middle of the bottom edge of its box) is inside;
motion counts where the picture moves. Events get the names of their zones, and every zone gets
`binary_sensor.<camera>_<zone>` (on while something is in the zone, attribute `objects`) and
`event.<camera>_<zone>_detection`. Areas to ignore (a road, a tree in the wind) are left out of the motion detection and
the AI. Without zones everything works as before.

**Live video on a dashboard**: add a **Picture entity** (or Picture glance) card with the camera and set
**Camera view** to **Live** (`camera_view: live`) – the default shows a still image. Camera cards use the light SD
stream; choose HD under **Settings → Devices & services → ArgusSen → Configure**. Home Assistant only fetches one
stream per camera, however many screens show it, and stops it when nobody is watching.

**Blueprint – a message with the picture to your phone** (the easiest way): the app puts the blueprint
**"ArgusSen – notify when something is detected"** into Home Assistant. *Settings → Automations →
Create automation* → choose it, then pick the **camera**, **what** (person, car, van/truck, bicycle, motion), optionally a
**zone** (a drop-down of the ArgusSen zones), the **phone** (with the Home Assistant app) and how often at most. With ArgusSen on a separate server, import it:
[![Import the blueprint](https://my.home-assistant.io/badges/blueprint_import.svg)](https://my.home-assistant.io/redirect/blueprint_import/?blueprint_url=https%3A%2F%2Fgithub.com%2FArgusSen%2Fargussen%2Fblob%2Fmain%2Fblueprints%2Fautomation%2Fargussen%2Fnotify.yaml)

**Automations** – your own: *Settings → Automations → Create automation → Add trigger → Device*, choose the
**camera** (not "ArgusSen", which is the app itself) and pick a trigger:

- **Person detected**, **Car detected**, **Van/truck detected**, **Bicycle detected**, **Motion detected**
- with zones: **Person came into Driveway** (and the same for car, van/truck, bicycle and motion) for each zone

Example – a notification with the picture when a person is seen at the front door (the same automation in YAML):

```yaml
triggers:
  - trigger: device
    domain: argussen
    device_id: <the front door camera's device>
    type: person
actions:
  - action: notify.mobile_app_my_phone
    data:
      message: "Somebody is at the front door"
      data:
        image: /api/camera_proxy/camera.front_door
```

For more control every event start, change and end is also sent on Home Assistant's event bus as `argussen_event`,
with `camera`, `event_id`, `labels`, `new_labels`, `zones`, `zone_names`, `zone_new`, `ongoing`, `start` and `end`.
The event entities (`event.<camera>_detection`, `event.<camera>_<zone>_detection`) can be used as triggers too.

The action **ArgusSen: Protect event** protects an event (or removes the protection).

**ArgusSen on a separate server**: install the integration from HACS (custom repository
`https://github.com/ArgusSen/argussen`, type *Integration*), then add **ArgusSen** under *Settings → Devices &
services* with the server's address (for example `http://192.168.1.20:8080`) and an ArgusSen administrator's login.

### MQTT (older way)

Before the integration, ArgusSen sent its entities through MQTT. This can still be switched on with the app
option **Home Assistant entities via MQTT** (needs the Mosquitto broker app). With the integration, leave it off –
otherwise you get every sensor twice. Via MQTT the day/night mode is a select too
(`select.argussen_<camera>_day_night`, values `auto`, `color`, `blackwhite`), and the day/night blueprint works with it.
The IR lights are `select.argussen_<camera>_ir_lights` (`auto`, `off`) and a doorbell's button
`binary_sensor.argussen_<camera>_doorbell`.

## Users

You are logged in with your Home Assistant user. ArgusSen is in the sidebar of every Home Assistant user (Home
Assistant cannot make that a choice), but only **administrators** get in – until an administrator switches on
*Home Assistant users who are not administrators may use ArgusSen* under **Settings → Users** (off by default, also
after an update). The others see "ArgusSen is only for administrators". Each Home Assistant user who gets in gets an
ArgusSen user the first time it opens ArgusSen, linked to the Home Assistant user (renaming it in Home Assistant is fine):

> [!IMPORTANT]
> This only controls ArgusSen itself (the sidebar). The **integration's** cameras, sensors, events and the media browser
> follow Home Assistant's own rules: **every Home Assistant user can see all of them**, whatever is chosen here. Home
> Assistant has no rights per camera. Do not rely on the choices below to hide a camera from other people in your
> Home Assistant.

- **Home Assistant administrators** are ArgusSen administrators and see all cameras. Admin rights are set in
  Home Assistant, not in ArgusSen.
- **Other users** see no cameras until an administrator chooses which under **Settings → Users** – or turns on
  *New Home Assistant users see all cameras* there.
- Everybody can protect an event; only administrators can remove the protection or delete events.
- If a user stops being an administrator in Home Assistant, its cameras are reset to what new Home Assistant
  users get – also if an ArgusSen administrator had given it all cameras. Choose its cameras again under
  **Settings → Users**.
- A user deleted in ArgusSen comes back when it opens ArgusSen again – remove the user in Home Assistant instead.

## Phone

The Home Assistant app works everywhere Home Assistant works (also via Home Assistant Cloud), and
ArgusSen is in its sidebar.

## Language

ArgusSen uses one language for the user interface, the log and the names of its Home Assistant entities.
By default it follows Home Assistant's language (or English, if ArgusSen does not have that language yet).
An administrator can choose another language under **Settings → General → Language → Language in Home Assistant and the log**.

Each device can also show the user interface in its own language (**Language in the app on this device**); by default it
uses ArgusSen's language.

## Theme

Each device can choose its own look under **Settings → General → Display**: *Classic* (the default) or
*Classic – rounded* (the same colours and layout with rounded shapes). Only the look changes – everything works the same.

## Log

The log (Settings → Log) is shown in ArgusSen's language. It is stored in English, so changing the language
also changes the lines that are already in the log. When asking for help, switching to English first makes the
log easier for others to read.

## Security and privacy

- **Who sees what**: see [Users](#users). Only administrators see the home mode (whether you are home),
  the log, and the settings for cameras, storage and users. The status page is for everybody.
- **The integration** talks to ArgusSen with its own token, made by the app and given to Home Assistant through
  the Supervisor; it is not shown as a user. Home Assistant's video component cannot send a login, so only video
  addresses (live, playback, recordings) accept the token in the address.
- **MQTT** (only if you switch it on): the entities are sent through your MQTT broker. Everybody with access to the broker can read the
  camera still images and event images, and can switch the home mode (and thereby events) on and off – so
  access to the broker equals access to the cameras' images. Give MQTT logins only to devices you trust, or
  switch the images off under **Settings → General**. The images are not retained on the broker.
- **Backups**: Home Assistant backups of the app contain its database, including the cameras' usernames and
  passwords, and the MQTT login. Protect your backups (Home Assistant can encrypt them). Recordings and the AI
  model are not in the backups.
- **The database's own copy**: ArgusSen keeps a checked copy beside its database (`argus.db.backup`), made daily and a minute after an
  administrator changes something. If the database is found damaged at a start, the copy is used, and the damaged file is kept as
  `argus.db.damaged-<time>`. Events and changes saved after the copy are then missing; the recordings are not affected.
- **Check for update** (*Settings → General → About*) asks GitHub for the number of the newest version. It happens only when somebody presses the
  button, and nothing about your system or cameras is sent.
- **Camera connections**: Reolink's own protocol (bc) logs in without sending the password. RTSP usually uses
  digest login. Reolink's HTTPS-FLV sends the password over HTTPS without checking the camera's certificate
  (Reolink cameras use self-signed certificates), so it is the last method tried. ONVIF uses a password digest.
  Keep cameras on a network you trust (ideally a separate camera network).
  With RTSP and HTTPS-FLV the camera's address, including its password, is on the command line of the video process
  (ffmpeg) inside the app's container. Other apps cannot see it, unless an app has access to all of the machine's
  processes (e.g. system monitors such as Glances) – Reolink's own protocol (bc), tried first, does not have this.
- **What a camera sends** is unpacked by separate programs that run without rights (as "nobody") and without access to
  passwords, Home Assistant's token or the recordings. If one of them stops because of a broken stream, it is started
  again; the recording goes on in the meantime.
- **Port 8099**: closed by default. If you open it (for example for the integration on another Home Assistant), the API can be reached directly
  on your network, with ArgusSen's own login (users need a password set under Settings → Users; at most 5
  failed attempts per address and 10 per username in 15 minutes – so somebody who can reach the port can
  lock a known username out for 15 minutes). Home Assistant's own login is only used
  through the sidebar.
- **Built-in AI**: runs inside the app and only listens on 127.0.0.1. Images never leave your network.

## Troubleshooting

- **An update for ArgusSen cannot be installed** (the "Update available" badge does nothing): Home Assistant only
  creates the update for an app after it has noticed the app. On a new Home Assistant without other apps this can
  wait until the next restart. ArgusSen checks this itself a few minutes after it starts and asks Home Assistant to
  reload its Supervisor integration; if that does not help, a notification asks you to restart Home Assistant once
  (Settings → ⋮ → Restart Home Assistant).
- **Day/night mode, IR lights or the doorbell sensor do not appear for a Reolink camera**: ArgusSen sets them (and
  finds out that a camera is a doorbell) through the camera's own HTTP API – the video works without it, so a camera
  can record fine and still have none of these. Check in the **Reolink app**: the camera → *Settings → Network →
  Advanced → Server settings* (or *Port settings*) → switch on **HTTPS** (or HTTP). ArgusSen asks the camera again within an hour; the
  entities then appear by themselves. Also check that the camera is on the same local network as Home Assistant:
  ArgusSen never sends a camera's login to an address on the internet (e.g. a camera at another house reached through
  port forwarding), so such cameras get no day/night control.

## Support

Report problems at https://github.com/ArgusSen/argussen/issues
