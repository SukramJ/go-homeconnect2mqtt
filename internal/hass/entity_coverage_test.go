// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package hass

import (
	"log/slog"
	"testing"
)

// TestDeviceClassIsTheOneDiscoveryPublishes compares the class for the web
// with the published one, for every entity and with the shipped catalogue.
func TestDeviceClassIsTheOneDiscoveryPublishes(t *testing.T) {
	d := New(goldenRuntime(&recorder{}), goldenPrefix, goldenRoot, "en", false, slog.New(slog.DiscardHandler))
	d.SetEnricher(pinEnricher(t))
	classes := 0
	for _, e := range pinEntities(t) {
		c := d.Coverage("dw", e)
		if !c.Published {
			continue
		}
		if got := d.DeviceClass(e); got != c.DeviceClass {
			t.Errorf("%s: DeviceClass = %q, discovery publishes %q", e.Name(), got, c.DeviceClass)
		}
		if c.DeviceClass != "" {
			classes++
		}
	}
	if classes == 0 {
		t.Error("no entity has a device class: the comparison says nothing")
	}
}
