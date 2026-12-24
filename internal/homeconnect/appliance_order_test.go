// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"sync/atomic"
	"testing"
	"time"
)

// chattyAppliance completes the handshake and answers the request for the
// mandatory values with "Inactive"; the change to "Run" follows in the very
// next frames, as from an appliance that starts while the bridge connects.
func chattyAppliance(changes int) *scriptedSocket {
	onConnect, base := applianceScript(3, []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}})
	return newScriptedSocket(onConnect, func(req *Message) []*Message {
		if req.Resource != "/ro/allMandatoryValues" {
			return base(req)
		}
		out := []*Message{respondOK(req, []map[string]any{{"uid": 0x0220, "value": 0}, {"uid": 0x0340, "value": false}})}
		for range changes {
			out = append(out, &Message{
				SID: req.SID, MsgID: 900, Resource: "/ro/values", Action: ActionNotify,
				Data: []map[string]any{{"uid": 0x0220, "value": 3}},
			})
		}
		return out
	})
}

// TestAChangeDuringTheConnectIsNotOverwritten: the answer with the initial
// values was sent before the change, so the change has the last word.
func TestAChangeDuringTheConnectIsNotOverwritten(t *testing.T) {
	const changes = 3
	for range 200 {
		sock := chattyAppliance(changes)
		a := NewAppliance(newTestSession(t, sock), testDescription(t), nil)
		var seen atomic.Int32
		done := make(chan struct{})
		// applianceScript answers allDescriptionChanges with a uid this
		// profile does not have: the callbacks are the two initial values
		// and the changes.
		a.OnUpdate(func(*Entity) {
			if seen.Add(1) == 2+changes {
				close(done)
			}
		})
		if err := a.Connect(t.Context()); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%d updates, want %d", seen.Load(), 2+changes)
		}
		e, _ := a.Entity(0x0220)
		got := e.Value()
		_ = a.Close()
		if got != "Run" {
			t.Fatalf("OperationState = %v after the connect, want the later Run", got)
		}
	}
}

// TestUpdatesArriveOneAtATime: whoever registers with OnUpdate may keep state
// of its own without a lock, also while the initial values are applied.
func TestUpdatesArriveOneAtATime(t *testing.T) {
	const changes = 40
	sock := chattyAppliance(changes)
	a := NewAppliance(newTestSession(t, sock), testDescription(t), nil)
	calls := map[int]int{} // deliberately unguarded
	total := 0
	done := make(chan struct{})
	a.OnUpdate(func(e *Entity) {
		calls[e.UID()]++
		total++
		if total == 2+changes {
			close(done)
		}
	})
	if err := a.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = a.Close() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("not every update arrived")
	}
}

// TestTheInitialValuesAreThereWhenConnectReturns: the bridge announces the
// appliance as connected right after.
func TestTheInitialValuesAreThereWhenConnectReturns(t *testing.T) {
	for range 50 {
		a := NewAppliance(newTestSession(t, chattyAppliance(0)), testDescription(t), nil)
		if err := a.Connect(t.Context()); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		e, _ := a.Entity(0x0340)
		if !e.HasValue() || e.Value() != false {
			t.Fatalf("PowerState = %v right after the connect, want false", e.Value())
		}
		_ = a.Close()
	}
}
