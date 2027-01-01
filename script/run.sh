#!/usr/bin/with-contenv bashio
# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-homeconnect2mqtt Authors.
# Home Assistant add-on entrypoint for go-homeconnect2mqtt.
#
# Reads the user's add-on options (/data/options.json) via bashio, maps the
# scalar options onto the daemon's HC2M_* environment variables, optionally
# parses the Home Connect profile ZIP into device descriptions, writes the
# devices list to /data/devices.yaml, and finally exec's the binary so it
# becomes PID 1 and receives signals directly.
set -e

bashio::log.info "Starting go-homeconnect2mqtt add-on..."

# --- MQTT (HC2M_MQTT_SERVER is a URL: tcp://host:port or ssl://host:port) ---
if bashio::config.has_value 'mqtt_server'; then
  server="$(bashio::config 'mqtt_server')"
  case "$server" in
    *://*) HC2M_MQTT_SERVER="$server" ;;
    *)     HC2M_MQTT_SERVER="tcp://${server}:$(bashio::config 'mqtt_port')" ;;
  esac
  export HC2M_MQTT_SERVER
  HC2M_MQTT_LOGIN="$(bashio::config 'mqtt_login')"
  export HC2M_MQTT_LOGIN
  HC2M_MQTT_PASSWORD="$(bashio::config 'mqtt_password')"
  export HC2M_MQTT_PASSWORD
else
  # After a power cut this add-on can start before the broker's.
  waited=0
  until bashio::services.available 'mqtt'; do
    if [ $((waited % 60)) -eq 0 ]; then
      bashio::log.warning "mqtt_server is empty and Home Assistant offers no MQTT service yet; waiting for it. For a broker of your own set mqtt_server."
    fi
    waited=$((waited + 5))
    sleep 5
  done
  bashio::log.info "mqtt_server empty; using the Home Assistant MQTT service."
  host="$(bashio::services 'mqtt' 'host')"
  port="$(bashio::services 'mqtt' 'port')"
  scheme="tcp"
  # bashio::services prints the value ("true"/"false") AND exits 0, so the
  # value must be tested explicitly — using it as an `if` condition is always
  # true and would force ssl:// against a plaintext broker.
  if [ "$(bashio::services 'mqtt' 'ssl')" = "true" ]; then
    scheme="ssl"
  fi
  export HC2M_MQTT_SERVER="${scheme}://${host}:${port}"
  HC2M_MQTT_LOGIN="$(bashio::services 'mqtt' 'username')"
  export HC2M_MQTT_LOGIN
  HC2M_MQTT_PASSWORD="$(bashio::services 'mqtt' 'password')"
  export HC2M_MQTT_PASSWORD
fi
HC2M_MQTT_TOPIC="$(bashio::config 'mqtt_topic')"
export HC2M_MQTT_TOPIC

# --- MQTT TLS refinements. TLS itself is selected by the ssl:// (tls://,
# mqtts://) scheme above, whether from mqtt_server or from the MQTT service's
# ssl flag; these apply to either source and are ignored (with a warning from
# the daemon) on a tcp:// server. bashio yields "null" for an unset optional
# option, so the CA is exported only when it holds a value. ---
if bashio::config.has_value 'mqtt_tls_ca'; then
  HC2M_MQTT_TLS_CA="$(bashio::config 'mqtt_tls_ca')"
  export HC2M_MQTT_TLS_CA
fi
if bashio::config.true 'mqtt_tls_insecure'; then
  export HC2M_MQTT_TLS_INSECURE=true
else
  export HC2M_MQTT_TLS_INSECURE=false
fi

# --- mqtt-smarthome maintenance topics (<mqtt_topic>/maintenance/...) ---
HC2M_MQTT_MAINTENANCE="$(bashio::config 'maintenance')"
export HC2M_MQTT_MAINTENANCE
HC2M_MQTT_STATS_INTERVAL="$(bashio::config 'stats_interval')"
export HC2M_MQTT_STATS_INTERVAL
# maintenance/set/restart is a graceful exit 0, which is a restart only where
# something starts the process again. The Supervisor does not restart an
# add-on that exits cleanly, so the restart is refused here (and logged) rather
# than stopping the add-on for good — the container marker the daemon would
# otherwise detect says nothing about a restart policy.
export HC2M_SUPERVISED=0

# Diagnostic reports survive a restart in the add-on's own volume
# (/data/diagreports).
export HC2M_DATA_DIR=/data

# --- Home Assistant discovery + misc ---
HC2M_HASS_ENABLE="$(bashio::config 'hass_enable')"
export HC2M_HASS_ENABLE
HC2M_HASS_DISCOVERY="$(bashio::config 'hass_discovery')"
export HC2M_HASS_DISCOVERY
HC2M_HASS_DISCOVERY_REFRESH="$(bashio::config 'hass_discovery_refresh')"
export HC2M_HASS_DISCOVERY_REFRESH
# Only when set: empty leaves the birth topic to the daemon's default
# (homeassistant/status); bashio yields "null" for an unset optional option.
if bashio::config.has_value 'hass_birth_topic'; then
  HC2M_HASS_BIRTH_TOPIC="$(bashio::config 'hass_birth_topic')"
  export HC2M_HASS_BIRTH_TOPIC
fi
HC2M_LANGUAGE="$(bashio::config 'language')"
export HC2M_LANGUAGE
HC2M_DEBUG="$(bashio::config 'debug')"
export HC2M_DEBUG

# --- Diagnostic web UI / Ingress (bind 0.0.0.0 so the Ingress proxy reaches it) ---
HC2M_WEB_ENABLE="$(bashio::config 'web_enable')"
export HC2M_WEB_ENABLE
export HC2M_WEB_BIND="0.0.0.0:8080"
# 172.30.32.2 is the Supervisor, from which the Ingress proxy connects. It may
# pass on any host name, and no other address is served: the page has no
# password of its own here.
export HC2M_WEB_TRUSTED_PROXIES="172.30.32.2/32"
export HC2M_WEB_ALLOWED_PEERS="172.30.32.2/32"

# --- Operator drop folder: make sure /share/homeconnect exists so the profile
# ZIP (or pre-parsed <haId>.json files) has an obvious place to be copied to.
# /share is mapped read-write by the add-on manifest. ---
SHARE_DIR="/share/homeconnect"
if mkdir -p "${SHARE_DIR}" 2>/dev/null; then
  bashio::log.info "Profile drop folder ready at ${SHARE_DIR} (copy your profile ZIP or <haId>.json files here)."
else
  bashio::log.warning "Could not create ${SHARE_DIR} (is /share mapped?)."
fi

# --- Parse profile ZIPs into descriptions + a keys inventory ---
# Source: an explicit profile_zip (single file) wins; otherwise EVERY *.zip in
# the /share/homeconnect drop folder. The inventory (keys, 0600) lets each
# device be filled from just its haId — no need to paste psk64/connection_type.
PROFILES="/data/profiles"
mkdir -p "${PROFILES}"
INVENTORY="${PROFILES}/inventory.json"

ZIP_SRC=""
if bashio::config.has_value 'profile_zip'; then
  ZIP_SRC="$(bashio::config 'profile_zip')"
  if [ ! -f "${ZIP_SRC}" ]; then
    bashio::log.warning "profile_zip '${ZIP_SRC}' not found (is /share mapped?)."
    ZIP_SRC=""
  fi
elif ls "${SHARE_DIR}"/*.zip >/dev/null 2>&1; then
  ZIP_SRC="${SHARE_DIR}"
fi
if [ -n "${ZIP_SRC}" ]; then
  bashio::log.info "Parsing profiles from ${ZIP_SRC} -> ${PROFILES}"
  # The keys of earlier starts stay until new ones are written completely, and
  # an appliance whose ZIP is gone keeps its own: without its key the daemon
  # would run without that appliance.
  if hc-util parse "${ZIP_SRC}" --out "${PROFILES}" --inventory "${INVENTORY}.new"; then
    if [ -f "${INVENTORY}" ] && (umask 077 && jq -s \
      '.[1] as $new | [.[0][] | select(.haId as $h | all($new[]; .haId != $h))] + $new' \
      "${INVENTORY}" "${INVENTORY}.new" > "${INVENTORY}.all" 2>/dev/null); then
      mv -f "${INVENTORY}.all" "${INVENTORY}.new"
    fi
    sync
    mv -f "${INVENTORY}.new" "${INVENTORY}"
  else
    bashio::log.warning "hc-util parse failed; using the keys of earlier starts and explicit device fields."
  fi
  rm -f "${INVENTORY}.new" "${INVENTORY}.all"
elif [ -f "${INVENTORY}" ]; then
  bashio::log.info "No profile ZIP found; using the keys of earlier starts."
fi

# A damaged inventory costs the keys taken from it, and not the start.
if [ -f "${INVENTORY}" ] && ! jq -e 'type == "array"' "${INVENTORY}" >/dev/null 2>&1; then
  bashio::log.warning "${INVENTORY} cannot be read; copy the profile ZIP to ${SHARE_DIR} and restart the add-on. Until then only explicit device fields count."
  INVENTORY=""
fi

# Look up a field from the inventory by haId (empty if absent).
inv_get() { # $1=haId  $2=jq field
  [ -f "${INVENTORY}" ] || return 0
  jq -r --arg h "$1" --arg f "$2" 'first(.[] | select(.haId==$h) | .[$f]) // empty' "${INVENTORY}" 2>/dev/null || true
}

# A value as YAML: whatever characters it holds, it stays one string.
yaml() { printf '%s' "$1" | jq -Rs .; }

# Write a file that holds keys, and only when it changes. One that cannot be
# written, as on a full disk, leaves the file of the last start, which is used.
keep() { # $1=file  $2=content
  if [ -f "$1" ] && [ "$(cat "$1")" = "$2" ]; then
    chmod 600 "$1" 2>/dev/null || true # a release before wrote it readable for all
    return 0
  fi
  if (umask 077 && printf '%s\n' "$2" > "$1.new") 2>/dev/null && sync && mv -f "$1.new" "$1"; then return 0; fi
  rm -f "$1.new" 2>/dev/null || true
  if [ ! -f "$1" ]; then
    bashio::log.error "$1 cannot be written."
    return 1
  fi
  bashio::log.warning "$1 cannot be written; using the one of the last start, without later changes of the options."
}

# --- Build devices.yaml from the 'devices' option list ---
DEVICES="/data/devices.yaml"
keys="$(bashio::config 'devices|keys')"
if [ -n "${keys}" ]; then
  list="devices:"
  for i in ${keys}; do
    name="$(bashio::config "devices[${i}].name")"
    host="$(bashio::config "devices[${i}].host")"
    ctype="$(bashio::config "devices[${i}].connection_type")"
    psk="$(bashio::config "devices[${i}].psk64")"
    iv="$(bashio::config "devices[${i}].iv64")"
    desc="$(bashio::config "devices[${i}].description")"
    haid="$(bashio::config "devices[${i}].haid")"

    # bashio yields "null" for unset optional fields; normalise to empty.
    [ "${ctype}" = "null" ] && ctype=""
    [ "${psk}" = "null" ] && psk=""
    [ "${iv}" = "null" ] && iv=""
    [ "${desc}" = "null" ] && desc=""
    [ "${haid}" = "null" ] && haid=""

    # Auto-fill from the parsed ZIP inventory by haId (operator values win).
    if [ -n "${haid}" ]; then
      [ -z "${ctype}" ] && ctype="$(inv_get "${haid}" connectionType)"
      [ -z "${psk}" ] && psk="$(inv_get "${haid}" psk64)"
      [ -z "${iv}" ] && iv="$(inv_get "${haid}" iv64)"
      [ -z "${desc}" ] && desc="${PROFILES}/${haid}.json"
    fi

    list="${list}
  - name: $(yaml "${name}")
    host: $(yaml "${host}")
    psk64: $(yaml "${psk}")"
    if [ -n "${haid}" ]; then
      list="${list}
    haid: $(yaml "${haid}")"
    fi
    if [ -n "${ctype}" ]; then
      list="${list}
    connection_type: $(yaml "${ctype}")"
    fi
    if [ -n "${iv}" ]; then
      list="${list}
    iv64: $(yaml "${iv}")"
    fi
    if [ -n "${desc}" ]; then
      list="${list}
    description: $(yaml "${desc}")"
    fi
  done
  keep "${DEVICES}" "${list}"
else
  bashio::log.warning "No devices configured under 'devices'."
  keep "${DEVICES}" "devices: []"
fi

# Minimal config file; all scalar settings come from the HC2M_* env above.
keep /data/config.yaml "{}"

bashio::log.info "Configuration prepared; MQTT ${HC2M_MQTT_SERVER}, topic ${HC2M_MQTT_TOPIC}."
bashio::log.info "Web UI bound to ${HC2M_WEB_BIND} (served via Ingress)."

# Hand off to the daemon (becomes PID 1). The enrichment catalogue
# (mapping.yaml) is resolved from the WORKDIR (/app) set in the Dockerfile.
exec /usr/bin/homeconnect2mqtt --config /data/config.yaml --devices "${DEVICES}"
