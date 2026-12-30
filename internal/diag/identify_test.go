// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package diag

import (
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
)

func TestSplitServer(t *testing.T) {
	for server, want := range map[string][3]string{
		"tcp://broker.lan:1883":      {"broker.lan"},
		"ssl://broker.lan":           {"broker.lan"},
		"tcp://[2001:db8::1]:1883/x": {"2001:db8::1"},
		"broker.lan:1883":            {"broker.lan"},
		"broker":                     {"broker"},
		"tcp://jo%20e:p%40w@nas:1":   {"nas", "jo e", "p%40w"},
		"tcp://joe:a@b/c@nas:1883":   {"nas", "joe", "a@b/c"},
		"":                           {},
	} {
		if h, u, p := splitServer(server); [3]string{h, u, p} != want {
			t.Errorf("splitServer(%q) = %q %q %q, want %q", server, h, u, p, want)
		}
	}
	got := Secrets(&config.Config{MQTTServer: "tcp://joe:p%40w@nas"})
	if !slices.Contains(got, "p%40w") || !slices.Contains(got, "p@w") {
		t.Errorf("Secrets = %q, want the password in MQTT_SERVER as written and as meant", got)
	}
}

// The names every installation has stay readable.
// Bite: drop particular.
func TestIdentifyConfigKeepsCommonNames(t *testing.T) {
	st, err := diagreport.Open(diagreport.Options{Bridge: Bridge(), Catalog: Catalog()})
	if err != nil {
		t.Fatal(err)
	}
	rec := st.Begin(diagreport.KindStartup, diagreport.Begin{})
	IdentifyConfig(rec, &config.Config{MQTTServer: "tcp://homeassistant:1883", MQTTLogin: "mqtt", MQTTTopic: "homeconnect", WebAllowedHosts: []string{"sentinel-nas"}})
	rec.Step(StepMQTT, diagreport.Attr{Key: "note", Value: "x"}).End(nil)
	rec.Section(diagreport.Section{Title: "t", Text: "mqtt homeconnect homeassistant sentinel-nas"})
	text := rec.Finish(nil).Issue()
	if !strings.Contains(text, "mqtt homeconnect homeassistant ") || strings.Contains(text, "sentinel") {
		t.Errorf("issue:\n%s", text)
	}
}
