// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"errors"
	"testing"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/i18n"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

func TestProgLeaf(t *testing.T) {
	if got := progLeaf("Dishcare.Dishwasher.Program.Eco50"); got != "Eco50" {
		t.Errorf("progLeaf full = %q, want Eco50", got)
	}
	if got := progLeaf("Eco50"); got != "Eco50" {
		t.Errorf("progLeaf bare = %q, want Eco50", got)
	}
}

func TestProgLeafEdges(t *testing.T) {
	cases := []struct{ in, want string }{
		{"A.B.Eco50", "Eco50"},
		{"Eco50", "Eco50"}, // no separator: the whole name
		{"", ""},
		{"A.", ""},          // empty last segment
		{".Eco50", "Eco50"}, // empty first segment
		{"A..B", "B"},
	}
	for _, c := range cases {
		if got := progLeaf(c.in); got != c.want {
			t.Errorf("progLeaf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestProgramPayloadNone pins the idle case: an appliance reports its
// active/selected program as a raw uid (0 when nothing runs), which is not one
// of the select's program options — publishing it made HA log "Invalid option",
// so an unresolved program publishes HA's "None" as its `val` and clears the
// entity. A known program carries its token, the feature name, and never
// the localized label it published before 0.15.0.
func TestProgramPayloadNone(t *testing.T) {
	dev, _ := connectedDevice(t, "Dishwasher")
	active, ok := dev.app.EntityByName("BSH.Common.Root.ActiveProgram")
	if !ok {
		t.Fatal("ActiveProgram entity missing")
	}
	cases := []struct {
		value any
		want  string
	}{
		{0, payloadNone},      // idle
		{0x9999, payloadNone}, // a uid the profile does not name
		{0x0620, "Eco50"},     // the one known program: its token, not the label "Eco 50 °C"
	}
	for _, c := range cases {
		dev.app.ApplyValues([]map[string]any{{"uid": active.UID(), "value": c.value}})
		if got := statusValue(active); got != c.want {
			t.Errorf("statusValue(program=%v) = %v, want %q", c.value, got, c.want)
		}
	}
}

// programsDevice is an appliance with programs of the given names, numbered
// from 100.
func programsDevice(names ...string) *Device {
	entries := make([]*profile.Entry, len(names))
	for i, n := range names {
		entries[i] = &profile.Entry{UID: 100 + i, Name: n, Kind: profile.KindProgram, Available: true}
	}
	return &Device{app: homeconnect.NewAppliance(nil, &profile.Description{Entries: entries}, nil)}
}

// TestProgramNameResolves pins how a program is named: its own name wins over
// the label of another one and over a uid, a label has to be unambiguous.
func TestProgramNameResolves(t *testing.T) {
	const ns = "Dishcare.Dishwasher.Program."
	dev := programsDevice(ns+"NormalPlus", ns+"Normal", ns+"Eco50", ns+"Auto2",
		"BSH.Common.Program.Favorite.001", "Muster.A.Program.Cotton", "Muster.B.Program.Cotton")
	b := testBridge()
	b.cfg.Language = "de"
	for _, c := range []struct {
		name string
		uid  int
		err  error
	}{
		{"Normal", 101, nil},
		{"normal", 101, nil},
		{"Normal +", 100, nil},
		{ns + "NormalPlus", 100, nil},
		{"Eco 50 °C", 102, nil},
		{"Auto 2", 103, nil},
		{"001", 104, nil},
		{"102", 102, nil},
		{"Cotton", 0, i18n.ErrAmbiguousMember},
		{"Muster.B.Program.Cotton", 106, nil},
		{"Nope", 0, i18n.ErrNoMember},
	} {
		if uid, err := b.resolveProgramUID(dev, c.name); uid != c.uid || !errors.Is(err, c.err) {
			t.Errorf("%q = %d, %v, want %d, %v", c.name, uid, err, c.uid, c.err)
		}
	}
	if _, err := b.namedProgram(dev, "Cotton"); !errors.Is(err, ErrUnroutable) {
		t.Errorf("ambiguous program = %v, want ErrUnroutable", err)
	}
}
