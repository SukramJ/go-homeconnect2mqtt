// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// mapEnv is a hermetic Env backed by a map.
type mapEnv map[string]string

func (m mapEnv) LookupEnv(key string) (string, bool) { v, ok := m[key]; return v, ok }

func (m mapEnv) Environ() []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(strings.NewReader("MQTT_SERVER: tcp://localhost:1883\n"), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MQTTTopic != DefaultMQTTTopic {
		t.Errorf("MQTTTopic = %q, want %q", cfg.MQTTTopic, DefaultMQTTTopic)
	}
	if cfg.QoSLevel() != DefaultMQTTQoS {
		t.Errorf("MQTTQoS = %d, want %d", cfg.QoSLevel(), DefaultMQTTQoS)
	}
	if !cfg.MaintenanceEnabled() {
		t.Error("MaintenanceEnabled() = false, want true (default)")
	}
	if cfg.StatsIntervalSeconds() != DefaultMQTTStatsInterval {
		t.Errorf("StatsIntervalSeconds() = %d, want %d", cfg.StatsIntervalSeconds(), DefaultMQTTStatsInterval)
	}
	if len(cfg.Removed) != 0 {
		t.Errorf("Removed = %v, want none", cfg.Removed)
	}
	if cfg.AppName != DefaultAppName {
		t.Errorf("AppName = %q, want %q", cfg.AppName, DefaultAppName)
	}
	if cfg.ReconnectMax != DefaultReconnectMax {
		t.Errorf("ReconnectMax = %d, want %d", cfg.ReconnectMax, DefaultReconnectMax)
	}
	if cfg.Language != DefaultLanguage {
		t.Errorf("Language = %q, want %q", cfg.Language, DefaultLanguage)
	}
}

// TestMQTTQoSZeroSurvivesTheLoader pins QoS 0 one layer below where it was
// pinned before, and the layer that actually defeated it.
//
// The translation point (internal/haplane/qos.go) has always mapped 0 to
// at-most-once, and TestMQTTQoSZeroStaysQoSZero has always asserted it —
// over a config.Config built BY HAND. Between an operator's file and that
// function sits applyDefaults, which read `MQTT_QOS: 0` as "unset" and
// wrote 1, so the level the daemon documents, offers in
// config-template.yaml and accepts in Validate could not be obtained from
// a config file at all. Nothing noticed, because no test had ever asked
// the LOADER.
//
// So this drives config.Load, from both sources an operator has, and it
// asserts the default is still the default — the over-correction that
// would silently downgrade every installation instead.
func TestMQTTQoSZeroSurvivesTheLoader(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		env  mapEnv
		want int
	}{
		{"an explicit 0 in the file", "MQTT_SERVER: tcp://h:1883\nMQTT_QOS: 0\n", nil, 0},
		{"an explicit 1 in the file", "MQTT_SERVER: tcp://h:1883\nMQTT_QOS: 1\n", nil, 1},
		{"the key absent", "MQTT_SERVER: tcp://h:1883\n", nil, DefaultMQTTQoS},
		{"0 from the environment", "MQTT_SERVER: tcp://h:1883\n", mapEnv{EnvPrefix + "MQTT_QOS": "0"}, 0},
		{"0 from the environment over a 1 in the file", "MQTT_SERVER: tcp://h:1883\nMQTT_QOS: 1\n", mapEnv{EnvPrefix + "MQTT_QOS": "0"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var env Env
			if tc.env != nil {
				env = tc.env
			}
			cfg, err := Load(strings.NewReader(tc.yaml), env)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := cfg.QoSLevel(); got != tc.want {
				t.Errorf("MQTT_QOS = %d, want %d — 0 is a level an operator can ask for, "+
					"not the absence of an answer", got, tc.want)
			}
		})
	}
}

// TestMaintenanceAndStatsFromBothSources: MQTT_MAINTENANCE can be switched
// off and MQTT_STATS_INTERVAL can be 0 (off), from the file and from the
// HC2M_* environment — the two ways the add-on and a container set them.
func TestMaintenanceAndStatsFromBothSources(t *testing.T) {
	for _, tc := range []struct {
		name        string
		yaml        string
		env         mapEnv
		maintenance bool
		stats       int
	}{
		{"file", "MQTT_SERVER: tcp://h:1883\nMQTT_MAINTENANCE: false\nMQTT_STATS_INTERVAL: 0\n", nil, false, 0},
		{"environment", "MQTT_SERVER: tcp://h:1883\n", mapEnv{
			EnvPrefix + "MQTT_MAINTENANCE": "false", EnvPrefix + "MQTT_STATS_INTERVAL": "0",
		}, false, 0},
		{"an interval", "MQTT_SERVER: tcp://h:1883\nMQTT_STATS_INTERVAL: 300\n", nil, true, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var env Env
			if tc.env != nil {
				env = tc.env
			}
			cfg, err := Load(strings.NewReader(tc.yaml), env)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.MaintenanceEnabled() != tc.maintenance {
				t.Errorf("MaintenanceEnabled() = %v, want %v", cfg.MaintenanceEnabled(), tc.maintenance)
			}
			if cfg.StatsIntervalSeconds() != tc.stats {
				t.Errorf("StatsIntervalSeconds() = %d, want %d — 0 means off, not unset",
					cfg.StatsIntervalSeconds(), tc.stats)
			}
		})
	}
}

// TestRemovedRetainKeyIsReported: MQTT_RETAIN stopped doing anything in
// 0.15.0 (status items are always retained). yaml.v3 ignores an unknown
// key, so without the Removed list an operator who set it would never
// learn that.
func TestRemovedRetainKeyIsReported(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		env  mapEnv
	}{
		{"file", "MQTT_SERVER: tcp://h:1883\nMQTT_RETAIN: false\n", nil},
		{"environment", "MQTT_SERVER: tcp://h:1883\n", mapEnv{EnvPrefix + "MQTT_RETAIN": "true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var env Env
			if tc.env != nil {
				env = tc.env
			}
			cfg, err := Load(strings.NewReader(tc.yaml), env)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if len(cfg.Removed) != 1 || cfg.Removed[0] != "MQTT_RETAIN" {
				t.Fatalf("Removed = %v, want [MQTT_RETAIN]", cfg.Removed)
			}
			if RemovedKeyNote("MQTT_RETAIN") == "" {
				t.Error("no note for MQTT_RETAIN")
			}
		})
	}
}

// TestMQTTTopicMustBeOneLevel: since 0.15.0 MQTT_TOPIC is the
// mqtt-smarthome instance name, which spec §3 forbids to contain /, + or #.
// A multi-level root that started before is refused at start, with the
// reason, rather than published outside the grammar.
func TestMQTTTopicMustBeOneLevel(t *testing.T) {
	for _, topic := range []string{"home/connect", "homeconnect/", "a+b", "a#"} {
		_, err := Load(strings.NewReader("MQTT_SERVER: tcp://h:1883\nMQTT_TOPIC: \""+topic+"\"\n"), nil)
		var ve *ValidationError
		if !errors.As(err, &ve) || !strings.Contains(err.Error(), "MQTT_TOPIC") {
			t.Errorf("MQTT_TOPIC %q: err = %v, want a validation error naming MQTT_TOPIC", topic, err)
		}
	}
	if _, err := Load(strings.NewReader("MQTT_SERVER: tcp://h:1883\nMQTT_STATS_INTERVAL: -1\n"), nil); err == nil {
		t.Error("a negative MQTT_STATS_INTERVAL was accepted")
	}
}

func TestEnvOverridesWithCoercion(t *testing.T) {
	env := mapEnv{
		"HC2M_MQTT_SERVER":          "tcp://broker:1883",
		"HC2M_HASS_BIRTH_GRACETIME": "30",
		"HC2M_HASS_ENABLE":          "true",
		"HC2M_DEBUG":                "true",
	}
	cfg, err := Load(strings.NewReader("MQTT_TOPIC: custom\n"), env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MQTTServer != "tcp://broker:1883" {
		t.Errorf("MQTTServer = %q", cfg.MQTTServer)
	}
	if cfg.HASSBirthGracetime != 30 {
		t.Errorf("HASSBirthGracetime = %d, want 30 (int coercion from env)", cfg.HASSBirthGracetime)
	}
	if !cfg.HASSEnable {
		t.Error("HASSEnable should be true from env")
	}
	if !cfg.Debug {
		t.Error("Debug should be true from env")
	}
	if cfg.MQTTTopic != "custom" {
		t.Errorf("MQTTTopic = %q, want custom (from yaml)", cfg.MQTTTopic)
	}
}

func TestValidateAggregatesIssues(t *testing.T) {
	// Empty body: MQTT_SERVER missing -> single issue.
	_, err := Load(strings.NewReader(""), mapEnv{})
	if err == nil {
		t.Fatal("expected validation error for missing MQTT_SERVER")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error is not *ValidationError: %v", err)
	}
	if len(ve.Issues) == 0 {
		t.Error("expected at least one issue")
	}
}

func TestValidateMultipleIssues(t *testing.T) {
	c := &Config{
		MQTTServer:       "tcp://h:1883",
		MQTTTopic:        "t",
		MQTTQoS:          new(5), // out of range
		ReconnectInitial: 30,     // > max
		ReconnectMax:     10,     // < initial
		HandshakeTimeout: 60,
		SendTimeout:      20,
		Heartbeat:        20,
		Language:         "fr", // not allowed
		MQTTLogin:        "u",  // password missing -> both-or-neither
	}
	err := Validate(c)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want *ValidationError, got %v", err)
	}
	if len(ve.Issues) < 4 {
		t.Errorf("expected >=4 issues, got %d: %v", len(ve.Issues), ve.Issues)
	}
	msg := ve.Error()
	if !strings.Contains(msg, "validation issue") {
		t.Errorf("aggregated message malformed: %q", msg)
	}
}

func TestValidateWebBind(t *testing.T) {
	c := &Config{
		MQTTServer: "tcp://h:1883", MQTTTopic: "t", MQTTQoS: new(1),
		ReconnectInitial: 1, ReconnectMax: 30, HandshakeTimeout: 60,
		SendTimeout: 20, Heartbeat: 20, Language: "en",
		WebEnable: true, WebBind: "not-a-hostport",
	}
	if err := Validate(c); err == nil {
		t.Fatal("expected WEB_BIND validation failure")
	}
}

func TestDurationHelpers(t *testing.T) {
	c := &Config{ReconnectInitial: 2, ReconnectMax: 30, ReconnectJitter: 500, HandshakeTimeout: 60, SendTimeout: 20, Heartbeat: 20, HASSBirthGracetime: 15}
	if c.ReconnectInitialDuration().Seconds() != 2 {
		t.Error("ReconnectInitialDuration")
	}
	if c.ReconnectJitterDuration().Milliseconds() != 500 {
		t.Error("ReconnectJitterDuration")
	}
	if c.HeartbeatDuration().Seconds() != 20 {
		t.Error("HeartbeatDuration")
	}
}

// TestMQTTTLSKeysFromBothSources: MQTT_TLS_CA and MQTT_TLS_INSECURE load
// from the file and from the HC2M_* environment (the add-on's way).
func TestMQTTTLSKeysFromBothSources(t *testing.T) {
	for _, tc := range []struct {
		name     string
		yaml     string
		env      mapEnv
		ca       string
		insecure bool
	}{
		{"defaults", "MQTT_SERVER: ssl://h:8883\n", nil, "", false},
		{"file CA", "MQTT_SERVER: ssl://h:8883\nMQTT_TLS_CA: /ssl/ca.crt\n", nil, "/ssl/ca.crt", false},
		{"file insecure", "MQTT_SERVER: ssl://h:8883\nMQTT_TLS_INSECURE: true\n", nil, "", true},
		{"environment CA", "MQTT_SERVER: ssl://h:8883\n", mapEnv{EnvPrefix + "MQTT_TLS_CA": "/ssl/ca.crt", EnvPrefix + "MQTT_TLS_INSECURE": "false"}, "/ssl/ca.crt", false},
		{"environment insecure", "MQTT_SERVER: ssl://h:8883\n", mapEnv{EnvPrefix + "MQTT_TLS_CA": "", EnvPrefix + "MQTT_TLS_INSECURE": "true"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var env Env
			if tc.env != nil {
				env = tc.env
			}
			cfg, err := Load(strings.NewReader(tc.yaml), env)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.MQTTTLSCA != tc.ca || cfg.MQTTTLSInsecure != tc.insecure {
				t.Errorf("MQTT_TLS_CA = %q, MQTT_TLS_INSECURE = %v; want %q, %v",
					cfg.MQTTTLSCA, cfg.MQTTTLSInsecure, tc.ca, tc.insecure)
			}
		})
	}
}

// TestMQTTTLSCAAndInsecureAreRefusedTogether: a CA to verify against and no
// verification at all contradict each other; the operator is told which
// two keys, rather than one silently winning.
func TestMQTTTLSCAAndInsecureAreRefusedTogether(t *testing.T) {
	_, err := Load(strings.NewReader("MQTT_SERVER: ssl://h:8883\n"),
		mapEnv{EnvPrefix + "MQTT_TLS_CA": "/ssl/ca.crt", EnvPrefix + "MQTT_TLS_INSECURE": "true"})
	var ve *ValidationError
	if !errors.As(err, &ve) || !strings.Contains(err.Error(), "MQTT_TLS_CA") || !strings.Contains(err.Error(), "MQTT_TLS_INSECURE") {
		t.Fatalf("err = %v, want a validation error naming MQTT_TLS_CA and MQTT_TLS_INSECURE", err)
	}
}

// TestMQTTUsesTLS: the scheme of MQTT_SERVER is the TLS switch, with the
// spellings the go-mqtt client dials as TLS.
func TestMQTTUsesTLS(t *testing.T) {
	for server, want := range map[string]bool{
		"tcp://h:1883": false, "mqtt://h": false, "h:1883": false, "": false, "://bad": false,
		"ssl://h:8883": true, "tls://h": true, "mqtts://h:8883": true, "SSL://h:8883": true,
	} {
		if got := (&Config{MQTTServer: server}).MQTTUsesTLS(); got != want {
			t.Errorf("MQTTUsesTLS(%q) = %v, want %v", server, got, want)
		}
	}
}

// TestHASSBirthTopic: unset is empty (go-hamqtt's default applies), a value
// is taken trimmed from the file or the environment, and a wildcard or a
// NUL is refused naming the key.
func TestHASSBirthTopic(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		env  mapEnv
		want string
	}{
		{"unset", "MQTT_SERVER: tcp://h:1883\n", nil, ""},
		{"blank", "MQTT_SERVER: tcp://h:1883\nHASS_BIRTH_TOPIC: \"  \"\n", nil, ""},
		{"file", "MQTT_SERVER: tcp://h:1883\nHASS_BIRTH_TOPIC: \" ha/lifecycle \"\n", nil, "ha/lifecycle"},
		{"environment", "MQTT_SERVER: tcp://h:1883\n", mapEnv{EnvPrefix + "HASS_BIRTH_TOPIC": "ha/lifecycle"}, "ha/lifecycle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var env Env
			if tc.env != nil {
				env = tc.env
			}
			cfg, err := Load(strings.NewReader(tc.yaml), env)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.HASSBirthTopic != tc.want {
				t.Errorf("HASS_BIRTH_TOPIC = %q, want %q", cfg.HASSBirthTopic, tc.want)
			}
		})
	}
	for _, bad := range []string{"homeassistant/#", "ha/+/status", "ha/\x00"} {
		_, err := Load(strings.NewReader("MQTT_SERVER: tcp://h:1883\n"), mapEnv{EnvPrefix + "HASS_BIRTH_TOPIC": bad})
		if err == nil || !strings.Contains(err.Error(), "HASS_BIRTH_TOPIC") {
			t.Errorf("HASS_BIRTH_TOPIC %q: err = %v, want a refusal naming the key", bad, err)
		}
	}
}

// The keys that say who may open the page load from the file and from the
// environment, where a list is comma-separated; a bare address is a prefix of
// one address, and unset means none.
func TestWebAccessKeys(t *testing.T) {
	const base = "MQTT_SERVER: tcp://h:1883\nWEB_ENABLE: true\n"
	yaml := base + "WEB_ALLOWED_HOSTS: [nas.local, \" bridge \"]\n" +
		"WEB_TRUSTED_PROXIES: [172.30.32.2, \"2001:db8::/64\"]\nWEB_ALLOWED_PEERS: [127.0.0.0/8, \"::ffff:192.0.2.1\"]\n"
	env := mapEnv{
		"HC2M_WEB_ALLOWED_HOSTS": "nas.local, bridge,", "HC2M_WEB_TRUSTED_PROXIES": "172.30.32.2,2001:db8::/64",
		"HC2M_WEB_ALLOWED_PEERS": "127.0.0.0/8 , 192.0.2.1",
	}
	load := func(yaml string, env Env) *Config {
		t.Helper()
		c, err := Load(strings.NewReader(yaml), env)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for name, c := range map[string]*Config{"file": load(yaml, nil), "env": load(base, env)} {
		if got := fmt.Sprint(c.WebAllowedHosts); got != "[nas.local bridge]" {
			t.Errorf("%s: hosts %s", name, got)
		}
		if got := fmt.Sprint(c.TrustedProxies()); got != "[172.30.32.2/32 2001:db8::/64]" {
			t.Errorf("%s: proxies %s", name, got)
		}
		if got := fmt.Sprint(c.AllowedPeers()); got != "[127.0.0.0/8 192.0.2.1/32]" {
			t.Errorf("%s: peers %s", name, got)
		}
	}
	// An empty variable clears the list of the file.
	c := load(yaml, mapEnv{"HC2M_WEB_ALLOWED_HOSTS": "", "HC2M_WEB_TRUSTED_PROXIES": "", "HC2M_WEB_ALLOWED_PEERS": ""})
	if c.WebAllowedHosts != nil || c.TrustedProxies() != nil || c.AllowedPeers() != nil {
		t.Errorf("empty: %q %v %v", c.WebAllowedHosts, c.TrustedProxies(), c.AllowedPeers())
	}
}

func TestWebAccessKeysAreValidated(t *testing.T) {
	for line, want := range map[string]string{
		`WEB_ALLOWED_HOSTS: ["nas.local:8080"]`:       `WEB_ALLOWED_HOSTS takes names without scheme, port or wildcard, got "nas.local:8080"`,
		`WEB_ALLOWED_HOSTS: ["*.local"]`:              `got "*.local"`,
		`WEB_TRUSTED_PROXIES: [127.0.0.1, nas.local]`: `WEB_TRUSTED_PROXIES takes addresses and CIDR prefixes such as 192.0.2.10 or 192.0.2.0/24, got "nas.local"`,
		`WEB_ALLOWED_PEERS: [192.0.2.0/33]`:           `WEB_ALLOWED_PEERS takes addresses and CIDR prefixes such as 192.0.2.10 or 192.0.2.0/24, got "192.0.2.0/33"`,
	} {
		_, err := Load(strings.NewReader("MQTT_SERVER: tcp://h:1883\nWEB_ENABLE: true\n"+line+"\n"), nil)
		ve, ok := errors.AsType[*ValidationError](err)
		if !ok || len(ve.Issues) != 1 || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %s", line, err, want)
		} else if ve.Config == nil || ve.Config.MQTTServer != "tcp://h:1883" {
			t.Errorf("%s: the error lacks the configuration", line)
		}
		if _, err := Load(strings.NewReader("MQTT_SERVER: tcp://h:1883\n"+line+"\n"), nil); err != nil {
			t.Errorf("%s without the page: %v", line, err)
		}
	}
}

// The template lists the keys.
func TestWebAccessKeysInTheTemplate(t *testing.T) {
	b, err := os.ReadFile("../../config-template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"WEB_ALLOWED_HOSTS", "WEB_TRUSTED_PROXIES", "WEB_ALLOWED_PEERS"} {
		if !strings.Contains(string(b), "\n# "+key+":") {
			t.Errorf("config-template.yaml lacks %s", key)
		}
	}
}
