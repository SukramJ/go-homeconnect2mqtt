// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// Onboarding offers the device actions of the diagnostics section: an
// appliance's profile with what the bridge maps of each feature, and a
// learn recording of what it reports while its user operates it. It
// satisfies go-bridgeui's Onboarding.
type Onboarding struct{ b *Bridge }

// Onboarding returns the bridge's device actions.
func (b *Bridge) Onboarding() *Onboarding { return &Onboarding{b: b} }

// DeviceProfile reads device's profile: every feature the appliance's
// profile describes, its current value and what discovery makes of it.
// Home Connect support is profile-driven, so every appliance with a
// profile is known; a feature without a catalogue entry is generic.
func (o *Onboarding) DeviceProfile(_ context.Context, device string) (string, diagreport.DeviceProfile, error) {
	d, ok := o.b.deviceByName(device)
	if !ok {
		return "", diagreport.DeviceProfile{}, fmt.Errorf("%w: %s", ErrDeviceNotFound, device)
	}
	info := d.app.Info()
	p := diagreport.DeviceProfile{
		Known: true,
		Identity: []diagreport.Attr{
			{Key: "brand", Value: info.Brand},
			{Key: "model", Value: info.Model},
			{Key: "type", Value: info.Type},
			{Key: "version", Value: strconv.Itoa(info.Version)},
			{Key: "revision", Value: strconv.Itoa(info.Revision)},
			{Key: "connection_type", Value: d.connType},
		},
	}
	for _, e := range d.app.Entities() {
		p.Capabilities = append(p.Capabilities, o.capability(d, e))
	}
	return d.model(), p, nil
}

// capability is one entity of a device profile.
func (o *Onboarding) capability(d *Device, e *homeconnect.Entity) diagreport.Capability {
	key := e.Name()
	if key == "" {
		key = "uid " + strconv.Itoa(e.UID())
	}
	c := diagreport.Capability{
		Key:    key,
		Name:   string(e.Desc.Kind),
		Type:   string(e.Desc.ProtocolType),
		Access: e.Access(),
		Range:  rangeOf(e.Desc),
	}
	if e.Desc.IsEnum() {
		for _, v := range slices.Sorted(maps.Keys(e.Desc.Enumeration)) {
			c.Values = append(c.Values, e.Desc.Enumeration[v])
		}
	}
	if e.HasValue() {
		c.Value = fmt.Sprint(e.Value())
	}
	switch {
	case e.Name() == "":
		c.Coverage, c.Reason = diagreport.CoverageUnknown, "the profile names no feature for this uid"
		return c
	case e.Desc.IsEnum() && e.HasValue() && !e.HasEnumName(c.Value):
		c.Coverage, c.Reason = diagreport.CoverageUnknown, "value "+c.Value+" has no enumeration entry"
		return c
	}
	if o.b.hass == nil {
		c.Coverage, c.Mapping = diagreport.CoverageGeneric, "mqtt state topic (Home Assistant discovery off)"
		return c
	}
	cov := o.b.hass.Coverage(d.name, e)
	switch {
	case !cov.Published:
		c.Coverage, c.Reason = diagreport.CoverageSkipped, cov.Reason
	case cov.Curated:
		c.Coverage, c.Mapping = diagreport.CoverageCurated, "mapping.yaml: "+e.Name()
	default:
		c.Coverage, c.Mapping = diagreport.CoverageGeneric, "discovery fallback: "+cov.Platform
	}
	if cov.Published {
		c.Entities = []diagreport.Entity{{
			Platform: cov.Platform, ObjectID: cov.ObjectID, Category: cov.Category, DeviceClass: cov.DeviceClass,
		}}
	}
	return c
}

// rangeOf renders a feature's bounds as "min..max/step".
func rangeOf(e *profile.Entry) string {
	if !e.HasMin && !e.HasMax && !e.HasStep {
		return ""
	}
	num := func(has bool, v float64) string {
		if !has {
			return ""
		}
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	r := num(e.HasMin, e.Min) + ".." + num(e.HasMax, e.Max)
	if e.HasStep {
		r += "/" + num(true, e.StepSize)
	}
	return r
}

// Watch feeds device's NOTIFY values into a learn recording: every value
// the appliance reports differently from the one before as a change, every
// event as an event. It only listens; it sends the appliance nothing. The
// appliance pushes each change, so the interval is zero.
func (o *Onboarding) Watch(_ context.Context, device string, rec *diagreport.Recorder) ([]diagreport.Attr, time.Duration, func(), error) {
	d, ok := o.b.deviceByName(device)
	if !ok {
		return nil, 0, nil, fmt.Errorf("%w: %s", ErrDeviceNotFound, device)
	}
	rec.SetModel(d.model())
	d.identify(rec)
	last := map[int]string{}
	var baseline []diagreport.Attr
	for _, e := range d.app.Entities() {
		if e.HasValue() {
			v := fmt.Sprint(e.Value())
			last[e.UID()] = v
			baseline = append(baseline, diagreport.Attr{Key: watchKey(e), Value: v})
		}
	}
	stop := d.diag.watch(func(e *homeconnect.Entity) {
		v := fmt.Sprint(e.Value())
		if e.Desc.Kind == profile.KindEvent {
			rec.Event(watchKey(e), v)
		}
		if prev, seen := last[e.UID()]; !seen || prev != v {
			rec.Change(watchKey(e), prev, v)
			last[e.UID()] = v
		}
	})
	return baseline, 0, stop, nil
}

func watchKey(e *homeconnect.Entity) string {
	if e.Name() != "" {
		return e.Name()
	}
	return "uid " + strconv.Itoa(e.UID())
}

// watch registers fn for every value update of the device and returns the
// func that removes it. fn runs on the appliance's update path: on the
// goroutine that receives updates and, while the values after a connect are
// applied, on the connecting one too, so two calls can overlap.
func (s *diagState) watch(fn func(*homeconnect.Entity)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watchers == nil {
		s.watchers = map[int]func(*homeconnect.Entity){}
	}
	s.nextWatch++
	id := s.nextWatch
	s.watchers[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.watchers, id)
		s.mu.Unlock()
	}
}

// notify hands e to every watcher.
func (s *diagState) notify(e *homeconnect.Entity) {
	s.mu.Lock()
	fns := make([]func(*homeconnect.Entity), 0, len(s.watchers))
	for _, fn := range s.watchers {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn(e)
	}
}
