// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/hass"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
)

func TestDeviceProfileCoverage(t *testing.T) {
	b := testBridge()
	dev, _ := connectedDevice(t, "Dishwasher")
	b.devices = []*Device{dev}
	o := b.Onboarding()

	if _, _, err := o.DeviceProfile(t.Context(), "nope"); err == nil {
		t.Fatal("unknown device accepted")
	}
	model, p, err := o.DeviceProfile(t.Context(), "d")
	if err != nil {
		t.Fatal(err)
	}
	if model != "BOSCH M" || !p.Known || len(p.Capabilities) == 0 {
		t.Fatalf("model %q profile %+v", model, p)
	}
	for _, c := range p.Capabilities {
		if c.Coverage != diagreport.CoverageGeneric {
			t.Errorf("without discovery %s is %s, want generic", c.Key, c.Coverage)
		}
	}

	b.hass = hass.New(testPlane(newStubMQTT()), "homeassistant", "homeconnect", "en", false, nil)
	_, p, err = o.DeviceProfile(t.Context(), "d")
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]diagreport.Capability{}
	for _, c := range p.Capabilities {
		byKey[c.Key] = c
	}
	power := byKey["BSH.Common.Setting.PowerState"]
	if power.Coverage != diagreport.CoverageGeneric || len(power.Entities) != 1 || power.Entities[0].Platform == "" || power.Access != "readwrite" {
		t.Fatalf("power %+v", power)
	}
}

func TestWatchFeedsChanges(t *testing.T) {
	b := testBridge()
	st, _ := memReports(t)
	b.reports = st
	dev, sock := connectedDevice(t, "Dishwasher")
	dev.app.OnUpdate(func(e *homeconnect.Entity) { dev.diag.notify(e) })
	b.devices = []*Device{dev}
	o := b.Onboarding()

	id, err := st.StartRecording(t.Context(), diagreport.Begin{Subject: "d"}, time.Minute, func(ctx context.Context, rec *diagreport.Recorder) ([]diagreport.Attr, time.Duration, func(), error) {
		return o.Watch(ctx, "d", rec)
	})
	if err != nil {
		t.Fatal(err)
	}
	sock.enqueue(&homeconnect.Message{
		SID: 1, MsgID: 200, Resource: "/ro/values", Action: homeconnect.ActionNotify,
		Data: []map[string]any{{"uid": 0x0340, "value": true}},
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if rs := st.Recordings(); len(rs) == 1 && rs[0].Changes > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	r, err := st.StopRecording(id, "user")
	if err != nil {
		t.Fatal(err)
	}
	if r.Recording == nil || len(r.Recording.Changes) == 0 || r.Recording.Changes[0].Key != "BSH.Common.Setting.PowerState" {
		t.Fatalf("recording %+v", r.Recording)
	}
	if r.Model != "BOSCH M" {
		t.Errorf("model %q", r.Model)
	}
	// The watcher is gone after the stop.
	dev.diag.mu.Lock()
	n := len(dev.diag.watchers)
	dev.diag.mu.Unlock()
	if n != 0 {
		t.Errorf("%d watchers left", n)
	}
}

// TestWatchWhileTheApplianceReconnects: a recording that runs when the
// connection is made again sees the initial values and the changes that
// arrive with them.
func TestWatchWhileTheApplianceReconnects(t *testing.T) {
	const changes = 60
	b := testBridge()
	st, _ := memReports(t)
	b.reports = st
	sock := newFakeSocket()
	sock.initial = []map[string]any{{"uid": 0x0340, "value": false}, {"uid": 0x0702, "value": 0x0620}}
	sock.afterInitial = func() {
		for i := range changes {
			sock.enqueue(&homeconnect.Message{
				SID: 1, MsgID: 200 + i, Resource: "/ro/values", Action: homeconnect.ActionNotify,
				Data: []map[string]any{{"uid": 0x0340, "value": i%2 == 0}},
			})
		}
	}
	sess := homeconnect.NewSession(sock, homeconnect.SessionConfig{SendTimeout: time.Second, HandshakeTimeout: time.Second})
	dev := &Device{name: "d", haID: haIDFor("d"), app: homeconnect.NewAppliance(sess, commandDescription(t, "Dishwasher"), nil)}
	b.devices = []*Device{dev}

	var updates atomic.Int32
	dev.app.OnUpdate(func(e *homeconnect.Entity) {
		dev.diag.notify(e)
		updates.Add(1)
	})
	id, err := st.StartRecording(t.Context(), diagreport.Begin{Subject: "d"}, time.Minute, func(ctx context.Context, rec *diagreport.Recorder) ([]diagreport.Attr, time.Duration, func(), error) {
		return b.Onboarding().Watch(ctx, "d", rec)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := dev.app.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = dev.app.Close() })
	for deadline := time.Now().Add(5 * time.Second); updates.Load() < changes+2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d updates, want %d", updates.Load(), changes+2)
		}
	}
	if _, err := st.StopRecording(id, "user"); err != nil {
		t.Fatal(err)
	}
}
