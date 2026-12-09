"""ArgusSen – NVR for Home Assistant: cameras, live video, events and recordings."""

from __future__ import annotations

import logging
from urllib.parse import urlparse

from homeassistant.config_entries import SOURCE_HASSIO, ConfigEntry
from homeassistant.const import Platform
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import ConfigEntryAuthFailed, ConfigEntryNotReady
from homeassistant.helpers import config_validation as cv
from homeassistant.helpers.aiohttp_client import async_get_clientsession
from homeassistant.helpers.hassio import is_hassio
from homeassistant.helpers.typing import ConfigType

from .api import ArgusSenAuthError, ArgusSenClient, ArgusSenError
from .const import CONF_TOKEN, CONF_URL, DOMAIN
from .hub import ArgusSenHub
from .restart import async_remember_files
from .services import async_setup_services
from .views import ArgusSenClipView

_LOGGER = logging.getLogger(__name__)

PLATFORMS = [
    Platform.BINARY_SENSOR, Platform.CAMERA, Platform.EVENT, Platform.IMAGE, Platform.SELECT, Platform.SENSOR,
    Platform.SWITCH,
]

CONFIG_SCHEMA = cv.config_entry_only_config_schema(DOMAIN)

type ArgusSenConfigEntry = ConfigEntry[ArgusSenHub]


async def async_setup(hass: HomeAssistant, config: ConfigType) -> bool:
    """Services and the clip view (shared by all ArgusSen servers)."""
    async_setup_services(hass)
    hass.http.register_view(ArgusSenClipView(hass))
    await async_remember_files(hass)
    return True


async def async_setup_entry(hass: HomeAssistant, entry: ArgusSenConfigEntry) -> bool:
    """Connect to one ArgusSen server."""
    client = ArgusSenClient(async_get_clientsession(hass), entry.data[CONF_URL], entry.data[CONF_TOKEN])
    try:
        me = await client.me()
    except ArgusSenAuthError as err:
        raise ConfigEntryAuthFailed from err
    except ArgusSenError as err:
        if await _app_uninstalled(hass, entry):
            # left behind by an ArgusSen app that is no longer installed: it can never answer again
            _LOGGER.info("The ArgusSen app at %s is no longer installed – its entry is removed", entry.data[CONF_URL])
            hass.async_create_task(hass.config_entries.async_remove(entry.entry_id))
            raise ConfigEntryNotReady("The ArgusSen app is no longer installed") from err
        raise ConfigEntryNotReady(f"ArgusSen is not answering: {err}") from err
    hub = ArgusSenHub(hass, entry, client, me)
    try:
        await hub.async_setup()
    except ArgusSenAuthError as err:
        raise ConfigEntryAuthFailed from err
    except ArgusSenError as err:
        raise ConfigEntryNotReady(f"ArgusSen is not answering: {err}") from err
    entry.runtime_data = hub
    entry.async_on_unload(entry.add_update_listener(_options_changed))
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    return True


async def _app_uninstalled(hass: HomeAssistant, entry: ArgusSenConfigEntry) -> bool:
    """True only when the Supervisor says that the ArgusSen app this entry was set up for is not installed any more.
    (Home Assistant removes the entry itself when an app is uninstalled – but not entries made before 1.2.2, nor while
    Home Assistant was not running.) A stopped app, or a Supervisor that cannot be asked, keeps the entry."""
    if entry.source != SOURCE_HASSIO or not is_hassio(hass):
        return False
    slug = (urlparse(entry.data[CONF_URL]).hostname or "").replace("-", "_")  # the app's host name is its slug
    if not slug.endswith("_" + DOMAIN):
        return False
    from homeassistant.components.hassio import get_supervisor_client  # only on Home Assistant OS/Supervised

    try:
        apps = await get_supervisor_client(hass).addons.list()
    except Exception:  # noqa: BLE001 – not sure: keep the entry
        return False
    return all(app.slug != slug for app in apps)


async def _options_changed(hass: HomeAssistant, entry: ArgusSenConfigEntry) -> None:
    """The options changed (e.g. SD/HD): set the cameras up again."""
    await hass.config_entries.async_reload(entry.entry_id)


async def async_unload_entry(hass: HomeAssistant, entry: ArgusSenConfigEntry) -> bool:
    """Disconnect."""
    await entry.runtime_data.async_stop()
    return await hass.config_entries.async_unload_platforms(entry, PLATFORMS)
