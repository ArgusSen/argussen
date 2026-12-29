# Changelog

## 1.3.0
- **ArgusSen without Home Assistant**: the standalone server is here – with Docker, or installed directly on Debian 13 / Ubuntu 24.04 (a virtual
  machine, an LXC container or a PC). The same ArgusSen with its own users, on amd64 and 64-bit ARM. See the README.
- **About 40 % less CPU and a third of the memory**: ArgusSen now records and shows the cameras' video itself, instead of running two video
  programs (ffmpeg) per camera. Measured with six cameras: 8.6 instead of 15.2 % of one processor core, 175 instead of 550 MB. The files are
  the same as before, picture for picture. ffmpeg is still used for RTSP and FLV connections and for clips. A drive that hangs or is full
  no longer interrupts the live view or the events.
- **The app starts faster** and an open overview costs the server half as much: a camera's picture is fetched every 2 seconds
  while something moves and about every 6 seconds otherwise. Live video is as before.
- **Overview on a wide screen**: the latest events are beside the cameras instead of below them, so the camera pictures are larger.
- **Easier start**: with no cameras, the overview has an *Add camera* button. The time lines can be used with the arrow keys, and the log
  keeps the older lines you loaded. The live view stays fast after a camera has reconnected.
- **Security**: the programs that unpack what cameras send run without rights – they cannot read passwords, tokens or recordings.
  Guesses at a password count even when many come at the same moment. Open live views end within 20 seconds when a user is
  logged out or loses the camera. A camera whose address is changed needs its password again. The database can only be read by ArgusSen.
- **Fixed**: changing day/night or the IR lights was reported as failed on some Reolink cameras (RLC-820A, E1 Pro) although it worked –
  they answer late, and with an error. ArgusSen now reads back what the camera is set to.
- **Survives more faults**: the database is checked at every start, and a checked copy is kept beside it (daily, and a minute after a change by
  an administrator). A damaged database – e.g. after a power cut – is replaced by its copy instead of stopping ArgusSen. If ArgusSen itself falls
  over or stops answering, it is started again by itself. *Status* says when the database's disk is full.
- **Fixed**: when a NAS stopped answering just as an event's picture was saved, the motion detection of all cameras and the app stood still until it
  came back. They now go on. The change to the local fallback also takes about 7 instead of 23 seconds with six cameras, and the empty files
  such an outage leaves behind are removed, so the playback cannot stop at them.
- **Fixed**: an event could not be downloaded as a clip when one of its minutes was left empty or damaged by a power cut.
- **Security**: the built-in AI and the program that makes clips also run without rights now.
- **Fixed**: deleting an event while it was still going on lost what followed; screens left quickly could keep playing unseen.
- **Sound** (asked for by many): each camera can record its sound and play it live – switched on per camera under
  *Settings → Cameras → (camera) → Who may see it and operation*. **Off by default**, and ArgusSen warns before it is
  switched on (recording sound is restricted by law in many countries). AAC sound (all newer Reolink cameras) is stored as it
  comes, so it costs no extra CPU; other sound is converted to AAC. The player starts muted – press the speaker button.
- **New settings page**: the cameras with their pictures and shortcuts to sound, AI and zones; storage, users, general and the log as
  small tiles above (the log shows whether anything is wrong right now). On a phone each camera is a row that unfolds when tapped.
- **Searching for cameras** covers the /22 around ArgusSen's address (before: only its own network), so cameras in a neighbouring network
  or VLAN are found too. The Status page shows how each camera is fetched (e.g. *recording via bc*).
- **Rounded look**: each device can choose *Classic – rounded* under *Settings → General → Display*. Only the look changes; *Classic* is the default.
- **The Live page is live**: every camera as real video, as smooth as the camera sends it (often 15 pictures a second), about 0.3 s behind – instead of a
  still picture every 1.5–3 seconds. It costs the server next to nothing. With less data to spare, switch it off for a device under
  *Settings → General → Display*, or use the overview.
- **Layouts on the Live page**: all the same size, or 1, 2 or 4 large ones with the others small around them – they always fill the screen, also with 16
  cameras. Hold a camera and drop it on another, and they change places. One or two large ones play in full resolution on a big screen. The layout and
  the order are remembered on each device; the overview keeps its own.
- **Search the network for cameras** is now a large, coloured button when you add a camera – it was easy to miss.
- **Fixed**: the camera search also went through Docker's own networks inside the machine. With other Docker programs beside ArgusSen it took up to
  30 seconds and could miss cameras.
- **What comes from each camera**: *Settings → (camera) → Status* shows both streams' codec, picture size, measured pictures and bits per second, sound,
  since when it is online and how much of today is recorded. *Status* shows how busy the graphics chip is when the AI runs on it.
- The standalone server's *Status* shows the memory that is really in use, as Proxmox does – before, files Linux only keeps ready were counted too.
  It also shows ArgusSen's own use on machines with an older Docker setup (cgroup v1), as many NASes have.
- **Fixed**: a USB drive that failed within the first 100 seconds after the machine started was only mounted again on the next try, 2 minutes later.
- Texts put right in all seven languages, e.g. how long recordings stay when a camera is deleted (it follows your own setting).
- **About** under *Settings → General*: ArgusSen's version, licence and links, and whether a newer version is out. GitHub is asked for its number only when you
  press *Check for update* (the button did nothing in a browser before).
- **Settings as tiles**: General, Storage, Users and each camera look like the settings page itself – press a tile, and its settings appear below.
- **Smooth fast playback**: from 4× recordings play in SD – a phone cannot decode HD that fast and stood still every few
  seconds. At 2× and slower it is HD again, at the same time. Press *HD* to keep HD at any speed (e.g. on a fast PC).
- **A NAS that hangs no longer piles up work**: while a storage check on a drive that does not answer is still waiting,
  no new check is started. Before, a NAS that hung for a day or more could in the end stop ArgusSen.
  If the old check still hangs after 10 minutes, one new is tried, so a NAS that was mounted again is found.
- **ArgusSen's own built-in AI, with a third of the CPU use**: a small program made for ArgusSen replaces Blue Onyx, which is
  no longer developed. `rf-detr-n` is rebuilt for it: about 65 % less CPU per picture, an answer in a third of the time and less
  than half the memory (100 MB instead of 230), with the same finds within one or two in a hundred. The new model (27 MB) is
  downloaded at the first start and the old one is removed. Your own AI server works as before.
- **The AI is chosen in ArgusSen**: *Settings → General → AI* – none, built-in or your own AI server. It takes effect at once, without a restart. Until
  you choose there, the app's configuration in Home Assistant counts as before – nothing to do after the update. Without AI, motion makes the
  events, and the objects you had chosen come back with the AI.
- **AI on an Intel graphics chip** – *Settings → General → AI → AI on the graphics chip*, off by default: the built-in AI runs on the chip in an Intel processor
  (5th generation or newer), which takes about 97 % of the AI's work off the processor. Measured on a Core i3-6100: 6.5 instead of 243 ms of
  processor time per picture. The driver is downloaded when it is switched on; if the chip cannot be used, the processor is, and *Status* says why.
- **More detail** – a new choice per camera under *Settings → Cameras → (camera) → Motion and AI*, off by default: the AI gets the
  full-resolution picture in two halves and finds people further away. It uses about three times the AI's CPU while something moves.
- **The AI model `rt-detrv2-s` is gone**, and with it the option *Built-in AI model*: it used five times the CPU of `rf-detr-n` and took more
  things for cars. If you had chosen it, `rf-detr-n` is used from now on – nothing to do.
- **Fixed: AI confidence below 50 %** (*Settings → Cameras → (camera) → Motion and AI*) had no effect – the AI left those finds out.
  If a camera is set lower than 50 %, it may give more events now.
- **Fixed: events that did not end** – an event stayed open when its camera was cut off in the middle of it, or when the AI
  answered just after the motion had stopped. It now ends with the last motion, and continues if the camera is back within 30 s.
- Security: built with Go 1.27.5, which fixes four known weaknesses in Go's own web and JSON code.
- **Only USB drives and other local disks are mounted again by the integration** – not a NAS share, which reconnects by
  itself; re-mounting it while the NAS was slow or down also cut off other apps using the same share.
- The cleanup's log line says "free on the storage" instead of "on the NAS" (also for Home Assistant's disk and USB drives).
- Documentation: the integration's cameras and media browser can be seen by every Home Assistant user – the camera
  choices per user only apply inside ArgusSen.

## 1.2.5
- **USB drives**: recordings can now go to a USB drive or another local disk, not only to Home Assistant's own disk
  or a NAS. Add the drive in Home Assistant under *Settings → System → Storage → Add storage* (type *Local disk*,
  usage *Media*, Supervisor 2026.10.1 or newer) and choose it in ArgusSen under *Settings → Storage*. If the drive is
  unplugged, ArgusSen records on Home Assistant's own disk meanwhile and moves the recordings over when it is back.
  Home Assistant keeps a pulled-out drive mounted (but dead); the ArgusSen integration asks it to mount the drive again,
  so it is used again by itself once it is plugged back in.
- **Safer storage check** (also for a NAS): ArgusSen now writes a small test file to see that the storage really works,
  instead of only looking at it – a drive that answers but cannot be written to is noticed. A full drive still counts
  as present, so old recordings are cleaned up as usual.
- **Fixed**: when the storage could not be written to, ArgusSen could take it for a camera problem and switch the
  camera's connection method (e.g. from Reolink's own protocol to RTSP). Errors on the storage no longer do that.
- Log lines about the storage say "the storage" instead of "the NAS".

## 1.2.4
- **Fixed: memory use grew over time** – since 1.2.0, the video process behind the fast live view grew by about 50 MB a
  day for every camera stream (2 per camera), until the stream was restarted. On a system with several cameras that
  could add up to hundreds of MB after a few days. The cause was an index ffmpeg kept for every video frame without
  needing it; it is switched off, and the processes now stay at about 20–30 MB each (measured over a night: the growth
  dropped by about 95 %). Updating is enough – nothing to change.
- **Day/night mode from Home Assistant**: each camera gets the select **Day/night mode** – *Auto*, *Color* or
  *Black and white* – for Reolink cameras (their own HTTP API, also older firmware that only speaks old TLS) and ONVIF
  cameras with an IR cut filter. New blueprint **"ArgusSen – day/night mode by the sun"**: black and white from a while
  after sunset, color (or Auto) from around sunrise – so car lights cannot switch a camera to day mode at night. For an
  indoor camera, choose the room's lights: at night the camera stays in color while one of them is on, and changes as
  soon as it is switched. ArgusSen never changes the mode by itself.
- **IR lights**: the select **IR lights** (*Auto* or *Off*) per Reolink camera – e.g. off on a doorbell right next to
  another camera that lights the place up.
- **Doorbell**: ArgusSen sees when someone presses a Reolink doorbell's button (found by itself; no extra connection to
  the doorbell when it uses Reolink's own protocol). In Home Assistant: the binary sensor **Doorbell** (on while
  pressed), a doorbell event entity and the device trigger *"Someone rang the doorbell"*; the notify blueprint can
  send a message with the picture when someone rings. In ArgusSen every press is an event (*Doorbell*) that can be
  played back. The Reolink integration is no longer needed for this.
- **ArgusSen in the sidebar of every Home Assistant user** – Home Assistant cannot make that a choice, so ArgusSen
  decides who gets in: only Home Assistant administrators, as before, until an administrator switches on *Home Assistant
  users who are not administrators may use ArgusSen* (*Settings → Users*). It is **off** after the update; the others
  only see "ArgusSen is only for administrators". Switched on, they see the cameras chosen for them (none at first).
- Security: ArgusSen only sends a camera's login to its HTTP API (day/night, IR, doorbell) on the local network – never
  to a camera that is reached over the internet.
- The AI models are also downloaded from ArgusSen's own mirror (with the same checksums) if Hugging Face does not answer.
- Home Assistant 2026.12: the integration uses the new device lookup (the old one is deprecated), and ArgusSen reads
  the new ingress header (X-Forwarded-Prefix) – both still work with older Home Assistant.

## 1.2.3
Easier to find your way in recordings, and a little lighter – nothing to do when upgrading.
- **Drag on the timeline and the event bar**: press on the line and drag – the time and the video follow your finger
  (or mouse) while you drag, and play on from where you let go. A tap still jumps as before, and the event marks on the
  timeline still open the event.
- **The time sits on the white mark**: the time being shown (or LIVE) is now a small label right on the white line of
  the timeline and the event bar, instead of at the top right – also on phones, which did not show it for events
  before. It follows the mark while you drag.
- **Number of events per day**: on the Events page each day shows how many events it had ("Today · 9 events"). The
  number follows the chosen camera and filter, and is right also for a day that is only partly loaded.
- **The storage page opens at once**: the expected space was worked out from the newest recordings on the drive each
  time the page opened (about a second on a network drive). It is now measured in the background every 5 minutes.
- **Less AI work during long events**: once the AI has confirmed an event (e.g. a person), pictures go to the AI every
  2 seconds instead of every second while the event lasts. The start of an event is just as fast.

## 1.2.2
Lighter, and video in Home Assistant's Mac app – nothing to do when upgrading, and nothing changes in how ArgusSen works
or what it finds.
- **Video in Home Assistant's Mac app** (issue #3): the Mac app has no MediaSource, which both the fast live view and
  the player for recordings need – so live said "This device cannot play the video" and events "The recording is no
  longer stored". Where MediaSource is missing, ArgusSen now uses the device's own video player (as Home Assistant's
  own camera cards do). Events also say the real reason when a video cannot be shown – "no longer stored" only when
  it is gone.
- **"Add integration → ArgusSen" finds the app**: on Home Assistant OS it now finds the running ArgusSen app and sets
  it up with one click – no address or password. If the app is not installed or not running, it says what to do. The
  address and login are only for ArgusSen on a separate server (before, that form was all you got).
- **"Van" is now called "Van/truck"**: the AI models cannot tell a van from a truck (both are "truck" to them), so trucks
  and buses were already counted here – the name now says so (in the app, Home Assistant and the blueprint; entity IDs
  such as `binary_sensor.…_van` are unchanged).
- **Uninstalling the app removes its integration entry**: before, ArgusSen stayed under *Devices & services* with
  "failed to set up, retrying". The entry is now tied to the app, so Home Assistant removes it together with the app;
  entries left behind earlier are removed by themselves.
- **The AI model is no longer downloaded at every start**: Blue Onyx looked for the model next to its own program, so
  at every start of the app it downloaded its own copy from Hugging Face (about 120 MB, without ArgusSen's fixed
  version and checksum) – and without internet the built-in AI did not start. It now uses ArgusSen's checked file:
  measured on Home Assistant, a restart downloads nothing (before: 140 MB) and the first start half as much
  (115 MB instead of 255 MB). Kind to SD cards and slow connections; the old copy is removed.
- **The built-in AI uses less than half the CPU**: ONNX Runtime's threads kept spinning between pictures (ArgusSen asks
  about once a second while there is motion). They now sleep in between – measured 816–841 → 313–401 ms of CPU per
  picture, with the same answers just as fast.
- **Motion detection is three times faster** per frame (eight pixels are added at a time) with exactly the same result.
- **Less work for every camera**: frame buffers are reused instead of made anew five times a second per camera, Reolink
  streams are put together without copying every packet again, and the fast live view reads each frame straight into
  one buffer. Measured with four cameras: the camera work of the server uses 43 % less CPU and makes 89 % fewer memory
  allocations (with an overview open all the time: 18 % less CPU – the still images take the same work as before).

## 1.2.1
- A camera's new name is shown at once – in the overview, on the Status page and in Home Assistant. Before, the old
  name stayed until ArgusSen was restarted (issue #2).

## 1.2.0

Upgrading from 1.1.x: nothing to do – cameras, users, settings, zones and events are kept. Home Assistant asks for a
restart afterwards, because the integration is updated.

### Live view and playback
- **Fast live view**: live video is about a quarter of a second behind the camera instead of 2–3 seconds – close to the
  camera maker's own app. The picture is passed on as it comes (no re-encoding, no extra load); if a browser cannot use
  it, the live view falls back to the old way by itself. Recordings, events and the Home Assistant camera entities work
  as before.
- **PTZ – turn the camera**: cameras that can pan and tilt (e.g. Reolink E1, other brands through ONVIF) get a *PTZ*
  button in the live view with arrows (and zoom where the camera has it). ArgusSen stops the camera by itself if the
  connection is lost. Administrators can save **positions** (e.g. "Door"); everybody who may see the camera can send it
  there with one tap.
- **One player on a PC**: an event opened from the timeline keeps the video's size and place, with the same rows under
  it – the event's bar instead of the whole day – and the time being played at the top.
- **Mouse wheel on a PC**: zoom on the video (around the pointer; drag to move), 1 minute per step on the timeline and
  10 seconds on an event's bar (up = later).
- **More compact timeline**: the camera is a menu next to the days, and *Go to live* sits beside them – nothing moves
  when you leave the live view, and the video gets more room on a phone.
- **Save image**: a small button by the video saves the picture shown right now as JPG (full size when HD is shown).
- The playback speed goes up to 16× (64× is gone – browsers cannot play faster, so it only jumped in jerks).

### Events
- **A time axis on a PC**: the events as cards on both sides of one time axis (zigzag), every camera in its own colour,
  a legend to show *All* or one camera, and long pauses written on the axis. *Settings → General → Events as a time
  axis* switches back to the classic list (remembered per device). Phones keep the list.
- **Pick day** shows the events up to the end of that day; **Select** marks several events to protect – or, for
  administrators, delete – at once; a **camera menu** shows the events of one camera (and *Load older events* goes
  further back for it).
- When an event plays on a PC, the camera's events that day are beside it, with small pictures.
- Pictures in the lists are fetched only when they come into sight.

### For every user
- **Your own order of the cameras**: hold a camera in the overview, drag it and let go – saved at once, for that user
  only, on every phone and PC. The administrators' order (*Settings → Cameras → Change order*) is the default;
  *Settings → General → Use the default order* goes back to it. Home Assistant keeps the default order.
- **Status for everybody**: users who are not administrators see the Status page for their own cameras (the home mode
  stays for administrators only).

### Settings and look
- Settings are **cards**: one column on a phone; on a PC two columns (General) or one centred card.
- Clearer texts: "Language in Home Assistant and the log" and "Language in the app on this device", "click" on a PC,
  "this device"; red and green buttons have a contrast of at least 4.5:1.

### Lighter and safer
- About 9 MB less memory per camera (motion analysis decodes the small picture with one thread – 35 → 26 MB per camera,
  the same CPU). Still images are made once per camera and second and shared by everybody who looks (overview, Home
  Assistant, MQTT).
- The app fetches nothing while it is hidden (another tab, the phone in your pocket) and catches up at once when shown;
  camera tiles out of sight are not refreshed; fewer needless requests in the background.
- A fast live view whose connection hangs gives up its place after 20 seconds; a stop command a PTZ camera did not get
  is sent again.
- Documentation: the live delay and the camera's *I-frame interval* (some newer Reolink models send a key frame only
  every 2–4 seconds – set it to 1 second for the quickest live view).

## 1.1.1
- **H.265 (HEVC) cameras** (e.g. 4K Reolink like the RLC-820A): live view and playback in HD now work in browsers and
  apps that can decode H.265 – most newer PCs (Chrome, Edge) and phones. The video player (hls.js) is updated to 1.6.19.
- The blueprint: if you have changed it yourself, your changes are now kept also after the next restart of the app.

## 1.1.0
- Searching the network: a network bigger than /22 (e.g. a /16) is searched as the /22 around the machine, so cameras
  in a neighbouring range are found without typing it.
- **Most space for ArgusSen**: a limit in GB under *Settings → Storage* – the oldest recordings are deleted when it is
  passed (never around protected events). The Status page shows how much ArgusSen uses (of the limit) and the free
  space of the whole disk.
- **Zones**: up to 3 zones and 3 areas to ignore per camera, drawn on a picture from the camera (*Settings → Cameras →
  camera → Zones*). Events get the zones they were in ("Person · Driveway"); areas to ignore are left out of motion
  and AI (fewer false events, less CPU). In Home Assistant every zone gets a binary sensor (on while something is in it)
  and an event entity, and `argussen_event` has `zones`. The live view can show the zones (button *Zones*).
- **Blueprint "ArgusSen – notify when something is detected"**: choose camera, objects, zone and phone – a message
  with the camera picture. The app puts it into Home Assistant; `argussen_event` has `device_id`.
- **Device triggers** for automations: choose a camera under *Trigger → Device* and pick "Person detected", "Car
  detected" … or, with zones, "Person came into Driveway". `argussen_event` also has `zone_new`.
- **The order of the cameras**: hold a camera in the overview for half a second and drag the cameras into place
  (administrators), or use *Settings → Cameras → Change order*. The order is used in the overview, live view and
  timeline for all users.
- After an update of the app, **"Restart required"** is shown under *Settings → Repairs* with a button that restarts
  Home Assistant – like other integrations (instead of a notification; the first installation still uses one).
- **A switch per camera in Home Assistant, "Active"**: switch cameras on and off in automations (requested in issue #1).
- Wide panorama cameras (e.g. Reolink Duo): the sub stream may now be up to about 1.3 megapixels (any shape, up to
  2560 pixels wide) instead of at most 1280 pixels wide.
- The events list remembers where you were when you go back from an event; *Show log* is only in *Settings*.
- **Playback**: the controls stay fixed above the menu and the video fits the screen; one speed control
  (− 1× +) from ½× to 64× everywhere. Protect, download and delete as icons in the events list.
- **On a PC**: all pages use the full width, the live view fills the screen, the timeline shows the day's events to
  the right of the video, and full screen has its own button bar (SD/HD, speed).
- Clearer texts: important instructions in bold, help texts and headings easier to read.
- The Status page in Home Assistant shows what the app itself uses (CPU and RAM), not the whole machine.
- The integration has its own icon in Home Assistant.
- Google's automatic test of the phone app is shown as such in the access log (not as a refused login).

## 1.0.0
- First stable version.
- The old app options `sub_days`, `main_hours` and `event_days` (replaced in 0.9.0 by Settings → Storage in
  ArgusSen) are removed. Upgrading from a version before 0.9.0 with those options set? Check the retention under
  Settings → Storage after the upgrade.

## 0.10.1
- Searching the network: the brand is shown for more cameras (D-Link, Hikvision, Dahua, Axis, TP-Link …), the search
  is sent twice (answers over wifi get lost), and a camera that only answers RTSP is asked for ONVIF directly – so
  it is no longer shown as "unknown".
- Documentation: live video on a dashboard.

## 0.10.0
- **The ArgusSen integration for Home Assistant.** The app installs it by itself; after one restart of Home Assistant,
  ArgusSen is shown under *Discovered* and is set up with one click. Cameras with live video in every Home Assistant
  camera card, motion and object sensors, event entities and `argussen_event` for automations, the latest event,
  the home mode, "storage almost full", event recordings in the media browser, and the action *Protect event*.
- For ArgusSen on a separate server, the integration is also available through HACS.
- MQTT is now an option (`mqtt`, off by default) – with the integration it is not needed.
- Camera cards use the light SD stream by default; HD can be chosen in the integration's options.

## 0.9.7
- Events from motion alone no longer show "0 %".

## 0.9.6
- In Home Assistant in a phone's web browser, the bottom menu was hidden below the screen (Home Assistant makes the
  frame as tall as the screen including the address bar). ArgusSen now fits itself to the visible part.

## 0.9.5
- The default retention follows the storage: on Home Assistant's own disk below 128 GB, SD is kept 3 days and HD
  only around events (one 5 MP camera takes about 84 GB with 14 days SD + 24 hours HD); on a bigger disk or a network
  drive 14 days SD and 24 hours HD. Events are kept 30 days. **Use the default** under Settings → Storage goes back to it.

## 0.9.4
- The overview no longer shows "0 of 0 online" with a green dot before the first camera is added.

## 0.9.3
- No false "ERROR … Service not enabled" in the log when there is no MQTT broker.
- A new installation no longer logs "Recordings are kept … (set by the app options)".

## 0.9.2
- On a new Home Assistant, updates for ArgusSen could not be installed until Home Assistant was restarted (Home
  Assistant had not created the app's update entity). ArgusSen now checks this a few minutes after it starts and asks
  Home Assistant to reload its Supervisor integration – or shows a notification asking for one restart.

## 0.9.1
- Input fields and drop-down lists are dark grey with white text, like the rest of ArgusSen (they were white).
- The app's info tab tells you to choose the AI under Configuration before the first start.

## 0.9.0
**When upgrading:**
- The retention is now set in ArgusSen (Settings → Storage). Your values from the app options `sub_days`,
  `main_hours` and `event_days` are copied in at the first start, so no recordings are deleted early.
- Home Assistant users who are not administrators no longer see all cameras: they get what you choose for new
  Home Assistant users. **Check Settings → Users** and give each user the cameras they should see.
- The ArgusSen phone app needs the matching version (changes are now always sent as JSON).

Fixes from an independent code review:
- **Full disk protection** on every storage place (Home Assistant's own disk keeps 10 %, at least 10 GB, free):
  the oldest recordings are deleted first, never those around protected events. Warning on the Status page and
  the new entity `binary_sensor.argussen_storage_low`.
- **Home Assistant users** are linked by their Home Assistant id (not the name): an HA user can no longer take
  over an ArgusSen account with the same name, and renaming in HA keeps the user.
- **New Home Assistant users see no cameras** until an administrator chooses (or turns on "New Home Assistant
  users see all cameras" under Settings → Users). HA administrators see all.
- **Camera images via MQTT are no longer retained** on the broker, and can be switched off
  (Settings → General). DOCS has a new "Security and privacy" section.
- Login: the same response time whether a user exists or not; at most 10 failed attempts per username as well as
  5 per address; expired sessions are deleted.
- The connection test no longer sends a saved password to a new address.
- At most 2 clips are made at the same time, each at most 15 minutes.
- Only administrators can remove the protection of an event and see the home mode.
- Requests that change something must be JSON; security headers and a Content-Security-Policy on the web pages.
- Reolink's automatic method order is now bc → rtsp → flv (FLV sends the password without a certificate check).
- **Events from motion** – also without AI: choose "Motion" under the camera's Motion and AI.
- **How long recordings are kept** is set in ArgusSen (Settings → Storage), with the expected space – the app
  options `sub_days`, `main_hours` and `event_days` are removed.
- After a change of storage, the old recordings can still be played back and are deleted when they expire.
- Clearer help when a connection test fails, a message when the browser cannot play H.265, and admin rights of
  Home Assistant users are shown as set in Home Assistant.
- Changed rights of Home Assistant users apply at once (not after up to 5 minutes).
- When the storage is full of protected recordings only, the disk guard checks every 10 minutes instead of
  every 30 seconds (less load on a NAS).
- A hint when both Motion and AI objects are chosen (every motion then becomes an event).
- Tests for login, ingress trust, Home Assistant users, access per camera, the disk guard and the upgrade.

## 0.8.0
- Cameras of other brands: new camera types **ONVIF** (the main and sub stream are found automatically) and
  **RTSP address** (with presets for Hikvision, Dahua/Amcrest/Lorex, Axis, TP-Link Tapo/VIGI, Uniview and Foscam).
  Reolink cameras keep their optimised connection.
- **Search the network for cameras** when adding a camera (ONVIF discovery and RTSP), also on another network.
- The connection test shows the size and codec of both streams and warns about H.265.
- Fixed: deleting a camera did not remove it from Home Assistant.

## 0.7.0
- All code, identifiers and the database are now in English (existing data is migrated automatically on first start).
- New entity IDs with the prefix `argussen_` (for example `camera.argussen_door`, `switch.argussen_home_mode`,
  `binary_sensor.argussen_door_car`). The old `argus_*` entities are removed – update dashboards and automations.
- Direct links are `#camera/<id>`, `#event/<id>`, `#latest/<id>` and `#events` (the old links still work).
- Built-in AI: the model is pinned to a fixed version and its checksum is verified; Blue Onyx only listens on 127.0.0.1.
- The local fallback folder is now `/data/local`.
- One language for everything: ArgusSen follows Home Assistant's language by default (the user interface, the log
  and the entity names). An administrator can choose another language under Settings → General → Language, and each
  device can still choose its own. The option `ha_language` is removed.
- The log is stored in English and shown in the chosen language (also older lines after a language change).

## 0.6.0
- The app is available in English, German, French, Danish, Swedish, Norwegian and Dutch
  (Settings → General → Language; automatic by default).
- New option `ha_language`: language of the entity names in Home Assistant (entity IDs are unchanged).
- The log is written in English.
- The `ai` option values are now `none`, `external` and `builtin`.
- All documentation is in English.

## 0.5.3
- Camera settings are split into four sections, each with its own Save button.
- The bottom menu is shown on every page.

## 0.5.2
- Clearer logo: lighter aperture and eight larger eyes.

## 0.5.1
- The name ArgusSen is used everywhere in the app.
- Fixed: the Status page stopped and the Overview was blank when no cameras were added yet.

## 0.5.0
- New look: "Peacock" colour theme (petrol/turquoise) and a new logo – an aperture surrounded by twelve eyes,
  after Argus, the giant with a hundred eyes.

## 0.4.2
- Icon, documentation and English/Danish option texts. No personal defaults (AI address) in the code.

## 0.4.1
- Local fallback: if the network share (NAS) stops responding, recording continues on the
  local disk and is moved to the NAS when it is back. Oldest HD is deleted first when space runs low.
- Storage location is chosen inside ArgusSen (Settings → Storage).
- Settings is now a button in the bottom menu.

## 0.2.0
- Built-in AI (Blue Onyx + ONNX Runtime). The model is downloaded on first use.

## 0.1.0
- First test version: recording, live view, events, Home Assistant login and MQTT.
