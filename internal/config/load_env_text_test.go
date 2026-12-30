// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package config

import (
	"strings"
	"testing"
)

// TestEnvTextStaysAsTyped: a password, a login or a topic that looks like a
// number or a switch keeps its text; numbers and switches are still read.
func TestEnvTextStaysAsTyped(t *testing.T) {
	for _, v := range []string{"007", "1.50", "1e3", "TRUE", "+5"} {
		cfg, err := Load(strings.NewReader("MQTT_SERVER: tcp://h:1883\n"), mapEnv{
			EnvPrefix + "MQTT_LOGIN": v, EnvPrefix + "MQTT_PASSWORD": v, EnvPrefix + "MQTT_QOS": "1",
			EnvPrefix + "MQTT_MAINTENANCE": "TRUE",
		})
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		if cfg.MQTTLogin != v || cfg.MQTTPassword != v {
			t.Errorf("%q: user %q, password %q", v, cfg.MQTTLogin, cfg.MQTTPassword)
		}
		if cfg.MQTTQoS == nil || *cfg.MQTTQoS != 1 || cfg.MQTTMaintenance == nil || !*cfg.MQTTMaintenance {
			t.Errorf("%q: the QoS or the maintenance switch is not read", v)
		}
	}
}
