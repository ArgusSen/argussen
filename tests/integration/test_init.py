"""Setting up ArgusSen and its entities."""

from types import SimpleNamespace
from uuid import UUID
from unittest.mock import AsyncMock, patch

from homeassistant import config_entries
from homeassistant.core import HomeAssistant
from homeassistant.data_entry_flow import FlowResultType
from homeassistant.helpers.service_info.hassio import HassioServiceInfo
from pytest_homeassistant_custom_component.common import MockConfigEntry

from custom_components.argussen.api import ArgusSenError
from custom_components.argussen.const import BUS_EVENT, DOMAIN


async def test_user_flow(hass: HomeAssistant, fake_server) -> None:
    # Home Assistant Container/Core: straight to the form for a separate server
    result = await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_USER})
    assert result["type"] is FlowResultType.FORM and result["step_id"] == "server"
    result = await hass.config_entries.flow.async_configure(
        result["flow_id"], {"url": "192.168.1.20:8080", "username": "admin", "password": "secret12"})
    assert result["type"] is FlowResultType.CREATE_ENTRY
    assert result["data"] == {"url": "http://192.168.1.20:8080", "token": "tok"}
    assert result["result"].unique_id == "abc123"


APP_UUID = UUID("3c96c07e47d64e79b5f1b2008c77d479")
APP = SimpleNamespace(service="argussen", addon="1a2b_argussen", uuid=APP_UUID,
                     config={"host": "1a2b-argussen", "port": 8099, "token": "t1"})


def supervisor(announced, apps, fail=False):
    """Home Assistant OS with these ArgusSen announcements and apps (as the Supervisor lists them)."""
    client = SimpleNamespace(discovery=SimpleNamespace(list=AsyncMock(return_value=announced)),
                             addons=SimpleNamespace(list=AsyncMock(return_value=apps)))
    get = patch("homeassistant.components.hassio.get_supervisor_client",
                side_effect=RuntimeError("no Supervisor") if fail else None, return_value=client)
    return patch("custom_components.argussen.config_flow.is_hassio", return_value=True), get


async def user_flow(hass: HomeAssistant, announced, apps, fail=False):
    a, b = supervisor(announced, apps, fail)
    with a, b:
        return await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_USER})


async def test_user_flow_finds_the_app(hass: HomeAssistant, fake_server) -> None:
    """'Add integration' on Home Assistant OS sets up the running app – no address or password."""
    info = HassioServiceInfo(config=APP.config, name="ArgusSen", slug="1a2b_argussen", uuid=APP_UUID.hex)
    waiting = await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_HASSIO}, data=info)
    assert waiting["step_id"] == "hassio_confirm"  # the app is also under "Discovered"
    result = await user_flow(hass, [APP], [SimpleNamespace(slug="1a2b_argussen", state="started")])
    assert result["type"] is FlowResultType.FORM and result["step_id"] == "hassio_confirm"
    result = await hass.config_entries.flow.async_configure(result["flow_id"], {})
    assert result["type"] is FlowResultType.CREATE_ENTRY
    assert result["data"] == {"url": "http://1a2b-argussen:8099", "token": "t1"}
    assert result["result"].unique_id == APP_UUID.hex  # tied to the app: removed with it by Home Assistant
    await hass.async_block_till_done()
    # the waiting "Discovered" is gone (the same ArgusSen)
    assert not [f for f in hass.config_entries.flow.async_progress_by_handler(DOMAIN) if f["flow_id"] == waiting["flow_id"]]


async def test_user_flow_app_already_set_up(hass: HomeAssistant, fake_server) -> None:
    for unique_id in ("abc123", APP_UUID.hex):  # set up before 1.2.2 (ArgusSen's own id) and after (the app's)
        entry = MockConfigEntry(domain=DOMAIN, source=config_entries.SOURCE_HASSIO, unique_id=unique_id,
                                data={"url": "http://1a2b-argussen:8099", "token": "t1"})
        entry.add_to_hass(hass)
        result = await user_flow(hass, [APP], [SimpleNamespace(slug="1a2b_argussen", state="started")])
        assert result["type"] is FlowResultType.ABORT and result["reason"] == "already_configured"
        await hass.config_entries.async_remove(entry.entry_id)


async def test_discovery_ties_old_entries_to_the_app(hass: HomeAssistant, fake_server) -> None:
    """Entries made before 1.2.2 (ArgusSen's own id, or none at all) are tied to the app's announcement when it comes
    – then Home Assistant removes them with the app. The address and token are kept current, no new "Discovered"."""
    for old_id in ("abc123", None):
        entry = MockConfigEntry(domain=DOMAIN, source=config_entries.SOURCE_HASSIO, unique_id=old_id,
                                data={"url": "http://1a2b-argussen:8099", "token": "old"})
        entry.add_to_hass(hass)
        info = HassioServiceInfo(config=APP.config, name="ArgusSen", slug="1a2b_argussen", uuid=APP_UUID.hex)
        result = await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_HASSIO}, data=info)
        assert result["type"] is FlowResultType.ABORT and result["reason"] == "already_configured"
        assert entry.unique_id == APP_UUID.hex and entry.data["token"] == "t1"
        assert not hass.config_entries.flow.async_progress_by_handler(DOMAIN)
        await hass.config_entries.async_remove(entry.entry_id)
    # an app the user chose to ignore stays ignored
    ignored = MockConfigEntry(domain=DOMAIN, source=config_entries.SOURCE_IGNORE, unique_id="abc123", data={})
    ignored.add_to_hass(hass)
    info = HassioServiceInfo(config=APP.config, name="ArgusSen", slug="1a2b_argussen", uuid=APP_UUID.hex)
    result = await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_HASSIO}, data=info)
    assert result["type"] is FlowResultType.ABORT and ignored.unique_id == APP_UUID.hex


async def test_entry_of_an_uninstalled_app_is_removed(hass: HomeAssistant, fake_server) -> None:
    """An entry left behind by an ArgusSen app that is no longer installed is removed; while the app is installed (only
    stopped), or the Supervisor cannot be asked, or for a separate server, it stays and is tried again."""
    def entry(source=config_entries.SOURCE_HASSIO, url="http://6ab60262-argussen:8099"):
        e = MockConfigEntry(domain=DOMAIN, source=source, unique_id=None, data={"url": url, "token": "t"})
        e.add_to_hass(hass)
        return e
    cases = [  # (kind of entry, apps the Supervisor lists, Supervisor fails, removed?)
        ("app", [SimpleNamespace(slug="core_ssh")], False, True),
        ("app", [SimpleNamespace(slug="6ab60262_argussen")], False, False),
        ("app", [], True, False),
        ("server", [], False, False),
    ]
    with patch("custom_components.argussen.api.ArgusSenClient.me", side_effect=ArgusSenError("gone")):
        for kind, apps, fail, removed in cases:  # one entry at a time (the first setup loads every entry there is)
            e = entry() if kind == "app" else entry(source=config_entries.SOURCE_USER, url="http://192.168.1.20:8080")
            a, b = supervisor([], apps, fail)
            with patch("custom_components.argussen.is_hassio", return_value=True), b:
                assert not await hass.config_entries.async_setup(e.entry_id)
                await hass.async_block_till_done()
            assert (hass.config_entries.async_get_entry(e.entry_id) is None) is removed, (e.data, apps, fail)
            if not removed:
                await hass.config_entries.async_remove(e.entry_id)


async def test_user_flow_app_stopped_or_starting(hass: HomeAssistant, fake_server) -> None:
    result = await user_flow(hass, [], [SimpleNamespace(slug="1a2b_argussen", state="stopped")])
    assert result["type"] is FlowResultType.ABORT and result["reason"] == "app_not_running"
    result = await user_flow(hass, [], [SimpleNamespace(slug="local_argussen", state="started")])
    assert result["type"] is FlowResultType.ABORT and result["reason"] == "app_starting"
    # announced, but not answering yet
    with patch("custom_components.argussen.api.ArgusSenClient.me", side_effect=ArgusSenError("starting")):
        result = await user_flow(hass, [APP], [SimpleNamespace(slug="1a2b_argussen", state="started")])
    assert result["type"] is FlowResultType.ABORT and result["reason"] == "app_starting"


async def test_user_flow_without_the_app(hass: HomeAssistant, fake_server) -> None:
    """No ArgusSen app: a choice between how to install it and a separate server – also if the Supervisor cannot be asked."""
    for fail in (False, True):
        result = await user_flow(hass, [], [SimpleNamespace(slug="core_mosquitto", state="started")], fail=fail)
        assert result["type"] is FlowResultType.MENU and result["menu_options"] == ["install_app", "server"]
    result = await hass.config_entries.flow.async_configure(result["flow_id"], {"next_step_id": "install_app"})
    assert result["type"] is FlowResultType.ABORT and result["reason"] == "install_app"
    assert "github.com%2FArgusSen%2Fargussen" in result["description_placeholders"]["url"]
    result = await user_flow(hass, [], [])
    result = await hass.config_entries.flow.async_configure(result["flow_id"], {"next_step_id": "server"})
    assert result["type"] is FlowResultType.FORM and result["step_id"] == "server"
    result = await hass.config_entries.flow.async_configure(
        result["flow_id"], {"url": "192.168.1.20:8080", "username": "admin", "password": "secret12"})
    assert result["type"] is FlowResultType.CREATE_ENTRY and result["data"]["url"] == "http://192.168.1.20:8080"


async def test_hassio_discovery(hass: HomeAssistant, fake_server) -> None:
    info = HassioServiceInfo(config={"host": "1a2b-argussen", "port": 8099, "token": "t1"}, name="ArgusSen",
                             slug="1a2b_argussen", uuid="u1")
    result = await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_HASSIO}, data=info)
    assert result["type"] is FlowResultType.FORM and result["step_id"] == "hassio_confirm"
    result = await hass.config_entries.flow.async_configure(result["flow_id"], {})
    assert result["type"] is FlowResultType.CREATE_ENTRY
    assert result["data"]["url"] == "http://1a2b-argussen:8099"
    await hass.async_block_till_done()
    # the app announces itself again with a new token: the entry is updated, no new one
    info2 = HassioServiceInfo(config={"host": "1a2b-argussen", "port": 8099, "token": "t2"}, name="ArgusSen",
                              slug="1a2b_argussen", uuid="u1")
    result = await hass.config_entries.flow.async_init(DOMAIN, context={"source": config_entries.SOURCE_HASSIO}, data=info2)
    assert result["type"] is FlowResultType.ABORT and result["reason"] == "already_configured"
    assert hass.config_entries.async_entries(DOMAIN)[0].data["token"] == "t2"


async def test_entities_and_events(hass: HomeAssistant, fake_server) -> None:
    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()

    assert hass.states.get("camera.driveway") is not None
    assert hass.states.get("binary_sensor.driveway_motion").state == "off"
    assert hass.states.get("binary_sensor.driveway_person").state == "off"
    assert hass.states.get("switch.argussen_home_mode").state == "off"
    assert hass.states.get("sensor.driveway_latest_event").attributes["event_id"] == 7

    fired = []
    hass.bus.async_listen(BUS_EVENT, lambda e: fired.append(e.data))
    # motion, then an event with a person and a car that goes on, then ends
    await fake_server.queue.put(("cam", {"id": "street", "name": "Street", "online": True, "motion": True}))
    await fake_server.queue.put(("event", {"id": 8, "cam": "street", "start": "2026-11-20T15:00:00+01:00",
                                           "end": "0001-01-01T00:00:00Z", "labels": ["car", "person"], "score": 0.9,
                                           "boxes": [], "keep": False, "ongoing": True}))
    await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.street_motion").state == "on"
    assert hass.states.get("binary_sensor.street_person").state == "on"
    assert hass.states.get("binary_sensor.street_car").state == "on"
    assert hass.states.get("event.street_detection").attributes["event_type"] in ("car", "person")
    assert fired and fired[-1]["new_labels"] == ["car", "person"] and fired[-1]["ongoing"]

    await fake_server.queue.put(("event", {"id": 8, "cam": "street", "start": "2026-11-20T15:00:00+01:00",
                                           "end": "2026-11-20T15:00:20+01:00", "labels": ["car", "person"], "score": 0.9,
                                           "boxes": [], "keep": False, "ongoing": False}))
    await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.street_person").state == "off"
    assert hass.states.get("sensor.street_latest_event").attributes["event_id"] == 8
    assert fired[-1]["ongoing"] is False and fired[-1]["new_labels"] == []

    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_stream_quality(hass: HomeAssistant, fake_server) -> None:
    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    cam = hass.data["camera"].get_entity("camera.driveway")
    assert (await cam.stream_source()).endswith("/api/live/driveway/sub/index.m3u8?token=t")  # SD by default
    result = await hass.config_entries.options.async_init(entry.entry_id)
    result = await hass.config_entries.options.async_configure(result["flow_id"], {"stream_quality": "hd"})
    assert result["type"] is FlowResultType.CREATE_ENTRY
    await hass.async_block_till_done()
    cam = hass.data["camera"].get_entity("camera.driveway")
    assert "/api/live/driveway/main/" in await cam.stream_source()
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_camera_active_switch(hass: HomeAssistant, fake_server) -> None:
    """A switch per camera ("Active"), also for cameras that are switched off – for automations."""
    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    assert hass.states.get("switch.driveway_active").state == "on"
    garage = hass.states.get("switch.garage_active")
    assert garage is not None and garage.state == "off"  # switched off: the switch is there, the camera is not
    assert hass.states.get("camera.garage") is None
    await hass.services.async_call("switch", "turn_on", {"entity_id": "switch.garage_active"}, blocking=True)
    fake_server.enable.assert_called_once_with("garage", True)
    assert hass.states.get("switch.garage_active").state == "on"
    # ArgusSen reports that the cameras changed: the integration is set up again
    await fake_server.queue.put(("cameras", {"changed": True}))
    await hass.async_block_till_done()
    assert hass.config_entries.async_get_entry(entry.entry_id).state is config_entries.ConfigEntryState.LOADED
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_day_night_select(hass: HomeAssistant, fake_server) -> None:
    """A day/night select per camera ArgusSen can set (driveway), none for the others; it follows ArgusSen."""
    import asyncio
    from datetime import timedelta
    from unittest.mock import patch
    from homeassistant.util import dt as dt_util
    from pytest_homeassistant_custom_component.common import async_fire_time_changed

    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    sel = hass.states.get("select.driveway_day_night_mode")
    assert sel is not None and sel.state == "auto", sel
    assert sel.attributes["options"] == ["auto", "color", "blackwhite"]
    assert hass.states.get("select.street_day_night_mode") is None
    await hass.services.async_call("select", "select_option",
                                   {"entity_id": "select.driveway_day_night_mode", "option": "blackwhite"}, blocking=True)
    fake_server.day_night.assert_called_once_with("driveway", "blackwhite")
    assert hass.states.get("select.driveway_day_night_mode").state == "blackwhite"

    async def settle(check):
        for _ in range(20):  # the stream is read in the background
            await hass.async_block_till_done()
            if check():
                return
            await asyncio.sleep(0.05)

    # changed in the camera's own app: ArgusSen reports it
    await fake_server.queue.put(("daynight", {"id": "driveway", "mode": "color", "modes": ["auto", "color", "blackwhite"]}))
    await settle(lambda: hass.states.get("select.driveway_day_night_mode").state == "color")
    assert hass.states.get("select.driveway_day_night_mode").state == "color"
    # two cameras get day/night control just after ArgusSen started: ONE reload, 10 s later
    with patch.object(hass.config_entries, "async_schedule_reload") as reload:
        await fake_server.queue.put(("daynight", {"id": "street", "mode": "auto", "modes": ["auto", "blackwhite"]}))
        await fake_server.queue.put(("daynight", {"id": "garage", "mode": "auto", "modes": ["auto", "color"]}))
        await settle(lambda: False)
        assert not reload.called
        async_fire_time_changed(hass, dt_util.utcnow() + timedelta(seconds=11))
        await hass.async_block_till_done()
        reload.assert_called_once_with(entry.entry_id)
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_restart_required_repair(hass: HomeAssistant, fake_server) -> None:
    """The app put new files on disk: "Restart required" under Repairs, and its button restarts Home Assistant."""
    from homeassistant.helpers import issue_registry as ir
    from custom_components.argussen import restart

    marker = restart.MARKER
    old = marker.read_text() if marker.exists() else None
    try:
        marker.write_text("aaaa\n")
        entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
        entry.add_to_hass(hass)
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
        await restart.async_check_files(hass)  # nothing changed
        assert ir.async_get(hass).async_get_issue(DOMAIN, restart.ISSUE) is None
        from homeassistant.components import persistent_notification
        persistent_notification.async_create(hass, "restart", "ArgusSen", restart.NOTIFICATION)  # the app's notification
        marker.write_text("bbbb\n")  # the app installed a new version
        await restart.async_check_files(hass)
        assert ir.async_get(hass).async_get_issue(DOMAIN, restart.ISSUE) is not None
        await hass.async_block_till_done()
        assert restart.NOTIFICATION not in persistent_notification._async_get_or_create_notifications(hass)

        calls = []
        hass.services.async_register("homeassistant", "restart", lambda call: calls.append(call))
        from custom_components.argussen.repairs import async_create_fix_flow
        flow = await async_create_fix_flow(hass, restart.ISSUE, None)
        flow.hass = hass
        result = await flow.async_step_init()
        assert result["step_id"] == "confirm"
        await flow.async_step_confirm({})
        await hass.async_block_till_done()
        assert calls, "Home Assistant was not restarted"
        assert await hass.config_entries.async_unload(entry.entry_id)
    finally:
        if old is None:
            marker.unlink(missing_ok=True)
        else:
            marker.write_text(old)


async def test_zones(hass: HomeAssistant, fake_server) -> None:
    """A zone: a binary sensor (on while something is in it) and an event entity; areas to ignore get none."""
    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.driveway_path").state == "off"
    assert hass.states.get("event.driveway_path_detection") is not None
    assert not [s for s in hass.states.async_entity_ids() if "i1" in s or "ignore" in s]
    fired = []
    hass.bus.async_listen(BUS_EVENT, lambda e: fired.append(e.data))
    ev = {"id": 9, "cam": "driveway", "start": "2026-11-23T10:00:00+01:00", "end": "0001-01-01T00:00:00Z",
          "labels": ["person"], "score": 0.9, "boxes": [], "keep": False, "ongoing": True, "zones": ["z1"]}
    await fake_server.queue.put(("event", ev))
    await hass.async_block_till_done()
    on = hass.states.get("binary_sensor.driveway_path")
    assert on.state == "on" and on.attributes["objects"] == ["person"]
    assert hass.states.get("event.driveway_path_detection").attributes["event_type"] == "person"
    assert fired[-1]["zones"] == ["z1"] and fired[-1]["zone_names"] == ["Path"]
    await fake_server.queue.put(("event", dict(ev, ongoing=False, end="2026-11-23T10:00:30+01:00")))
    await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.driveway_path").state == "off"
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_device_triggers(hass: HomeAssistant, fake_server) -> None:
    """Automation → Trigger → Device → a camera: "Person detected", and per zone "Person came into Path"."""
    from homeassistant.components.device_automation import DeviceAutomationType
    from homeassistant.helpers import device_registry as dr
    from homeassistant.setup import async_setup_component
    from pytest_homeassistant_custom_component.common import async_get_device_automations, async_mock_service

    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    device = dr.async_get(hass).async_get_device(identifiers={(DOMAIN, "abc123_driveway")})
    triggers = await async_get_device_automations(hass, DeviceAutomationType.TRIGGER, device.id)
    types = {(t["type"], t.get("subtype")) for t in triggers if t["domain"] == DOMAIN}
    assert ("person", None) in types and ("motion", None) in types and ("zone_person", "Path") in types
    hub_device = dr.async_get(hass).async_get_device(identifiers={(DOMAIN, "abc123")})
    assert not [t for t in await async_get_device_automations(hass, DeviceAutomationType.TRIGGER, hub_device.id) if t["domain"] == DOMAIN]

    calls = async_mock_service(hass, "test", "automation")
    assert await async_setup_component(hass, "automation", {"automation": [
        {"trigger": {"platform": "device", "domain": DOMAIN, "device_id": device.id, "type": "person"},
         "action": {"service": "test.automation", "data": {"what": "person"}}},
        {"trigger": {"platform": "device", "domain": DOMAIN, "device_id": device.id, "type": "zone_person", "subtype": "Path", "zone_id": "z1"},
         "action": {"service": "test.automation", "data": {"what": "zone"}}},
        {"trigger": {"platform": "device", "domain": DOMAIN, "device_id": device.id, "type": "car"},
         "action": {"service": "test.automation", "data": {"what": "car"}}},
    ]})
    await hass.async_block_till_done()
    await fake_server.queue.put(("event", {"id": 11, "cam": "driveway", "start": "2026-11-23T10:00:00+01:00",
                                           "end": "0001-01-01T00:00:00Z", "labels": ["person"], "score": 0.9, "boxes": [],
                                           "keep": False, "ongoing": True, "zones": ["z1"]}))
    await hass.async_block_till_done()
    assert sorted(c.data["what"] for c in calls) == ["person", "zone"]  # no car
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_blueprint(hass: HomeAssistant, fake_server) -> None:
    """The blueprint "notify when something is detected": the right camera, objects and zone (the phone is replaced)."""
    import pathlib
    from homeassistant.helpers import device_registry as dr
    from homeassistant.setup import async_setup_component
    from pytest_homeassistant_custom_component.common import async_mock_service

    src = None
    for p in (pathlib.Path(__file__).parents[1] / "argus/blueprints/notify.yaml",
              pathlib.Path(__file__).parents[2] / "argussen/blueprints/notify.yaml",
              pathlib.Path(__file__).parents[1].parent / "argus/blueprints/notify.yaml"):
        if p.exists():
            src = p.read_text()
    assert src, "blueprint not found"
    # the phone: a test service instead of the mobile app's device action
    start = src.index("  - device_id: !input phone")
    end = src.index("  - delay:")
    src = src[:start] + """  - action: test.automation
    data:
      title: "{{ trigger.event.data.camera_name }}"
      message: "{{ found }}"
      image: "{{ '/api/camera_proxy/' ~ camera_entity if camera_entity else '' }}"
""" + src[end:]
    src = src.replace("    phone:\n      name:", "    phone_unused:\n      name:")
    bp = pathlib.Path(hass.config.path("blueprints/automation/argussen/notify.yaml"))
    bp.parent.mkdir(parents=True, exist_ok=True)
    await hass.async_add_executor_job(bp.write_text, src)

    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    device = dr.async_get(hass).async_get_device(identifiers={(DOMAIN, "abc123_driveway")})
    calls = async_mock_service(hass, "test", "automation")
    assert await async_setup_component(hass, "automation", {"automation": [
        {"use_blueprint": {"path": "argussen/notify.yaml", "input": {
            "camera": device.id, "objects": ["person", "car"], "zone": "", "phone_unused": "x", "pause": 0}}},
        {"use_blueprint": {"path": "argussen/notify.yaml", "input": {
            "camera": device.id, "objects": ["person"], "zone": "binary_sensor.driveway_path", "phone_unused": "x", "pause": 0}}},
    ]})
    await hass.async_block_till_done()

    def ev(i, cam, labels, zones):
        return ("event", {"id": i, "cam": cam, "start": "2026-11-23T10:00:00+01:00", "end": "0001-01-01T00:00:00Z",
                          "labels": labels, "score": 0.9, "boxes": [], "keep": False, "ongoing": True, "zones": zones})
    await fake_server.queue.put(ev(21, "street", ["person"], []))     # another camera: nothing
    await fake_server.queue.put(ev(22, "driveway", ["bicycle"], []))  # not chosen: nothing
    await fake_server.queue.put(ev(23, "driveway", ["person"], []))   # person, not in the zone: only the first
    await fake_server.queue.put(ev(24, "driveway", ["car"], ["z1"]))  # car in the zone: only the first (the zone counts persons)
    await fake_server.queue.put(ev(25, "driveway", ["person"], ["z1"]))  # person in the zone: both
    import asyncio
    for _ in range(20):  # the stream is read in the background
        await hass.async_block_till_done()
        if len(calls) >= 4:
            break
        await asyncio.sleep(0.05)
    got = [c.data["message"] for c in calls]
    assert got.count("Person") == 3 and got.count("Car") == 1 and len(got) == 4, got
    assert all(c.data["title"] == "Driveway" for c in calls)
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_day_night_blueprint(hass: HomeAssistant, fake_server) -> None:
    """The blueprint "day/night mode by the sun": night mode at night, the chosen day mode in the daytime, nothing
    when the camera already has the mode; the sun triggers with minute offsets are accepted."""
    import pathlib
    from datetime import timedelta
    from homeassistant.setup import async_setup_component
    from homeassistant.util import dt as dt_util

    src = None
    for p in (pathlib.Path(__file__).parents[1] / "argus/blueprints/daynight.yaml",
              pathlib.Path(__file__).parents[2] / "argussen/blueprints/daynight.yaml",
              pathlib.Path(__file__).parents[1].parent / "argus/blueprints/daynight.yaml"):
        if p.exists():
            src = p.read_text()
    assert src, "blueprint not found"
    bp = pathlib.Path(hass.config.path("blueprints/automation/argussen/daynight.yaml"))
    bp.parent.mkdir(parents=True, exist_ok=True)
    await hass.async_add_executor_job(bp.write_text, src)

    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()

    def sun(rise_h: float, set_h: float) -> None:
        now = dt_util.utcnow()
        hass.states.async_set("sun.sun", "below_horizon" if rise_h < set_h else "above_horizon", {
            "next_rising": (now + timedelta(hours=rise_h)).isoformat(),
            "next_setting": (now + timedelta(hours=set_h)).isoformat()})

    sun(3, 15)  # the middle of the night
    assert await async_setup_component(hass, "automation", {"automation": [
        {"id": "dn", "alias": "dn", "use_blueprint": {"path": "argussen/daynight.yaml", "input": {
            "cameras": ["select.driveway_day_night_mode"], "night_offset": 30, "day_offset": -30, "day_mode": "color"}}},
    ]})
    await hass.async_block_till_done()
    assert hass.states.get("automation.dn").state == "on"
    dn = fake_server.day_night

    async def run() -> None:
        await hass.services.async_call("automation", "trigger", {"entity_id": "automation.dn", "skip_condition": False},
                                       blocking=True)
        await hass.async_block_till_done()

    await run()
    dn.assert_called_once_with("driveway", "blackwhite")
    assert hass.states.get("select.driveway_day_night_mode").state == "blackwhite"
    dn.reset_mock()
    await run()  # already in night mode: the camera is left alone
    dn.assert_not_called()
    sun(20, 5)  # the middle of the day
    await run()
    dn.assert_called_once_with("driveway", "color")
    dn.reset_mock()
    sun(0.25, 12)  # 15 minutes before sunrise: day mode starts 30 minutes before
    hass.states.async_set("select.driveway_day_night_mode", "blackwhite",
                          hass.states.get("select.driveway_day_night_mode").attributes)
    await run()
    dn.assert_called_once_with("driveway", "color")
    dn.reset_mock()
    sun(10, 23.75)  # 15 minutes after sunset: night mode starts 30 minutes after
    hass.states.async_set("select.driveway_day_night_mode", "color",
                          hass.states.get("select.driveway_day_night_mode").attributes)
    await run()
    dn.assert_not_called()
    # the select comes back (ArgusSen or the integration restarted) in the night: set once, without a trigger by hand
    sun(3, 15)
    attrs = hass.states.get("select.driveway_day_night_mode").attributes
    hass.states.async_set("select.driveway_day_night_mode", "unavailable", attrs)
    await hass.async_block_till_done()
    dn.assert_not_called()
    hass.states.async_set("select.driveway_day_night_mode", "color", attrs)
    await hass.async_block_till_done()
    dn.assert_called_once_with("driveway", "blackwhite")
    dn.reset_mock()
    # a camera without forced night mode (only auto/color) is left alone at night
    hass.states.async_set("select.driveway_day_night_mode", "color", {**attrs, "options": ["auto", "color"]})
    await run()
    dn.assert_not_called()
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_doorbell(hass: HomeAssistant, fake_server) -> None:
    """A doorbell camera: a binary sensor (on while pressed), a doorbell event entity and a device trigger – the
    other cameras get none of them."""
    from unittest.mock import patch as _patch

    from homeassistant.components.device_automation import DeviceAutomationType
    from homeassistant.helpers import device_registry as dr
    from homeassistant.setup import async_setup_component
    from pytest_homeassistant_custom_component.common import async_get_device_automations, async_mock_service

    from .conftest import CAMS

    cams = [dict(c, doorbell=True) if c["id"] == "street" else c for c in CAMS]
    with _patch("custom_components.argussen.api.ArgusSenClient.cameras", return_value=cams):
        entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
        entry.add_to_hass(hass)
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.street_doorbell").state == "off"
    assert hass.states.get("event.street_doorbell") is not None
    assert hass.states.get("binary_sensor.driveway_doorbell") is None and hass.states.get("event.driveway_doorbell") is None

    street = dr.async_get(hass).async_get_device(identifiers={(DOMAIN, "abc123_street")})
    driveway = dr.async_get(hass).async_get_device(identifiers={(DOMAIN, "abc123_driveway")})
    types = {t["type"] for t in await async_get_device_automations(hass, DeviceAutomationType.TRIGGER, street.id) if t["domain"] == DOMAIN}
    assert "doorbell" in types
    assert "doorbell" not in {t["type"] for t in await async_get_device_automations(hass, DeviceAutomationType.TRIGGER, driveway.id)}
    calls = async_mock_service(hass, "test", "automation")
    assert await async_setup_component(hass, "automation", {"automation": [
        {"trigger": {"platform": "device", "domain": DOMAIN, "device_id": street.id, "type": "doorbell"},
         "action": {"service": "test.automation", "data": {"what": "rang"}}},
    ]})
    await hass.async_block_till_done()

    # pressed: the live state turns the sensor on, the event (label doorbell) fires the event entity and the trigger
    await fake_server.queue.put(("cam", {"id": "street", "online": True, "motion": False, "ringing": True}))
    await fake_server.queue.put(("event", {"id": 21, "cam": "street", "start": "2026-12-08T14:13:45+01:00",
                                           "end": "2026-12-08T14:14:00+01:00", "labels": ["doorbell"], "score": 0,
                                           "boxes": [], "keep": False, "ongoing": False, "zones": []}))
    await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.street_doorbell").state == "on"
    assert hass.states.get("event.street_doorbell").attributes["event_type"] == "ring"
    assert [c.data["what"] for c in calls] == ["rang"]
    # the detection event entity of the camera ignores the doorbell label
    assert hass.states.get("event.street_detection").state == "unknown"
    await fake_server.queue.put(("cam", {"id": "street", "online": True, "motion": False, "ringing": False}))
    await hass.async_block_till_done()
    assert hass.states.get("binary_sensor.street_doorbell").state == "off"
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_day_night_blueprint_lights(hass: HomeAssistant, fake_server) -> None:
    """The blueprint with lights in the room: at night colour while a light is on (changes as soon as it is switched),
    night mode when they are off; in the daytime the lights do not matter."""
    import pathlib
    from datetime import timedelta
    from homeassistant.setup import async_setup_component
    from homeassistant.util import dt as dt_util

    src = None
    for p in (pathlib.Path(__file__).parents[1] / "argus/blueprints/daynight.yaml",
              pathlib.Path(__file__).parents[2] / "argussen/blueprints/daynight.yaml",
              pathlib.Path(__file__).parents[1].parent / "argus/blueprints/daynight.yaml"):
        if p.exists():
            src = p.read_text()
    assert src, "blueprint not found"
    bp = pathlib.Path(hass.config.path("blueprints/automation/argussen/daynight.yaml"))
    bp.parent.mkdir(parents=True, exist_ok=True)
    await hass.async_add_executor_job(bp.write_text, src)
    dn = fake_server.day_night
    dn.side_effect = lambda cam, mode: {"id": cam, "mode": mode, "modes": ["auto", "color", "blackwhite"]}

    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()

    def sun(rise_h: float, set_h: float) -> None:
        now = dt_util.utcnow()
        hass.states.async_set("sun.sun", "below_horizon" if rise_h < set_h else "above_horizon", {
            "next_rising": (now + timedelta(hours=rise_h)).isoformat(),
            "next_setting": (now + timedelta(hours=set_h)).isoformat()})

    sun(3, 15)  # night
    hass.states.async_set("light.kitchen", "off")
    hass.states.async_set("switch.lamp", "off")
    assert await async_setup_component(hass, "automation", {"automation": [
        {"id": "dnl", "alias": "dnl", "use_blueprint": {"path": "argussen/daynight.yaml", "input": {
            "cameras": ["select.driveway_day_night_mode"], "lights": ["light.kitchen", "switch.lamp"],
            "night_offset": 30, "day_offset": -30, "day_mode": "auto"}}},
    ]})
    await hass.async_block_till_done()

    async def run() -> None:
        await hass.services.async_call("automation", "trigger", {"entity_id": "automation.dnl", "skip_condition": False},
                                       blocking=True)
        await hass.async_block_till_done()

    await run()
    dn.assert_called_once_with("driveway", "blackwhite")
    dn.reset_mock()
    hass.states.async_set("switch.lamp", "on")  # a light is switched on: colour at once (no run by hand)
    await hass.async_block_till_done()
    dn.assert_called_once_with("driveway", "color")
    dn.reset_mock()
    hass.states.async_set("light.kitchen", "on")  # a second one: nothing to change
    await hass.async_block_till_done()
    dn.assert_not_called()
    hass.states.async_set("switch.lamp", "off")
    await hass.async_block_till_done()
    dn.assert_not_called()  # the kitchen light is still on
    hass.states.async_set("light.kitchen", "off")  # the last one off: night mode again
    await hass.async_block_till_done()
    dn.assert_called_once_with("driveway", "blackwhite")
    dn.reset_mock()
    sun(20, 5)  # daytime: the day mode, lights or not
    hass.states.async_set("light.kitchen", "on")
    await hass.async_block_till_done()
    dn.assert_called_once_with("driveway", "auto")
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_ir_lights_select(hass: HomeAssistant, fake_server) -> None:
    """The IR lights select (auto/off): only on cameras with IR control, sets the camera, follows ArgusSen's messages."""
    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    st = hass.states.get("select.driveway_ir_lights")
    assert st.state == "auto" and st.attributes["options"] == ["auto", "off"]
    assert hass.states.get("select.street_ir_lights") is None
    await hass.services.async_call("select", "select_option", {"entity_id": "select.driveway_ir_lights", "option": "off"},
                                   blocking=True)
    fake_server.ir.assert_called_once_with("driveway", "off")
    assert hass.states.get("select.driveway_ir_lights").state == "off"
    # changed in the camera's own app: ArgusSen's message moves the select back
    await fake_server.queue.put(("daynight", {"id": "driveway", "mode": "auto", "modes": ["auto", "color", "blackwhite"],
                                              "ir": "auto", "ir_modes": ["auto", "off"]}))
    await hass.async_block_till_done()
    assert hass.states.get("select.driveway_ir_lights").state == "auto"
    assert hass.states.get("select.driveway_day_night_mode").state == "auto"
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_find_device_new_and_old_home_assistant(hass: HomeAssistant) -> None:
    """Home Assistant 2026.12+: async_get_device_by_identifier with the config entry (async_get_device is deprecated
    there); older Home Assistant: async_get_device."""
    from unittest.mock import MagicMock, patch as _patch

    from custom_components.argussen.hub import find_device

    new = MagicMock(spec=["async_get_device_by_identifier", "async_get_device"])
    with _patch("custom_components.argussen.hub.dr.async_get", return_value=new):
        find_device(hass, (DOMAIN, "abc123_driveway"), "entry1")
    new.async_get_device_by_identifier.assert_called_once_with((DOMAIN, "abc123_driveway"), "entry1")
    new.async_get_device.assert_not_called()
    old = MagicMock(spec=["async_get_device"])
    with _patch("custom_components.argussen.hub.dr.async_get", return_value=old):
        find_device(hass, (DOMAIN, "abc123_driveway"), "entry1")
    old.async_get_device.assert_called_once_with(identifiers={(DOMAIN, "abc123_driveway")})


async def test_device_trigger_camera_new_device_registry(hass: HomeAssistant, fake_server) -> None:
    """Home Assistant 2026.12+: a device has one config entry (config_entry_id) – the device triggers find the camera
    by it (config_entries is deprecated there)."""
    from types import SimpleNamespace
    from unittest.mock import patch as _patch

    from custom_components.argussen.device_trigger import _camera

    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    assert await hass.config_entries.async_setup(entry.entry_id)
    await hass.async_block_till_done()
    dev = SimpleNamespace(id="d1", config_entry_id=entry.entry_id, identifiers={(DOMAIN, "abc123_driveway")})
    reg = SimpleNamespace(async_get=lambda device_id: dev)
    with _patch("custom_components.argussen.device_trigger.dr.async_get", return_value=reg):
        found = _camera(hass, "d1")
    assert found is not None and found[0] == entry.entry_id and found[1] == "driveway"
    assert await hass.config_entries.async_unload(entry.entry_id)


async def test_storage_mounted_again(hass: HomeAssistant, fake_server) -> None:
    """ArgusSen says the Home Assistant storage holding the recordings fails (a USB drive pulled out and put back): the
    integration asks Supervisor to mount it again – once, not again within 2 minutes, and only on Home Assistant OS."""
    from types import SimpleNamespace
    from unittest.mock import AsyncMock, patch as _patch

    reload_mount = AsyncMock()
    client = SimpleNamespace(mounts=SimpleNamespace(reload_mount=reload_mount))
    entry = MockConfigEntry(domain=DOMAIN, data={"url": "http://x:8099", "token": "t"}, unique_id="abc123")
    entry.add_to_hass(hass)
    with _patch("custom_components.argussen.hub.is_hassio", return_value=True), \
            _patch("homeassistant.components.hassio.get_supervisor_client", return_value=client), \
            _patch("custom_components.argussen.hub.time", SimpleNamespace(monotonic=lambda: 5.0)):  # a machine that has just started
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
        await fake_server.queue.put(("storage", {"storage_low": False, "drive_down": ""}))
        await hass.async_block_till_done()
        reload_mount.assert_not_called()
        await fake_server.queue.put(("storage", {"storage_low": False, "drive_down": "usb_test"}))
        await hass.async_block_till_done()
        reload_mount.assert_awaited_once_with("usb_test")
        await fake_server.queue.put(("storage", {"storage_low": False, "drive_down": "usb_test"}))
        await hass.async_block_till_done()
        assert reload_mount.await_count == 1  # not again within 2 minutes
    assert await hass.config_entries.async_unload(entry.entry_id)

    # not Home Assistant OS (e.g. a separate server): nothing to ask
    reload_mount.reset_mock()
    with _patch("custom_components.argussen.hub.is_hassio", return_value=False), \
            _patch("homeassistant.components.hassio.get_supervisor_client", return_value=client):
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
        await fake_server.queue.put(("storage", {"storage_low": False, "drive_down": "usb_test"}))
        await hass.async_block_till_done()
    reload_mount.assert_not_called()
    assert await hass.config_entries.async_unload(entry.entry_id)
