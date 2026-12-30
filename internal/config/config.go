// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

// Package config loads, merges and validates the daemon configuration.
//
// Resolution order is YAML file -> HC2M_* environment overrides ->
// defaults -> aggregated validation. The Config struct is intentionally flat and maps 1:1 to
// the YAML keys so operators can reason about the file without nesting.
package config

import (
	"net/url"
	"time"
)

// Daemon-wide constants consumed by the loader engine in load.go.
const (
	// ClientID is the MQTT client identifier.
	ClientID = "homeconnect2mqtt"
	// EnvPrefix is the prefix for environment overrides (HC2M_MQTT_SERVER=...).
	EnvPrefix = "HC2M_"
	// AppDirName is the per-user config sub-directory under XDG/APPDATA.
	AppDirName = "homeconnect2mqtt"
	// ConfigFile is the config file name searched by Locate.
	ConfigFile = "config.yaml"
)

// Config is the flat daemon configuration, decoded directly from YAML.
//
// Per-device settings (host, keys, profile path) live in a separate
// devices file handled by internal/profile, keeping operator secrets out
// of the main config.
type Config struct {
	// --- MQTT ---
	MQTTServer   string `yaml:"MQTT_SERVER"`
	MQTTLogin    string `yaml:"MQTT_LOGIN"`
	MQTTPassword string `yaml:"MQTT_PASSWORD"`
	MQTTTopic    string `yaml:"MQTT_TOPIC"`
	// MQTTTLSCA is the path of a PEM CA bundle the broker certificate is
	// verified against, replacing the system roots — for a broker whose
	// certificate a private CA issued. TLS itself is chosen by the scheme of
	// MQTT_SERVER (ssl://, tls:// or mqtts://), not by a key of its own, so
	// on a tcp:// server this has no effect and the daemon says so at start.
	MQTTTLSCA string `yaml:"MQTT_TLS_CA"`
	// MQTTTLSInsecure skips the verification of the broker certificate.
	// Dangerous — anyone on the path can impersonate the broker and read the
	// credentials — so it is never a default, is logged as a warning at
	// start, and is refused together with MQTT_TLS_CA (the two contradict
	// each other).
	MQTTTLSInsecure bool `yaml:"MQTT_TLS_INSECURE"`
	// MQTTQoS is a pointer for the same reason MQTTMaintenance is, and the
	// reason is not symmetry: 0 is a LEVEL an operator can ask for, and a
	// bare int cannot tell `MQTT_QOS: 0` from "the key is absent".
	// applyDefaults filled the zero with 1, so the at-most-once level this
	// daemon documents, offers in config-template.yaml and accepts in
	// Validate could not be reached from a config file at all.
	// A test has to load a file to see this; a Config built by hand does not
	// show it.
	//
	// Since 0.15.0 it governs what lies OUTSIDE the convention's status and
	// set functions: the discovery configs and their retractions, the
	// `<name>/connected` markers and the Last Will, and the snapshot windows.
	// Status items are QoS 0 and `set` is subscribed at QoS 1, as
	// mqtt-smarthome 2.0 and openccu-loom ADR 0083 fix them.
	MQTTQoS *int `yaml:"MQTT_QOS"`
	// MQTTMaintenance switches the mqtt-smarthome maintenance topics
	// (`<name>/maintenance/…`) on or off. A pointer so an unset value can
	// default to true while still letting operators force false.
	MQTTMaintenance *bool `yaml:"MQTT_MAINTENANCE"`
	// MQTTStatsInterval is the period of `<name>/maintenance/stats` in
	// seconds. A pointer for the reason MQTTQoS is one: 0 is an answer —
	// "off" — and not the absence of one.
	MQTTStatsInterval *int `yaml:"MQTT_STATS_INTERVAL"`

	// --- Home Assistant discovery ---
	HASSEnable    bool   `yaml:"HASS_ENABLE"`
	HASSBaseTopic string `yaml:"HASS_BASE_TOPIC"`
	// HASSBirthTopic is where Home Assistant announces its (re)start, for an
	// operator who changed the birth topic in Home Assistant's MQTT
	// integration. Empty means go-hamqtt's default, `homeassistant/status`
	// whatever HASS_BASE_TOPIC is (Home Assistant derives its default birth
	// topic from its default prefix, not from the discovery prefix). Passed
	// to publisher.Config.BirthTopic; the daemon subscribes the runtime's
	// answer (haplane.Plane.BirthTopic), so the two cannot disagree.
	HASSBirthTopic     string `yaml:"HASS_BIRTH_TOPIC"`
	HASSBirthGracetime int    `yaml:"HASS_BIRTH_GRACETIME"` // seconds
	HASSDiscovery      string `yaml:"HASS_DISCOVERY"`       // full | curated
	// HASSDiscoveryRefresh is a one-shot migration flag: on start the daemon
	// clears every retained discovery config it owns and re-creates the entities,
	// so Home Assistant picks up changes it caches at first registration
	// (entity_category, name). Turn it off again after one run.
	HASSDiscoveryRefresh bool `yaml:"HASS_DISCOVERY_REFRESH"`

	// --- Connection / resilience (see docs/05-resilience.md) ---
	AppName          string `yaml:"APP_NAME"`
	AppID            string `yaml:"APP_ID"`
	ReconnectInitial int    `yaml:"RECONNECT_INITIAL"` // seconds
	ReconnectMax     int    `yaml:"RECONNECT_MAX"`     // seconds
	ReconnectJitter  int    `yaml:"RECONNECT_JITTER"`  // milliseconds
	HandshakeTimeout int    `yaml:"HANDSHAKE_TIMEOUT"` // seconds
	SendTimeout      int    `yaml:"SEND_TIMEOUT"`      // seconds
	Heartbeat        int    `yaml:"HEARTBEAT"`         // seconds

	// --- Web UI (optional, opt-in) ---
	WebEnable   bool   `yaml:"WEB_ENABLE"`
	WebBind     string `yaml:"WEB_BIND"`
	WebUser     string `yaml:"WEB_USER"`
	WebPassword string `yaml:"WEB_PASSWORD"`
	// WebAllowedHosts are the names the page is opened by, without a port.
	// Without credentials the page answers its IP address, localhost and
	// these names. A YAML list; the env override is comma-separated,
	// here and in the two keys below.
	WebAllowedHosts []string `yaml:"WEB_ALLOWED_HOSTS"`
	// WebTrustedProxies are the addresses or CIDR prefixes of proxies that
	// sign their users in and may name any host, such as Home Assistant's
	// Ingress; read them through [Config.TrustedProxies].
	WebTrustedProxies []string `yaml:"WEB_TRUSTED_PROXIES"`
	// WebAllowedPeers are the addresses or CIDR prefixes that may connect to
	// the page; empty means every address. Read them through
	// [Config.AllowedPeers].
	WebAllowedPeers []string `yaml:"WEB_ALLOWED_PEERS"`

	// --- Misc ---
	Language string `yaml:"LANGUAGE"`
	Debug    bool   `yaml:"DEBUG"`

	// Removed lists the configuration keys this release no longer reads
	// and found set anyway, so the daemon can say so at start instead of
	// ignoring them in silence. Filled by [Load]; never decoded.
	Removed []string `yaml:"-"`
}

// removedKeys are the keys earlier releases read and this one does not,
// with what replaced them.
var removedKeys = map[string]string{
	// mqtt-smarthome 2.0 §3.2: persistent state MUST be retained, so the
	// retain flag is no longer an operator choice.
	"MQTT_RETAIN": "status items are always retained (mqtt-smarthome 2.0 §3.2)",
}

// ReconnectInitialDuration returns the initial reconnect backoff.
func (c *Config) ReconnectInitialDuration() time.Duration {
	return time.Duration(c.ReconnectInitial) * time.Second
}

// ReconnectMaxDuration returns the maximum reconnect backoff.
func (c *Config) ReconnectMaxDuration() time.Duration {
	return time.Duration(c.ReconnectMax) * time.Second
}

// ReconnectJitterDuration returns the reconnect jitter window.
func (c *Config) ReconnectJitterDuration() time.Duration {
	return time.Duration(c.ReconnectJitter) * time.Millisecond
}

// HandshakeTimeoutDuration returns the device handshake timeout.
func (c *Config) HandshakeTimeoutDuration() time.Duration {
	return time.Duration(c.HandshakeTimeout) * time.Second
}

// SendTimeoutDuration returns the request/response timeout.
func (c *Config) SendTimeoutDuration() time.Duration {
	return time.Duration(c.SendTimeout) * time.Second
}

// HeartbeatDuration returns the websocket heartbeat interval.
func (c *Config) HeartbeatDuration() time.Duration {
	return time.Duration(c.Heartbeat) * time.Second
}

// HASSBirthGracetimeDuration returns the Home Assistant birth grace time.
func (c *Config) HASSBirthGracetimeDuration() time.Duration {
	return time.Duration(c.HASSBirthGracetime) * time.Second
}

// QoSLevel is MQTT_QOS as a level. Unset (nil) is the shipped default;
// an explicit 0 stays 0.
func (c *Config) QoSLevel() int {
	if c.MQTTQoS == nil {
		return DefaultMQTTQoS
	}
	return *c.MQTTQoS
}

// MaintenanceEnabled reports whether the maintenance topics are on. Unset
// (nil) defaults to true, as mqtt-smarthome 2.0 §7 recommends.
func (c *Config) MaintenanceEnabled() bool {
	return c.MQTTMaintenance == nil || *c.MQTTMaintenance
}

// StatsIntervalSeconds is MQTT_STATS_INTERVAL in seconds. Unset is the
// shipped default; an explicit 0 stays 0, which switches the topic off.
func (c *Config) StatsIntervalSeconds() int {
	if c.MQTTStatsInterval == nil {
		return DefaultMQTTStatsInterval
	}
	return *c.MQTTStatsInterval
}

// MQTTUsesTLS reports whether MQTT_SERVER selects a TLS transport. The
// scheme spellings are the ones the go-mqtt client dials as TLS; an
// unparsable URL is reported as plaintext and left for the client to
// refuse.
func (c *Config) MQTTUsesTLS() bool {
	u, err := url.Parse(c.MQTTServer)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "ssl", "tls", "mqtts":
		return true
	}
	return false
}

// RemovedKeyNote explains what replaced a key listed in [Config.Removed].
func RemovedKeyNote(key string) string { return removedKeys[key] }
