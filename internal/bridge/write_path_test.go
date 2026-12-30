// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// writableDevice is a connected appliance with one writable feature of each
// type a value is converted for.
func writableDevice(t *testing.T) (*Bridge, *Device, *fakeSocket) {
	t.Helper()
	setting := func(uid int, name string, pt profile.ProtocolType) *profile.Entry {
		return &profile.Entry{
			UID: uid, Name: "Muster.Toaster.Setting." + name, Kind: profile.KindSetting,
			ProtocolType: pt, Access: "readwrite", Available: true,
		}
	}
	level := setting(0x0901, "Level", profile.ProtocolInteger)
	level.HasMin, level.Min, level.HasMax, level.Max, level.HasStep, level.StepSize = true, 30, true, 90, true, 5
	door := setting(0x0902, "Door", profile.ProtocolInteger)
	door.Enumeration = map[int]string{0: "Open", 1: "Closed"}
	entries := []*profile.Entry{
		level, door, setting(0x0903, "Light", profile.ProtocolBoolean),
		setting(0x0904, "Label", profile.ProtocolString), setting(0x0905, "Plan", profile.ProtocolObject),
	}
	sock := newFakeSocket()
	sess := homeconnect.NewSession(sock, homeconnect.SessionConfig{SendTimeout: time.Second, HandshakeTimeout: time.Second})
	app := homeconnect.NewAppliance(sess, &profile.Description{Entries: entries}, nil)
	if err := app.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	b := testBridge()
	b.cfg.Language = "de"
	dev := &Device{name: "d", haID: haIDFor("d"), app: app, topics: newDeviceTopics(testLayout("homeconnect"), haIDFor("d"))}
	b.devices = []*Device{dev}
	return b, dev, sock
}

// written is the value of the last write the appliance got, as JSON.
func written(t *testing.T, sock *fakeSocket) string {
	t.Helper()
	w := sock.sentTo("/ro/values")
	if len(w) == 0 {
		return "nothing"
	}
	out, err := json.Marshal(w[len(w)-1].Data[0]["value"])
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestTheWebWritesWhatMQTTWrites sends each value over both ways and compares
// what reaches the appliance.
func TestTheWebWritesWhatMQTTWrites(t *testing.T) {
	for _, tc := range []struct {
		feature string
		web     any
		mqtt    string
		want    string
	}{
		{"Level", 42.0, "42", "40"},
		{"Level", "43", "43", "45"},
		{"Level", 200.0, "200", "90"},
		{"Level", -4.0, "-4", "30"},
		{"Level", "warm", "warm", "nothing"},
		{"Door", "Closed", "Closed", "1"},
		{"Door", "geschlossen", "geschlossen", "1"},
		{"Door", 1.0, "1", "1"},
		{"Door", "ajar-ish", "ajar-ish", "nothing"},
		{"Light", true, "true", "true"},
		{"Light", "on", "on", "true"},
		{"Light", "1", "1", "true"},
		{"Light", "0", "0", "false"},
		{"Light", "maybe", "maybe", "nothing"},
		{"Label", "Bread", "Bread", `"Bread"`},
		{"Plan", map[string]any{"a": 1.0}, `{"a":1}`, `{"a":1}`},
		{"Plan", `{"a":1}`, `{"a":1}`, `{"a":1}`},
	} {
		feature := "Muster.Toaster.Setting." + tc.feature
		b, dev, sock := writableDevice(t)
		sendSet(t, b, dev, "Muster/Toaster/Setting/"+tc.feature, []byte(tc.mqtt))
		if got := written(t, sock); got != tc.want {
			t.Errorf("MQTT %s = %s wrote %s, want %s", tc.feature, tc.mqtt, got, tc.want)
		}

		b, _, sock = writableDevice(t)
		err := b.Dispatch(t.Context(), "d", feature, tc.web)
		if got := written(t, sock); got != tc.want {
			t.Errorf("web %s = %v wrote %s (error %v), want %s", tc.feature, tc.web, got, err, tc.want)
		}
		if refused := tc.want == "nothing"; refused != errors.Is(err, ErrUnroutable) {
			t.Errorf("web %s = %v: error %v", tc.feature, tc.web, err)
		}
	}
}

// TestDispatchWaitsForTheWriteWindow: a write that meets a closed window is
// tried again, as one over MQTT is, and the answer is the last one.
func TestDispatchWaitsForTheWriteWindow(t *testing.T) {
	refuse := func(times int) func(*homeconnect.Message, int) (*homeconnect.Message, bool) {
		return func(req *homeconnect.Message, call int) (*homeconnect.Message, bool) {
			if req.Resource != "/ro/values" || call > times {
				return nil, false
			}
			code := 541
			return &homeconnect.Message{SID: req.SID, MsgID: req.MsgID, Resource: req.Resource, Action: homeconnect.ActionResponse, Code: &code}, true
		}
	}
	b, _, sock := writableDevice(t)
	sock.override = refuse(1)
	if err := b.Dispatch(t.Context(), "d", "Muster.Toaster.Setting.Light", true); err != nil {
		t.Errorf("a window that opens again: %v", err)
	}
	if n := len(sock.sentTo("/ro/values")); n != 2 {
		t.Errorf("%d writes, want 2", n)
	}

	b, _, sock = writableDevice(t)
	sock.override = refuse(100)
	err := b.Dispatch(t.Context(), "d", "Muster.Toaster.Setting.Light", true)
	if code, ok := DeviceErrorCode(err); !ok || code != 541 {
		t.Errorf("a window that stays closed: %v, want the appliance's 541", err)
	}
	if n := len(sock.sentTo("/ro/values")); n != b.cmdRetries+1 {
		t.Errorf("%d writes, want %d", n, b.cmdRetries+1)
	}
}

// TestDispatchCancelledWhileWaiting: a request whose client has gone does not
// report success.
func TestDispatchCancelledWhileWaiting(t *testing.T) {
	b, dev, sock := writableDevice(t)
	b.cmdRetryDelay = time.Minute
	dev.app.ApplyValues([]map[string]any{{"uid": 0x0903, "available": false}})
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(10*time.Millisecond, cancel)
	if err := b.Dispatch(ctx, "d", "Muster.Toaster.Setting.Light", true); !errors.Is(err, ErrNotWritable) {
		t.Errorf("error %v, want ErrNotWritable", err)
	}
	if got := written(t, sock); got != "nothing" {
		t.Errorf("wrote %s", got)
	}
}

// TestDispatchEmptyValue: an empty text clears a text and stops a program; a
// request without a value does neither.
func TestDispatchEmptyValue(t *testing.T) {
	b, _, sock := writableDevice(t)
	if err := b.Dispatch(t.Context(), "d", "Muster.Toaster.Setting.Label", ""); err != nil || written(t, sock) != `""` {
		t.Errorf("empty text: error %v, wrote %s", err, written(t, sock))
	}
	b, sock = dispatchBridge(t, "Dishwasher")
	const program = "Dishcare.Dishwasher.Program.Eco50"
	if err := b.Dispatch(t.Context(), "d", program, nil); !errors.Is(err, ErrUnroutable) {
		t.Errorf("no value: %v, want ErrUnroutable", err)
	}
	if n := len(sock.sentTo("/ro/activeProgram")); n != 0 {
		t.Errorf("no value: %d program requests", n)
	}
	if err := b.Dispatch(t.Context(), "d", program, ""); err != nil {
		t.Fatal(err)
	}
	if r := sock.sentTo("/ro/activeProgram"); len(r) != 1 || r[0].Action != homeconnect.ActionDelete {
		t.Errorf("empty text on a program: %+v, want one DELETE", r)
	}
}

// TestEnumNameWinsOverALabel: a member's own name is that member, also when it
// reads like the label of another one, and a label two members share is
// refused.
func TestEnumNameWinsOverALabel(t *testing.T) {
	b := testBridge()
	b.cfg.Language = "de"
	e := homeconnect.NewAppliance(nil, &profile.Description{Entries: []*profile.Entry{{
		UID: 1, Name: "Muster.Toaster.Setting.Mode", Kind: profile.KindSetting, ProtocolType: profile.ProtocolInteger,
		Access: "readwrite", Available: true,
		Enumeration: map[int]string{0: "NormalPlus", 1: "Normal", 2: "Off", 3: "UlOff"},
	}}}, nil).Entities()[0]
	for _, c := range []struct {
		text string
		want any
	}{
		{"Normal", 1},
		{"NORMAL", 1},
		{"NormalPlus", 0},
		{"Normal +", 0},
		{"Off", 2},
		{"UlOff", 3},
		{"Aus (UlOff)", 3},
		{"Aus", nil},
		{"3", "3"},
	} {
		got, err := b.writeValue(e, publisher.SetValue{Text: c.text})
		if got != c.want || (err != nil) != (c.want == nil) {
			t.Errorf("%q = %v, %v, want %v", c.text, got, err, c.want)
		}
	}
}
