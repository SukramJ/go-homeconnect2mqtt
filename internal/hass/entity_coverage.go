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
