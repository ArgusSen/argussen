"""Setting up ArgusSen: discovered automatically (the Home Assistant app), or by address and login (a separate server)."""

from __future__ import annotations

from collections.abc import Mapping
from typing import Any

import voluptuous as vol

from homeassistant.config_entries import SOURCE_HASSIO, SOURCE_IGNORE, ConfigEntry, ConfigFlow, ConfigFlowResult, OptionsFlow
from homeassistant.core import callback
from homeassistant.helpers.selector import SelectSelector, SelectSelectorConfig, SelectSelectorMode
from homeassistant.const import CONF_PASSWORD, CONF_USERNAME
from homeassistant.helpers.aiohttp_client import async_get_clientsession
from homeassistant.helpers.hassio import is_hassio
from homeassistant.helpers.service_info.hassio import HassioServiceInfo

from .api import ArgusSenAuthError, ArgusSenClient, ArgusSenError
from .const import CONF_STREAM_QUALITY, CONF_TOKEN, CONF_URL, DOMAIN


# "Add repository" in the user's own Home Assistant (my.home-assistant.io opens the right page)
ADD_REPOSITORY_URL = ("https://my.home-assistant.io/redirect/supervisor_add_addon_repository/"
                      "?repository_url=https%3A%2F%2Fgithub.com%2FArgusSen%2Fargussen")


def _clean_url(url: str) -> str:
    url = url.strip().rstrip("/")
    return url if "://" in url else "http://" + url


class ArgusSenConfigFlow(ConfigFlow, domain=DOMAIN):
    """Set up an ArgusSen server."""

    VERSION = 1

    @staticmethod
    @callback
    def async_get_options_flow(config_entry: ConfigEntry) -> OptionsFlow:
        return ArgusSenOptionsFlow()

    def __init__(self) -> None:
        self._discovered: dict[str, Any] = {}

    async def _login(self, url: str, username: str, password: str) -> tuple[str, dict[str, Any]]:
        session = async_get_clientsession(self.hass)
        token = await ArgusSenClient.login(session, url, username, password)
        return token, await ArgusSenClient(session, url, token).me()

    async def async_step_user(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        """Started by hand. On Home Assistant OS (Supervised) the ArgusSen app is looked for first and set up from here
        as well – no address or password. Otherwise (and if chosen) a separate ArgusSen server is set up."""
        if not is_hassio(self.hass):
            return await self.async_step_server()
        state, found = await self._find_app()
        if state == "found" and found:
            await self.async_set_unique_id(found.pop("unique_id"), raise_on_progress=False)
            self._abort_if_unique_id_configured()
            self._discovered = found
            return await self.async_step_hassio_confirm()
        if state == "configured":
            return self.async_abort(reason="already_configured")
        if state == "stopped":
            return self.async_abort(reason="app_not_running")
        if state == "starting":
            return self.async_abort(reason="app_starting")
        return self.async_show_menu(step_id="user", menu_options=["install_app", "server"])

    async def _find_app(self) -> tuple[str, dict[str, Any] | None]:
        """Looks for the ArgusSen app through the Supervisor. Returns "found" (with its address and token), "configured"
        (set up already), "stopped", "starting" (running, not announced yet), "none" or "unknown" (could not ask)."""
        from homeassistant.components.hassio import get_supervisor_client  # only on Home Assistant OS/Supervised

        try:
            client = get_supervisor_client(self.hass)
            announced = [d for d in await client.discovery.list() if d.service == DOMAIN]
            apps = [a for a in await client.addons.list() if a.slug == DOMAIN or a.slug.endswith("_" + DOMAIN)]
        except Exception:  # noqa: BLE001 – an older Home Assistant or Supervisor: offer both ways instead
            return "unknown", None
        configured = False
        for d in announced:  # one per installed ArgusSen app (e.g. a stable and a test version)
            try:
                url, token = f"http://{d.config['host']}:{d.config['port']}", d.config["token"]
                me = await ArgusSenClient(async_get_clientsession(self.hass), url, token).me()
            except (ArgusSenError, KeyError, TypeError):
                continue  # stopped or not answering
            uuid = getattr(d.uuid, "hex", str(d.uuid))  # as Home Assistant's own discovery writes it
            if self._entry_for_app(uuid, me.get("instance") or "", url):
                configured = True
                continue
            return "found", {"unique_id": uuid, CONF_URL: url, CONF_TOKEN: token}
        if configured:
            return "configured", None
        if not apps:
            return "none", None
        if any(a.state == "started" for a in apps):
            return "starting", None
        return "stopped", None

    async def async_step_install_app(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        """How to install the ArgusSen app (it then sets itself up)."""
        return self.async_abort(reason="install_app", description_placeholders={"url": ADD_REPOSITORY_URL})

    async def async_step_server(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        """A separate ArgusSen server: its address and an ArgusSen user."""
        errors: dict[str, str] = {}
        if user_input is not None:
            url = _clean_url(user_input[CONF_URL])
            try:
                token, me = await self._login(url, user_input[CONF_USERNAME], user_input[CONF_PASSWORD])
            except ArgusSenAuthError:
                errors["base"] = "invalid_auth"
            except ArgusSenError:
                errors["base"] = "cannot_connect"
            else:
                await self.async_set_unique_id(me.get("instance") or url)
                self._abort_if_unique_id_configured(updates={CONF_URL: url, CONF_TOKEN: token})
                return self.async_create_entry(title="ArgusSen", data={CONF_URL: url, CONF_TOKEN: token})
        schema = vol.Schema({
            vol.Required(CONF_URL, default=(user_input or {}).get(CONF_URL, "http://")): str,
            vol.Required(CONF_USERNAME, default=(user_input or {}).get(CONF_USERNAME, "")): str,
            vol.Required(CONF_PASSWORD): str,
        })
        return self.async_show_form(step_id="server", data_schema=schema, errors=errors)

    def _entry_for_app(self, uuid: str, instance: str, url: str) -> ConfigEntry | None:
        """The entry (also an ignored one) of this ArgusSen app: tied to its announcement, or – set up before 1.2.2 – to
        ArgusSen's own id, or (very early versions) only to the app's address."""
        for entry in self._async_current_entries(include_ignore=True):
            if entry.unique_id == uuid or (instance and entry.unique_id == instance) or (
                    entry.source == SOURCE_HASSIO and entry.data.get(CONF_URL) == url):
                return entry
        return None

    async def async_step_hassio(self, discovery_info: HassioServiceInfo) -> ConfigFlowResult:
        """The ArgusSen app announced itself (address and token) – at every start of the app and of Home Assistant.
        The entry is tied to the announcement (its uuid): Home Assistant then removes it by itself when the app is
        uninstalled (before 1.2.2 it was tied to ArgusSen's own id and stayed behind, retrying)."""
        cfg = discovery_info.config
        url, token = f"http://{cfg['host']}:{cfg['port']}", cfg["token"]
        try:
            me = await ArgusSenClient(async_get_clientsession(self.hass), url, token).me()
        except ArgusSenError:
            return self.async_abort(reason="cannot_connect")
        if entry := self._entry_for_app(discovery_info.uuid, me.get("instance") or "", url):
            # already set up (or ignored): tie it to the app, and keep the address and token current (new after an update)
            changed = entry.source != SOURCE_IGNORE and (
                entry.data.get(CONF_URL) != url or entry.data.get(CONF_TOKEN) != token)
            self.hass.config_entries.async_update_entry(
                entry, unique_id=discovery_info.uuid if entry.source in (SOURCE_HASSIO, SOURCE_IGNORE) else entry.unique_id,
                data={**entry.data, CONF_URL: url, CONF_TOKEN: token} if changed else entry.data)
            if changed:
                self.hass.config_entries.async_schedule_reload(entry.entry_id)
            return self.async_abort(reason="already_configured")
        await self.async_set_unique_id(discovery_info.uuid)
        self._abort_if_unique_id_configured()
        self._discovered = {CONF_URL: url, CONF_TOKEN: token}
        return await self.async_step_hassio_confirm()

    async def async_step_hassio_confirm(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        if user_input is not None:
            return self.async_create_entry(title="ArgusSen", data=self._discovered)
        self._set_confirm_only()
        return self.async_show_form(step_id="hassio_confirm")

    async def async_step_reauth(self, entry_data: Mapping[str, Any]) -> ConfigFlowResult:
        """ArgusSen no longer accepts the token (e.g. the user was logged out)."""
        return await self.async_step_reauth_confirm()

    async def async_step_reauth_confirm(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        errors: dict[str, str] = {}
        entry = self._get_reauth_entry()
        if user_input is not None:
            try:
                token, _ = await self._login(entry.data[CONF_URL], user_input[CONF_USERNAME], user_input[CONF_PASSWORD])
            except ArgusSenAuthError:
                errors["base"] = "invalid_auth"
            except ArgusSenError:
                errors["base"] = "cannot_connect"
            else:
                return self.async_update_reload_and_abort(entry, data_updates={CONF_TOKEN: token})
        schema = vol.Schema({vol.Required(CONF_USERNAME): str, vol.Required(CONF_PASSWORD): str})
        return self.async_show_form(step_id="reauth_confirm", data_schema=schema, errors=errors)


class ArgusSenOptionsFlow(OptionsFlow):
    """Options: the quality of the live video in Home Assistant's camera cards."""

    async def async_step_init(self, user_input: dict[str, Any] | None = None) -> ConfigFlowResult:
        if user_input is not None:
            return self.async_create_entry(data=user_input)
        schema = vol.Schema({
            vol.Required(CONF_STREAM_QUALITY, default=self.config_entry.options.get(CONF_STREAM_QUALITY, "sd")):
                SelectSelector(SelectSelectorConfig(options=["sd", "hd"], translation_key=CONF_STREAM_QUALITY,
                                                    mode=SelectSelectorMode.LIST)),
        })
        return self.async_show_form(step_id="init", data_schema=schema)
