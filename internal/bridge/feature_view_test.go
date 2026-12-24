// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"slices"
	"testing"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/state"
)

// TestFeatureViewCarriesTheDeviceClass, also with Home Assistant discovery
// switched off.
func TestFeatureViewCarriesTheDeviceClass(t *testing.T) {
	app := homeconnect.NewAppliance(nil, &profile.Description{Entries: []*profile.Entry{
		{UID: 1, Name: "Muster.Toaster.Status.Temperature", Kind: profile.KindStatus, ProtocolType: profile.ProtocolFloat, ContentType: "temperatureCelsius", Access: "read", Available: true},
		{UID: 2, Name: "Muster.Toaster.Status.Crumbs", Kind: profile.KindStatus, ProtocolType: profile.ProtocolInteger, Access: "read", Available: true},
	}}, nil)
	b := testBridge()
	d := &Device{name: "d", haID: "HA", app: app, topics: newDeviceTopics(testLayout("homeconnect"), "HA")}
	e, _ := app.Entity(1)
	if f := b.featureView(d, e); f.DeviceClass == nil || *f.DeviceClass != "temperature" {
		t.Errorf("device class = %v, want temperature", f.DeviceClass)
	}
	e, _ = app.Entity(2)
	if f := b.featureView(d, e); f.DeviceClass != nil {
		t.Errorf("device class = %q, want none", *f.DeviceClass)
	}
}

// TestFeatureViewOptionsKeepTheirOrder: the page rebuilds its selection from
// them on every update.
func TestFeatureViewOptionsKeepTheirOrder(t *testing.T) {
	app := homeconnect.NewAppliance(nil, &profile.Description{Entries: []*profile.Entry{{
		UID: 1, Name: "Muster.Toaster.Setting.Browning", Kind: profile.KindSetting, ProtocolType: profile.ProtocolInteger,
		Enumeration: map[int]string{4: "Dark", 1: "Pale", 3: "Brown", 2: "Golden"}, Access: "readwrite", Available: true,
	}}}, nil)
	b := testBridge()
	d := &Device{name: "d", haID: "HA", app: app, topics: newDeviceTopics(testLayout("homeconnect"), "HA")}
	e, _ := app.Entity(1)
	for range 50 {
		if got := b.featureView(d, e).Options; !slices.Equal(got, []string{"Pale", "Golden", "Brown", "Dark"}) {
			t.Fatalf("options = %v, want them by value", got)
		}
	}
}

// TestTheModelCodeReachesTheStore: from the description to the device API.
func TestTheModelCodeReachesTheStore(t *testing.T) {
	stub := newStubMQTT()
	desc := smallDescription(t)
	desc.Vib = "SMV6ZCX01G"
	st := state.New()
	if _, err := New(Deps{
		Config: testCfg(), MQTT: stub, Plane: testPlane(stub), State: st,
		Devices: []DeviceSpec{{
			Config:      profile.DeviceConfig{Name: "dw", HaID: haIDFor("dw"), Host: "h", ConnectionType: profile.ConnectionTLS, PSK64: b64(32)},
			Description: desc,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if d, ok := st.Device("dw"); !ok || d.Device.Vib != "SMV6ZCX01G" {
		t.Errorf("device = %+v, want the model code", d.Device)
	}
}
