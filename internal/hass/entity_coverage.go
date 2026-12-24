// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package hass

import (
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// Coverage is what discovery makes of one entity, for a device profile in
// a diagnostic report: the same decisions PublishDevice takes, without
// publishing.
type Coverage struct {
	// Published reports that discovery announces the entity.
	Published bool
	// Curated reports that the operator catalogue (mapping.yaml) has an
	// entry for the feature.
	Curated bool
	// Platform, DeviceClass and Category are what Home Assistant gets.
	Platform, DeviceClass, Category string
	// ObjectID is the entity's discovery object id ("<device>_<feature>").
	ObjectID string
	// Reason says why an entity is not published.
	Reason string
}

// catalogued is what an Enricher may tell beyond the Enricher interface:
// whether it has an entry for a feature at all.
type catalogued interface{ Has(feature string) bool }

// Coverage reports what discovery makes of e on device. It follows
// PublishDevice step by step: the catalogue's exclusion, the platform, the
// enrichment and, in curated mode, the enabled-by-default filter.
func (d *Discovery) Coverage(device string, e *homeconnect.Entity) Coverage {
	var c Coverage
	if cat, ok := d.enrich.(catalogued); ok && e.Name() != "" {
		c.Curated = cat.Has(e.Name())
	}
	if d.enrich != nil && e.Name() != "" && d.enrich.Excluded(e.Name()) {
		c.Reason = "excluded in mapping.yaml"
		return c
	}
	platform, ok := classify(e)
	if !ok {
		c.Reason = "not exposed: kind " + string(e.Desc.Kind)
		return c
	}
	payload := payloadFor(e, platform, device, d.topicsFor(device, e), d.deviceBlockFor(device, profile.DeviceInfo{}))
	d.applyEnrichment(e, payload, platform)
	sanitizeForPlatform(payload, platform)
	if d.curated && disabledByDefault(payload) {
		c.Reason = "disabled by default, left out in curated mode"
		return c
	}
	c.Published = true
	c.Platform = platform
	c.DeviceClass, _ = payload["device_class"].(string)
	c.Category, _ = payload["entity_category"].(string)
	c.ObjectID, _ = payload["object_id"].(string)
	return c
}

// DeviceClass is the device class e has in Home Assistant, the catalogue's
// overrides included, and empty when it has none. Unlike Coverage it builds
// no payload and logs nothing, so it suits a call per value. A nil d answers
// without the catalogue.
func (d *Discovery) DeviceClass(e *homeconnect.Entity) string {
	platform, ok := classify(e)
	if !ok {
		return ""
	}
	dc, unit := deviceClassAndUnit(e)
	sc := stateClassFor(e, platform)
	if d != nil && d.enrich != nil && e.Name() != "" {
		if v, ok := d.enrich.DeviceClass(e.Name()); ok && deviceClassAllowed(platform, v) {
			dc = v
		}
		if v, ok := d.enrich.Unit(e.Name()); ok {
			unit = v
		}
		if v, ok := d.enrich.StateClass(e.Name()); ok {
			sc = v
		}
	}
	p := map[string]any{"device_class": dc, "unit_of_measurement": unit, "state_class": sc}
	if e.Desc.IsEnum() && platform == platformSensor {
		p["options"] = enumOptions(e)
	}
	sanitizeForPlatform(p, platform)
	dc, _ = p["device_class"].(string)
	return dc
}
