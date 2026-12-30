// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package config

import (
	"fmt"
	"net"
	"strings"

	"sukramj.dev/go-mqtt/protocol"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/layout"
)

// allowedLanguages is the whitelist for the display language.
var allowedLanguages = map[string]bool{"de": true, "en": true}

// allowedDiscovery is the whitelist for the Home Assistant discovery scope.
var allowedDiscovery = map[string]bool{"full": true, "curated": true}

// ValidationError aggregates every problem found in a single pass so the
// operator sees all of them at once instead of fixing one per restart.
type ValidationError struct {
	Issues []string
	// Config is the refused configuration when [Load] read it, so that a
	// report of the failed start can name what identifies the home.
	Config *Config
}

// Error implements error.
func (e *ValidationError) Error() string {
	if len(e.Issues) == 1 {
		return "config: " + e.Issues[0]
	}
	return fmt.Sprintf("config: %d validation issue(s):\n  - %s",
		len(e.Issues), strings.Join(e.Issues, "\n  - "))
}

// Validate checks the post-defaults config and returns an aggregated
// *ValidationError, or nil when the config is usable.
func Validate(c *Config) error {
	var issues []string
	add := func(format string, args ...any) { issues = append(issues, fmt.Sprintf(format, args...)) }

	rangeCheck := func(name string, v, lo, hi int) {
		if v < lo || v > hi {
			add("%s must be %d..%d, got %d", name, lo, hi, v)
		}
	}

	if c.MQTTServer == "" {
		add("MQTT_SERVER is required")
	}
	if c.MQTTTopic == "" {
		add("MQTT_TOPIC is required")
	} else if _, err := layout.New(c.MQTTTopic); err != nil {
		// The instance name is one topic level (mqtt-smarthome 2.0 §3).
		add("MQTT_TOPIC %q is not a valid instance name: it must not contain /, + or #", c.MQTTTopic)
	}
	rangeCheck("MQTT_QOS", c.QoSLevel(), 0, 1)
	rangeCheck("MQTT_STATS_INTERVAL", c.StatsIntervalSeconds(), 0, 86400)
	// Both-or-neither for MQTT credentials.
	if (c.MQTTLogin == "") != (c.MQTTPassword == "") {
		add("MQTT_LOGIN and MQTT_PASSWORD must both be set or both empty")
	}

	if c.MQTTTLSCA != "" && c.MQTTTLSInsecure {
		add("MQTT_TLS_CA and MQTT_TLS_INSECURE contradict each other: a CA to verify against and no verification at all; set only one")
	}

	if c.HASSEnable && c.HASSBaseTopic == "" {
		add("HASS_BASE_TOPIC is required when HASS_ENABLE is true")
	}
	if c.HASSBirthTopic != "" {
		if err := protocol.ValidateTopicName(c.HASSBirthTopic); err != nil {
			add("HASS_BIRTH_TOPIC %q is not a valid MQTT topic name (no + or #): %v", c.HASSBirthTopic, err)
		}
	}
	rangeCheck("HASS_BIRTH_GRACETIME", c.HASSBirthGracetime, 0, 600)

	rangeCheck("RECONNECT_INITIAL", c.ReconnectInitial, 1, 3600)
	rangeCheck("RECONNECT_MAX", c.ReconnectMax, 1, 3600)
	if c.ReconnectMax < c.ReconnectInitial {
		add("RECONNECT_MAX (%d) must be >= RECONNECT_INITIAL (%d)", c.ReconnectMax, c.ReconnectInitial)
	}
	rangeCheck("RECONNECT_JITTER", c.ReconnectJitter, 0, 60000)
	rangeCheck("HANDSHAKE_TIMEOUT", c.HandshakeTimeout, 1, 600)
	rangeCheck("SEND_TIMEOUT", c.SendTimeout, 1, 600)
	rangeCheck("HEARTBEAT", c.Heartbeat, 1, 600)

	if c.WebEnable {
		if _, _, err := net.SplitHostPort(c.WebBind); err != nil {
			add("WEB_BIND must be host:port, got %q", c.WebBind)
		}
		if (c.WebUser == "") != (c.WebPassword == "") {
			add("WEB_USER and WEB_PASSWORD must both be set or both empty")
		}
		issues = append(issues, webAccessIssues(c)...)
	}

	if !allowedLanguages[c.Language] {
		add("LANGUAGE must be one of de, en; got %q", c.Language)
	}
	if !allowedDiscovery[c.HASSDiscovery] {
		add("HASS_DISCOVERY must be one of full, curated; got %q", c.HASSDiscovery)
	}

	if len(issues) > 0 {
		return &ValidationError{Issues: issues}
	}
	return nil
}
