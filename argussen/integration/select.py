"""Selects: the day/night mode per camera – auto (the camera decides), color (always day) or black-and-white (always
night with infrared). For automations, e.g. black-and-white from sunset to sunrise, so car lights do not switch the
camera to day mode at night (blueprint "Day/night mode by the sun"). Only for cameras where ArgusSen can set it
(Reolink, and ONVIF cameras with an IR cut filter), and only for administrators."""

from __future__ import annotations

from homeassistant.components.select import SelectEntity
from homeassistant.const import EntityCategory
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback

from . import ArgusSenConfigEntry
from .api import ArgusSenError
from .entity import ArgusSenCamEntity
from .hub import ArgusSenHub, CamState


async def async_setup_entry(hass: HomeAssistant, entry: ArgusSenConfigEntry, add: AddConfigEntryEntitiesCallback) -> None:
    hub = entry.runtime_data
    if hub.admin:
        add([DayNightMode(hub, hub.all_cams[cam]) for cam in hub.day_night if cam in hub.all_cams]
            + [IRLights(hub, hub.all_cams[cam]) for cam in hub.ir if cam in hub.all_cams])


class DayNightMode(ArgusSenCamEntity, SelectEntity):
    """The camera's day/night mode, as the camera reports it (also when it is changed in the camera's own app)."""

    _attr_translation_key = "day_night"
    _attr_icon = "mdi:theme-light-dark"
    _attr_entity_category = EntityCategory.CONFIG

    def __init__(self, hub: ArgusSenHub, cam: CamState) -> None:
        super().__init__(hub, cam, "day_night")

    @property
    def available(self) -> bool:
        return self.hub.connected and self.cam.id in self.hub.day_night

    @property
    def options(self) -> list[str]:
        return self.hub.day_night.get(self.cam.id, ("", []))[1]

    @property
    def current_option(self) -> str | None:
        return self.hub.day_night.get(self.cam.id, ("", []))[0] or None

    async def async_select_option(self, option: str) -> None:
        try:
            got = await self.hub.client.set_day_night(self.cam.id, option)
        except ArgusSenError as err:
            raise HomeAssistantError(f"ArgusSen: {err}") from err
        if isinstance(got, dict) and got.get("modes"):
            self.hub.day_night[self.cam.id] = (got.get("mode") or option, list(got["modes"]))
        self.async_write_ha_state()


class IRLights(ArgusSenCamEntity, SelectEntity):
    """The camera's IR lights: auto (on in the dark) or off – e.g. off on a doorbell right next to another camera
    whose IR lights the place up (Reolink cameras)."""

    _attr_translation_key = "ir_lights"
    _attr_icon = "mdi:led-variant-on"
    _attr_entity_category = EntityCategory.CONFIG

    def __init__(self, hub: ArgusSenHub, cam: CamState) -> None:
        super().__init__(hub, cam, "ir_lights")

    @property
    def available(self) -> bool:
        return self.hub.connected and self.cam.id in self.hub.ir

    @property
    def options(self) -> list[str]:
        return self.hub.ir.get(self.cam.id, ("", []))[1]

    @property
    def current_option(self) -> str | None:
        return self.hub.ir.get(self.cam.id, ("", []))[0] or None

    async def async_select_option(self, option: str) -> None:
        try:
            got = await self.hub.client.set_ir(self.cam.id, option)
        except ArgusSenError as err:
            raise HomeAssistantError(f"ArgusSen: {err}") from err
        if isinstance(got, dict) and got.get("ir_modes"):
            self.hub.ir[self.cam.id] = (got.get("ir") or option, list(got["ir_modes"]))
        self.async_write_ha_state()
