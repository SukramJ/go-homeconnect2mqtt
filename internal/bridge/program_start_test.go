// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

const (
	uidEco, uidAuto            = 100, 101
	uidStartCommand            = 50
	uidActive, uidSelected     = 10, 11
	featureEco                 = "Dishcare.Dishwasher.Program.Eco50"
	featureActive, featureSele = "BSH.Common.Root.ActiveProgram", "BSH.Common.Root.SelectedProgram"
)

// commandStartDevice is a connected appliance that is started with the
// command StartProgram, and has the program Auto selected at its panel. It
// takes a selection, and reports it when reports is set.
func commandStartDevice(t *testing.T, reports bool, without ...string) (*Bridge, *Device, *fakeSocket) {
	t.Helper()
	enum := map[int]string{uidEco: "Eco50", uidAuto: "Auto"}
	var entries []*profile.Entry
	for _, e := range []*profile.Entry{
		{UID: uidEco, Name: featureEco, Kind: profile.KindProgram, Available: true},
		{UID: uidAuto, Name: "Dishcare.Dishwasher.Program.Auto", Kind: profile.KindProgram, Available: true},
		{UID: uidStartCommand, Name: "BSH.Common.Command.StartProgram", Kind: profile.KindCommand, Access: "writeonly", Available: true, ProtocolType: profile.ProtocolBoolean},
		{UID: uidActive, Name: featureActive, Kind: profile.KindActiveProgram, Access: "readwrite", Available: true, Enumeration: enum},
		{UID: uidSelected, Name: featureSele, Kind: profile.KindSelectedProgram, Access: "readwrite", Available: true, Enumeration: enum},
	} {
		if len(without) == 0 || e.Name != without[0] {
			entries = append(entries, e)
		}
	}
	sock := newFakeSocket()
	sock.initial = []map[string]any{{"uid": uidSelected, "value": uidAuto}}
	sock.override = func(req *homeconnect.Message, _ int) (*homeconnect.Message, bool) {
		if req.Resource == "/ro/selectedProgram" && reports {
			sock.enqueue(&homeconnect.Message{
				SID: 1, MsgID: 900, Resource: "/ro/values", Version: 1, Action: homeconnect.ActionNotify,
				Data: []map[string]any{{"uid": uidSelected, "value": req.Data[0]["program"]}},
			})
		}
		return nil, false
	}
	sess := homeconnect.NewSession(sock, homeconnect.SessionConfig{SendTimeout: time.Second, HandshakeTimeout: time.Second})
	app := homeconnect.NewAppliance(sess, &profile.Description{Entries: entries}, nil)
	if err := app.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	b := testBridge()
	b.cfg.SendTimeout = 1
	dev := &Device{name: "d", haID: haIDFor("d"), app: app, topics: newDeviceTopics(testLayout("homeconnect"), haIDFor("d"))}
	b.devices = []*Device{dev}
	return b, dev, sock
}

// sentRequests lists what the appliance was sent after the first values, as
// resource and program or uid.
func sentRequests(sock *fakeSocket) (out []string) {
	sock.mu.Lock()
	defer sock.mu.Unlock()
	for _, m := range sock.sent {
		switch m.Resource {
		case "/ro/selectedProgram", "/ro/activeProgram", "/ro/values":
			v := m.Data[0]["program"]
			if v == nil {
				v = m.Data[0]["uid"]
			}
			out = append(out, m.Resource+" "+strconv.Itoa(dataInt(v)))
		}
	}
	return out
}

// TestNamedStartSelectsTheProgramFirst: the command StartProgram starts what
// is selected, so a program that is named is selected before it.
func TestNamedStartSelectsTheProgramFirst(t *testing.T) {
	for _, tc := range []struct{ feature, value string }{
		{featureEco, "start"},
		{featureActive, "Eco50"},
		{featureActive, featureEco},
	} {
		b, _, sock := commandStartDevice(t, true)
		if err := b.Dispatch(t.Context(), "d", tc.feature, tc.value); err != nil {
			t.Errorf("%s = %s: %v", tc.feature, tc.value, err)
		}
		wantRequests(t, sock, "/ro/selectedProgram 100", "/ro/values 50")
	}
}

// TestNamedStartNeedsTheSelection: without the appliance's word that the named
// program is the selected one, nothing is started.
func TestNamedStartNeedsTheSelection(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		b, _, sock := commandStartDevice(t, false)
		code := 541
		sock.override = func(req *homeconnect.Message, _ int) (*homeconnect.Message, bool) {
			return &homeconnect.Message{SID: req.SID, MsgID: req.MsgID, Resource: req.Resource, Version: 1, Action: homeconnect.ActionResponse, Code: &code}, true
		}
		if err := b.Dispatch(t.Context(), "d", featureEco, "start"); !isWriteWindowError(err) {
			t.Errorf("err = %v, want the appliance's 541", err)
		}
		wantRequests(t, sock, "/ro/selectedProgram 100")
	})
	t.Run("not reported", func(t *testing.T) {
		b, _, sock := commandStartDevice(t, false)
		if err := b.Dispatch(t.Context(), "d", featureEco, "start"); !errors.Is(err, homeconnect.ErrProgramNotSelected) {
			t.Errorf("err = %v, want ErrProgramNotSelected", err)
		}
		wantRequests(t, sock, "/ro/selectedProgram 100")
	})
	t.Run("no selected-program feature", func(t *testing.T) {
		b, _, sock := commandStartDevice(t, true, featureSele)
		if err := b.Dispatch(t.Context(), "d", featureEco, "start"); !errors.Is(err, homeconnect.ErrProgramNotSelected) {
			t.Errorf("err = %v, want ErrProgramNotSelected", err)
		}
		wantRequests(t, sock)
	})
}

// TestStartControlLeavesTheSelection: the start control means the program that
// is selected at the appliance, and does not select one.
func TestStartControlLeavesTheSelection(t *testing.T) {
	b, dev, sock := commandStartDevice(t, true)
	sendSet(t, b, dev, "_control/start_program", []byte("PRESS"))
	wantRequests(t, sock, "/ro/values 50")
}

func wantRequests(t *testing.T, sock *fakeSocket, want ...string) {
	t.Helper()
	if got := sentRequests(sock); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}
