// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package diag

import (
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/slug"
)

// IdentifyHost names this computer and the home directory in rec: what is
// known before the configuration is.
func IdentifyHost(rec *diagreport.Recorder) {
	host, _ := os.Hostname()
	rec.Identify("host", particular(host)...)
	// Paths in an error or in the log may name the user.
	if home, err := os.UserHomeDir(); err == nil && home != "/root" && home != "/" {
		rec.Identify("file", home)
		rec.Identify("name", particular(filepath.Base(home))...)
	}
}

// IdentifyConfig names the identifiers of the configuration in rec, so the
// public variant hashes them wherever they appear.
func IdentifyConfig(rec *diagreport.Recorder, cfg *config.Config) {
	IdentifyHost(rec)
	broker, login, _ := splitServer(cfg.MQTTServer)
	rec.Identify("host", particular(broker)...)
	rec.Identify("host", particular(slices.Clone(cfg.WebAllowedHosts)...)...)
	rec.Identify("name", particular(login, cfg.MQTTLogin, cfg.WebUser)...)
	rec.Identify("file", cfg.MQTTTLSCA)
	rec.Identify("topic", particular(cfg.MQTTTopic)...)
}

// IdentifyDevice names an entry of devices.yaml in rec. The slug is the
// appliance's name in the discovery topics, and the description's file is
// called after the haId.
func IdentifyDevice(rec *diagreport.Recorder, dc *profile.DeviceConfig) {
	rec.Identify("device", dc.Name, slug.Slug(dc.Name), dc.HaID, dc.Host, dc.Description)
	if id, _, err := profile.ResolveHaID(*dc, nil); err == nil {
		rec.Identify("device", id)
	}
}

// particular leaves out the names every installation may have, "mqtt" or
// "homeassistant": they identify nobody, and hashing them would make the
// log's own names unreadable.
func particular(names ...string) []string {
	const common = "homeconnect2mqtt homeassistant"
	return slices.DeleteFunc(names, func(n string) bool {
		return strings.Contains(common, strings.ToLower(n))
	})
}

// splitServer is the host, the user and the password in MQTT_SERVER. It
// also reads one that is not a valid URL: that is what a report of a failed
// start shows.
func splitServer(server string) (host, user, password string) {
	_, rest, ok := strings.Cut(server, "://")
	if !ok {
		rest = server
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		user, password, _ = strings.Cut(rest[:i], ":")
		rest = rest[i+1:]
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if h, _, err := net.SplitHostPort(rest); err == nil {
		rest = h
	}
	if u, err := url.PathUnescape(user); err == nil {
		user = u
	}
	return strings.Trim(rest, "[]"), user, password
}
