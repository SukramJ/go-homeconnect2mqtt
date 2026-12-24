// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

func TestHoodVentingLevelStartsProgramWithOptions(t *testing.T) {
	// Bosch DWK87FN60/03 exposes a fourth fan stage but only Off for IntensiveLevel.
	const ventingUID, intensiveUID, programUID, powerUID = 0xD80C, 0xD809, 0xD80B, 0x021B
	desc := &profile.Description{
		Info: profile.DeviceInfo{Type: "Hood"},
		Entries: []*profile.Entry{
			{
				UID: ventingUID, Name: "Cooking.Common.Option.Hood.VentingLevel", Kind: profile.KindOption,
				Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
				Enumeration: map[int]string{0: "FanOff", 1: "FanStage01", 2: "FanStage02", 3: "FanStage03", 4: "FanStage04"},
			},
			{
				UID: intensiveUID, Name: "Cooking.Common.Option.Hood.IntensiveLevel", Kind: profile.KindOption,
				Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
				Enumeration: map[int]string{0: "IntensiveStageOff"},
			},
			{UID: programUID, Name: "Cooking.Common.Program.Hood.Venting", Kind: profile.KindProgram},
			{
				UID: powerUID, Name: "BSH.Common.Setting.PowerState", Kind: profile.KindSetting,
				Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
				Enumeration: map[int]string{1: "Off", 2: "On"},
			},
		},
	}
	session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
	appliance := NewAppliance(session, desc, nil)
	for i, command := range []string{"FanStage01", "FanStage02", "FanStage03", "FanStage04"} {
		if err := appliance.WriteValue(context.Background(), ventingUID, command); err != nil {
			t.Fatalf("stage %d: %v", i+1, err)
		}
		if len(session.written) != 0 || len(session.raw) != i+1 {
			t.Fatalf("stage %d: expected only a program start, got option writes %+v", i+1, session.written)
		}
		msg := session.raw[i]
		want := []map[string]any{{"program": programUID, "options": []map[string]any{
			{"uid": ventingUID, "value": i + 1}, {"uid": intensiveUID, "value": 0},
		}}}
		if msg.Resource != "/ro/activeProgram" || msg.Action != ActionPost || !reflect.DeepEqual(msg.Data, want) {
			t.Errorf("stage %d: unexpected program request %+v", i+1, msg)
		}
	}
	if err := appliance.WriteValue(context.Background(), ventingUID, 5); err == nil || len(session.raw) != 4 || len(session.written) != 0 {
		t.Fatal("a stage absent from the hood profile must fail before sending")
	}
	if err := appliance.WriteValue(context.Background(), powerUID, "Off"); err != nil {
		t.Fatal(err)
	}
	if len(session.written) != 1 || session.written[0][0]["uid"] != powerUID || len(session.raw) != 4 {
		t.Fatalf("power off must still write PowerState, got %+v", session.written)
	}
}

func TestHoodVentingUsesProfileStages(t *testing.T) {
	for _, count := range []int{3, 5, 6} {
		t.Run(fmt.Sprintf("%d stages", count), func(t *testing.T) {
			levels := map[int]string{0: "FanOff"}
			for i := 1; i <= count; i++ {
				levels[i] = fmt.Sprintf("FanStage%02d", i)
			}
			desc := &profile.Description{
				Info: profile.DeviceInfo{Type: "Hood"},
				Entries: []*profile.Entry{
					{
						UID: 11, Name: "Cooking.Common.Option.Hood.VentingLevel", Kind: profile.KindOption,
						Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger, Enumeration: levels,
					},
					{UID: 12, Name: "Cooking.Common.Program.Hood.Venting", Kind: profile.KindProgram},
					{
						UID: 13, Name: "Cooking.Common.Option.Hood.IntensiveLevel", Kind: profile.KindOption,
						Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
						Enumeration: map[int]string{1: "IntensiveStageOff", 2: "IntensiveStage01"},
					},
				},
			}
			session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
			app := NewAppliance(session, desc, nil)
			if err := app.WriteValue(t.Context(), 11, levels[count]); err != nil {
				t.Fatal(err)
			}
			want := []map[string]any{{"program": 12, "options": []map[string]any{{"uid": 11, "value": count}}}}
			if len(session.raw) != 1 || !reflect.DeepEqual(session.raw[0].Data, want) {
				t.Fatalf("expected stage %d without an invalid intensive reset, got %+v", count, session.raw)
			}
			if err := app.WriteValue(t.Context(), 11, count+1); err == nil || len(session.raw) != 1 || len(session.written) != 0 {
				t.Fatal("out-of-profile stage must fail before sending")
			}
		})
	}
}

func TestHoodVentingWithoutStageListKeepsValueWrite(t *testing.T) {
	desc := &profile.Description{
		Info: profile.DeviceInfo{Type: "Hood"},
		Entries: []*profile.Entry{
			{
				UID: 11, Name: "Cooking.Common.Option.Hood.VentingLevel", Kind: profile.KindOption,
				Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
			},
			{UID: 12, Name: "Cooking.Common.Program.Hood.Venting", Kind: profile.KindProgram},
		},
	}
	session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
	app := NewAppliance(session, desc, nil)
	if err := app.WriteValue(t.Context(), 11, 5); err != nil {
		t.Fatal(err)
	}
	if len(session.raw) != 0 || len(session.written) != 1 || session.written[0][0]["value"] != 5 {
		t.Fatal("expected a direct value write")
	}
}

// hoodRefusalDescription is a minimal hood with a VentingLevel enumeration,
// an IntensiveLevel with an off value and the Venting program.
func hoodRefusalDescription() *profile.Description {
	return &profile.Description{
		Info: profile.DeviceInfo{Type: "Hood"},
		Entries: []*profile.Entry{
			{
				UID: 11, Name: "Cooking.Common.Option.Hood.VentingLevel", Kind: profile.KindOption,
				Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
				Enumeration: map[int]string{0: "FanOff", 1: "FanStage01", 2: "FanStage02"},
			},
			{
				UID: 13, Name: "Cooking.Common.Option.Hood.IntensiveLevel", Kind: profile.KindOption,
				Available: true, Access: "readwrite", ProtocolType: profile.ProtocolInteger,
				Enumeration: map[int]string{0: "IntensiveStageOff", 1: "IntensiveStage01"},
			},
			{UID: 12, Name: "Cooking.Common.Program.Hood.Venting", Kind: profile.KindProgram},
		},
	}
}

func TestHoodVentingProgramRefusalIsReported(t *testing.T) {
	code := 400
	tests := []struct {
		name    string
		resp    *Message
		sendErr error
	}{
		{name: "code in response", resp: &Message{Action: ActionResponse, Resource: "/ro/activeProgram", Code: &code}},
		{name: "session error", sendErr: errors.New("boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			session := &fakeSession{writeResp: tc.resp, writeErr: tc.sendErr}
			app := NewAppliance(session, hoodRefusalDescription(), nil)
			err := app.WriteValue(t.Context(), 11, "FanStage02")
			if err == nil {
				t.Fatal("refused program start must return an error")
			}
			if tc.resp != nil {
				var ce *CodeResponseError
				if !errors.As(err, &ce) || ce.Code != code {
					t.Fatalf("want CodeResponseError %d, got %v", code, err)
				}
			}
			if len(session.written) != 0 {
				t.Fatalf("refusal must not fall back to a value write, got %+v", session.written)
			}
			for _, name := range []string{"Cooking.Common.Option.Hood.VentingLevel", "Cooking.Common.Option.Hood.IntensiveLevel"} {
				e, _ := app.EntityByName(name)
				if e.valueShadow != nil {
					t.Errorf("%s: shadow set despite refusal: %v", name, e.valueShadow)
				}
			}
		})
	}
}

func TestHoodVentingProgramSetsShadowValues(t *testing.T) {
	session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
	app := NewAppliance(session, hoodRefusalDescription(), nil)
	if err := app.WriteValue(t.Context(), 11, "FanStage02"); err != nil {
		t.Fatal(err)
	}
	venting, _ := app.EntityByName("Cooking.Common.Option.Hood.VentingLevel")
	intensive, _ := app.EntityByName("Cooking.Common.Option.Hood.IntensiveLevel")
	if venting.valueShadow != 2 || intensive.valueShadow != 0 {
		t.Fatalf("shadow venting=%v intensive=%v, want 2 and 0", venting.valueShadow, intensive.valueShadow)
	}
}

func TestHoodVentingFanOffDeletesActiveProgram(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*profile.Description)
		value  any
		key    int
	}{
		{name: "FanOff by name", value: "FanOff", key: 0},
		{name: "FanOff by key", value: 0, key: 0},
		{name: "FanOff at a key other than 0", mutate: func(d *profile.Description) {
			d.Entries[0].Enumeration = map[int]string{1: "FanStage01", 9: "FanOff"}
		}, value: "FanOff", key: 9},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			desc := hoodRefusalDescription()
			if tc.mutate != nil {
				tc.mutate(desc)
			}
			session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
			app := NewAppliance(session, desc, nil)
			if err := app.WriteValue(t.Context(), 11, tc.value); err != nil {
				t.Fatal(err)
			}
			if len(session.written) != 0 || len(session.raw) != 1 {
				t.Fatalf("FanOff must send only a DELETE, got raw=%+v written=%+v", session.raw, session.written)
			}
			if msg := session.raw[0]; msg.Resource != "/ro/activeProgram" || msg.Action != ActionDelete {
				t.Fatalf("want DELETE /ro/activeProgram, got %+v", msg)
			}
			venting, _ := app.EntityByName("Cooking.Common.Option.Hood.VentingLevel")
			intensive, _ := app.EntityByName("Cooking.Common.Option.Hood.IntensiveLevel")
			if venting.valueShadow != tc.key || intensive.valueShadow != nil {
				t.Fatalf("shadow venting=%v intensive=%v, want %d and none", venting.valueShadow, intensive.valueShadow, tc.key)
			}
		})
	}
}

func TestHoodVentingFanOffRefusalIsReported(t *testing.T) {
	code := 500
	tests := []struct {
		name    string
		resp    *Message
		sendErr error
	}{
		{name: "code in response", resp: &Message{Action: ActionResponse, Resource: "/ro/activeProgram", Code: &code}},
		{name: "session error", sendErr: errors.New("boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			session := &fakeSession{writeResp: tc.resp, writeErr: tc.sendErr}
			app := NewAppliance(session, hoodRefusalDescription(), nil)
			if err := app.WriteValue(t.Context(), 11, "FanOff"); err == nil {
				t.Fatal("refused DELETE must return an error")
			}
			if len(session.written) != 0 {
				t.Fatalf("refusal must not fall back to a value write, got %+v", session.written)
			}
			venting, _ := app.EntityByName("Cooking.Common.Option.Hood.VentingLevel")
			if venting.valueShadow != nil {
				t.Fatalf("shadow set despite refusal: %v", venting.valueShadow)
			}
		})
	}
}

func TestHoodVentingFallsBackToValueWrite(t *testing.T) {
	withoutProgram := func(d *profile.Description) {
		d.Entries = d.Entries[:2]
	}
	tests := []struct {
		name   string
		mutate func(*profile.Description)
		value  any
	}{
		{name: "no Venting program", mutate: withoutProgram, value: "FanStage02"},
		{name: "FanOff without Venting program", mutate: withoutProgram, value: "FanOff"},
		{name: "FanOff on a non-hood", mutate: func(d *profile.Description) { d.Info.Type = "Oven" }, value: "FanOff"},
		{name: "appliance is not a hood", mutate: func(d *profile.Description) { d.Info.Type = "Oven" }, value: "FanStage02"},
		{name: "stage 0 not in the enumeration", mutate: func(d *profile.Description) {
			delete(d.Entries[0].Enumeration, 0)
		}, value: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			desc := hoodRefusalDescription()
			tc.mutate(desc)
			session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
			app := NewAppliance(session, desc, nil)
			if err := app.WriteValue(t.Context(), 11, tc.value); err != nil {
				t.Fatal(err)
			}
			if len(session.raw) != 0 || len(session.written) != 1 {
				t.Fatalf("want one value write, got raw=%+v written=%+v", session.raw, session.written)
			}
		})
	}
}

func TestHoodVentingSkipsReadOnlyIntensiveReset(t *testing.T) {
	desc := hoodRefusalDescription()
	desc.Entries[1].Access = "read"
	session := &fakeSession{writeResp: &Message{Action: ActionResponse}}
	app := NewAppliance(session, desc, nil)
	if err := app.WriteValue(t.Context(), 11, "FanStage01"); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{"program": 12, "options": []map[string]any{{"uid": 11, "value": 1}}}}
	if len(session.raw) != 1 || !reflect.DeepEqual(session.raw[0].Data, want) {
		t.Fatalf("a read-only IntensiveLevel must not be reset, got %+v", session.raw)
	}
}
