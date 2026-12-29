#!/bin/bash
# ArgusSen as a standalone server (Docker). Settings come from environment variables; the configuration is written
# to /data/argus.json at every start. Anything else ArgusSen understands can be put in /data/argus.local.json – it is
# merged on top (for example MQTT, or "min_free_gb").
#
#   ARGUSSEN_AI               builtin (default) | external | none – the AI until another is chosen in ArgusSen (Settings → General)
#   ARGUSSEN_AI_URL           the address of your own AI server, for "external" (Blue Onyx / CodeProject.AI)
#   ARGUSSEN_PORT             the web port (default 8080)
#   ARGUSSEN_LANGUAGE         en (default), da, de, fr, sv, nb, nl – users can still choose their own in the app
#   ARGUSSEN_WEB_EVERYWHERE   true: the web version is also shown through a reverse proxy or tunnel (default false =
#                             only directly from the local network). The integration always works.
#   ARGUSSEN_TRUSTED_PROXIES  your reverse proxy's address(es), comma separated (e.g. 192.168.1.5) – its X-Forwarded-For
#                             is then used as the client's address (login lockouts, the access log)
#   TZ                        the time zone, e.g. Europe/Copenhagen
#
# Without Docker (install.sh) also: ARGUSSEN_DATA and ARGUSSEN_RECORDINGS instead of the volumes, ARGUSSEN_STORAGE_MOUNT = the
# drive with the recordings: while it is not mounted, ArgusSen waits.
#
# Volumes: /data (database, settings, AI model – back it up) and /recordings (the recordings – a local disk or a NAS).
set -e

log_info() { echo "[ArgusSen] $*"; }
log_error() { echo "[ArgusSen] ERROR: $*" >&2; }
. /opt/argus/models.sh

DATA="${ARGUSSEN_DATA:-/data}"
RECORDINGS="${ARGUSSEN_RECORDINGS:-/recordings}"
BIN=/opt/argus/argus
[ -x "${BIN}" ] || BIN=/usr/bin/argus

AI="${ARGUSSEN_AI:-builtin}"
case "${AI}" in
  builtin | external | none) ;;
  *) log_error "ARGUSSEN_AI must be builtin, external or none (not '${AI}') – no AI until one is chosen in ArgusSen"; AI=none ;;
esac

mkdir -p "${DATA}" "${RECORDINGS}"
PROXIES=$(jq -n --arg p "${ARGUSSEN_TRUSTED_PROXIES:-}" '$p | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(. != ""))')
EVERYWHERE=false
case "${ARGUSSEN_WEB_EVERYWHERE:-false}" in true|1|yes|on) EVERYWHERE=true ;; esac

jq -n --arg rec "${RECORDINGS}" --arg data "${DATA}" --arg mount "${ARGUSSEN_STORAGE_MOUNT:-}" --arg ai "${AI}" --arg ai_url "${ARGUSSEN_AI_URL:-}" --arg listen ":${ARGUSSEN_PORT:-8080}" --arg lang "${ARGUSSEN_LANGUAGE:-en}" \
  --arg tz "${TZ:-}" --argjson everywhere "${EVERYWHERE}" --argjson proxies "${PROXIES}" \
  '{storage:$rec, storage_mount:$mount, data:$data, listen:$listen, web_dir:"/opt/argus/web", ai:$ai, ai_url:$ai_url, language:$lang, timezone:$tz, web_everywhere:$everywhere, trusted_proxies:$proxies, standalone:true, cameras:[]}' > "${DATA}/argus.json.new"
if [ -s "${DATA}/argus.local.json" ]; then
  if ! jq -s '.[0] * .[1]' "${DATA}/argus.json.new" "${DATA}/argus.local.json" > "${DATA}/argus.json.merged"; then
    log_error "${DATA}/argus.local.json is not valid JSON – it is ignored"
    cp "${DATA}/argus.json.new" "${DATA}/argus.json.merged"
  fi
  mv "${DATA}/argus.json.merged" "${DATA}/argus.json.new"
fi
mv "${DATA}/argus.json.new" "${DATA}/argus.json"
chmod 600 "${DATA}/argus.json" # it can hold the MQTT password

[ ! -x /opt/argus/ai/argussen-ai ] || run_builtin_ai "${DATA}" &
log_info "Starting ArgusSen (web port ${ARGUSSEN_PORT:-8080})"
run_server "${BIN}" -config "${DATA}/argus.json"
