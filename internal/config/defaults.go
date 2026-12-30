// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package config

import "strings"

// Default values applied to zero-valued fields after YAML+env merge.
// Mandatory fields (e.g. MQTT_SERVER) are intentionally left zero so
// Validate can report them.
const (
	DefaultMQTTTopic          = "homeconnect"
	DefaultMQTTQoS            = 1
	DefaultMQTTStatsInterval  = 60
	DefaultHASSBaseTopic      = "homeassistant"
	DefaultHASSBirthGracetime = 15
	DefaultHASSDiscovery      = "curated"
	DefaultAppName            = "go-homeconnect2mqtt"
	DefaultReconnectInitial   = 1
	DefaultReconnectMax       = 30
	DefaultReconnectJitter    = 500
	DefaultHandshakeTimeout   = 60
	DefaultSendTimeout        = 20
	DefaultHeartbeat          = 20
	DefaultWebBind            = "127.0.0.1:8080"
	DefaultLanguage           = "de"
)

// applyDefaults fills zero-valued, non-mandatory fields with sane
// defaults. MQTT_MAINTENANCE defaults to true via a pointer sentinel
// because a false bool is indistinguishable from "unset"; MQTT_QOS and
// MQTT_STATS_INTERVAL use one for the same reason, because 0 is an answer
// an operator may give and this function used to overwrite it.
func applyDefaults(c *Config) {
	if c.MQTTTopic == "" {
		c.MQTTTopic = DefaultMQTTTopic
	}
	if c.MQTTMaintenance == nil {
		v := true
		c.MQTTMaintenance = &v
	}
	if c.MQTTStatsInterval == nil {
		v := DefaultMQTTStatsInterval
		c.MQTTStatsInterval = &v
	}
	if c.MQTTQoS == nil {
		v := DefaultMQTTQoS
		c.MQTTQoS = &v
	}
	if c.HASSBaseTopic == "" {
		c.HASSBaseTopic = DefaultHASSBaseTopic
	}
	// No default of its own: empty leaves the birth topic to go-hamqtt.
	c.HASSBirthTopic = strings.TrimSpace(c.HASSBirthTopic)
	if c.HASSBirthGracetime == 0 {
		c.HASSBirthGracetime = DefaultHASSBirthGracetime
	}
	if c.HASSDiscovery == "" {
		c.HASSDiscovery = DefaultHASSDiscovery
	}
	if c.AppName == "" {
		c.AppName = DefaultAppName
	}
	if c.ReconnectInitial == 0 {
		c.ReconnectInitial = DefaultReconnectInitial
	}
	if c.ReconnectMax == 0 {
		c.ReconnectMax = DefaultReconnectMax
	}
	if c.ReconnectJitter == 0 {
		c.ReconnectJitter = DefaultReconnectJitter
	}
	if c.HandshakeTimeout == 0 {
		c.HandshakeTimeout = DefaultHandshakeTimeout
	}
	if c.SendTimeout == 0 {
		c.SendTimeout = DefaultSendTimeout
	}
	if c.Heartbeat == 0 {
		c.Heartbeat = DefaultHeartbeat
	}
	if c.WebBind == "" {
		c.WebBind = DefaultWebBind
	}
	c.WebAllowedHosts = normalizeList(c.WebAllowedHosts)
	c.WebTrustedProxies = normalizeList(c.WebTrustedProxies)
	c.WebAllowedPeers = normalizeList(c.WebAllowedPeers)
	if c.Language == "" {
		c.Language = DefaultLanguage
	}
}

// normalizeList trims every entry and drops the empty ones; an empty
// result is nil.
func normalizeList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
