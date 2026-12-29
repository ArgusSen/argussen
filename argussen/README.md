# ArgusSen – NVR for Home Assistant

Records your surveillance cameras 24/7, finds people, cars, vans and bicycles with AI, and shows live video,
a timeline and events right in the Home Assistant sidebar. Everything stays on your own hardware.

## Start

1. Turn on **Show in sidebar**, and press **Start**. There is nothing you need to fill in on the Configuration tab.
2. **Restart Home Assistant** once (a notification reminds you). Then add **ArgusSen** under
   *Settings → Devices & services → Discovered* – its cameras, sensors and events come to Home Assistant.

## Then, in ArgusSen

Open **ArgusSen** in the sidebar:

- **Cameras**: *Settings → Add camera → Search the network for cameras*. Reolink, ONVIF and RTSP cameras are supported.
- **Storage**: *Settings → Storage* – where recordings are stored (Home Assistant's own disk, a USB drive or a network drive)
  and for how long they are kept.
- **AI**: *Settings → General → AI* – none (events come from motion), built-in (needs a fairly fast machine; the model is
  downloaded the first time) or your own AI server (Blue Onyx or CodeProject.AI).

See the **Documentation** tab for everything else, and the **changelog** for what is new.
