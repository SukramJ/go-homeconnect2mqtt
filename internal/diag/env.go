// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package diag

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/version"
)

// Repository is where issues about this bridge go.
const Repository = "SukramJ/go-homeconnect2mqtt"

// appName names the bridge in reports and in the state directory.
const appName = "homeconnect2mqtt"

// Dir is the directory the reports are kept in: <data>/diagreports, where
// data is HC2M_DATA_DIR (the add-on sets /data), else the XDG state
// directory. Empty when none can be found: the reports then stay in memory.
func Dir(getenv func(string) string) string {
	if d := getenv(config.EnvPrefix + "DATA_DIR"); d != "" {
		return filepath.Join(d, "diagreports")
	}
	if d := getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, appName, "diagreports")
	}
	if home := getenv("HOME"); home != "" {
		return filepath.Join(home, ".local", "state", appName, "diagreports")
	}
	return ""
}

// Install names how the bridge runs: the Home Assistant add-on (the
// Supervisor sets SUPERVISOR_TOKEN), a container, or a plain binary.
func Install(getenv func(string) string, exists func(string) bool) string {
	switch {
	case getenv("SUPERVISOR_TOKEN") != "":
		return "addon"
	case exists("/.dockerenv") || exists("/run/.containerenv"):
		return "container"
	default:
		return "binary"
	}
}

// Bridge names this build for the reports.
func Bridge() diagreport.Bridge {
	build := "cgo-free"
	if homeconnect.TLSPSKSupported {
		build = "tlspsk"
	}
	return diagreport.Bridge{
		Name:       appName,
		Version:    version.Version,
		Commit:     version.Commit,
		Build:      build,
		Install:    Install(os.Getenv, fileExists),
		Repository: Repository,
		// The texts of the bug report form's installation options.
		InstallOptions: map[string]string{
			"addon":     "Home Assistant add-on",
			"container": "Docker image (built from this repository)",
			"binary":    "Binary (release archive)",
		},
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Environment is the configuration as a report shows it: its shape and
// the switches that change behaviour, never a password, a host or a key.
// cfg is read when a report begins; nil (no configuration yet) yields
// nothing.
func Environment(cfg func() *config.Config, devices func() []string) func() []diagreport.Attr {
	start := time.Now()
	return func() []diagreport.Attr {
		out := []diagreport.Attr{{Key: "uptime", Value: time.Since(start).Round(time.Second).String()}}
		c := cfg()
		if c == nil {
			return out
		}
		scheme := c.MQTTServer
		if i := strings.Index(scheme, "://"); i >= 0 {
			scheme = scheme[:i]
		} else {
			scheme = ""
		}
		out = append(out,
			diagreport.Attr{Key: "mqtt_scheme", Value: scheme},
			diagreport.Attr{Key: "mqtt_tls", Value: strconv.FormatBool(c.MQTTUsesTLS())},
			diagreport.Attr{Key: "mqtt_login", Value: strconv.FormatBool(c.MQTTLogin != "")},
			diagreport.Attr{Key: "mqtt_qos", Value: strconv.Itoa(c.QoSLevel())},
			diagreport.Attr{Key: "hass_enable", Value: strconv.FormatBool(c.HASSEnable)},
			diagreport.Attr{Key: "hass_discovery", Value: c.HASSDiscovery},
			diagreport.Attr{Key: "language", Value: c.Language},
			diagreport.Attr{Key: "debug", Value: strconv.FormatBool(c.Debug)},
			diagreport.Attr{Key: "web_auth", Value: strconv.FormatBool(c.WebUser != "" || c.WebPassword != "")},
			diagreport.Attr{Key: "handshake_timeout", Value: c.HandshakeTimeoutDuration().String()},
			diagreport.Attr{Key: "send_timeout", Value: c.SendTimeoutDuration().String()},
			diagreport.Attr{Key: "heartbeat", Value: c.HeartbeatDuration().String()},
		)
		if devices != nil {
			out = append(out, diagreport.Attr{Key: "connection_types", Value: strings.Join(devices(), ",")})
		}
		return out
	}
}

// Secrets are the secret values of the running configuration the
// redactor must know: the passwords, one in MQTT_SERVER included, and every
// appliance's keys.
func Secrets(cfg *config.Config, keys ...string) []string {
	out := make([]string, 0, 4+len(keys))
	out = append(out, cfg.MQTTPassword, cfg.WebPassword)
	if _, _, pw := splitServer(cfg.MQTTServer); pw != "" {
		out = append(out, pw)
		if plain, err := url.PathUnescape(pw); err == nil && plain != pw {
			out = append(out, plain)
		}
	}
	return append(out, keys...)
}

// SecretKeys are the attribute keys that carry an appliance key, beside
// the redactor's own list (profile.RedactAttr's keys).
var SecretKeys = []string{"psk", "psk64", "iv", "iv64", "aesiv", "deviceid", "serialnumber", "shipski", "mac"}
