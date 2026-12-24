// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package profile

import (
	"maps"
	"slices"
	"testing"
)

// toasterDescription and toasterMapping are the profile of an appliance that
// does not exist, made for these tests: every kind of element once, a list in
// a list, an enumeration and a subset of it. docs/07-reference-sources.md
// prints both.
const toasterDescription = `<?xml version="1.0" encoding="UTF-8"?>
<device>
  <description>
    <brand>Muster</brand><type>Toaster</type><model>T-800</model>
    <revision>3</revision><version>7</version>
  </description>
  <enumerationTypeList>
    <enumerationType enid="0A01">
      <enumeration value="0"/><enumeration value="1"/>
      <enumeration value="5"/><enumeration value="9"/>
    </enumerationType>
    <enumerationType enid="0A02" subsetOf="0A01">
      <enumeration value="5"/><enumeration value="9"/>
    </enumerationType>
  </enumerationTypeList>
  <programGroup uid="0100">
    <program uid="0110" available="true" execution="startOnly">
      <option refUID="0210" access="read" available="true" default="false" liveUpdate="true"/>
      <option refUID="0211" access="readWrite" available="true" default="true" liveUpdate="false"/>
    </program>
  </programGroup>
  <optionList uid="0200" access="readWrite">
    <option uid="0210" refCID="10" refDID="82" access="read" available="true"/>
    <option uid="0211" refCID="11" refDID="A0" access="readWrite" available="true" min="5" max="95" stepSize="5" default="50"/>
  </optionList>
  <settingList uid="0300" access="readWrite">
    <settingList uid="0310" access="readWrite">
      <setting uid="0311" refCID="01" refDID="00" access="readWrite" available="false" initValue="true"/>
    </settingList>
    <setting uid="0312" refCID="03" refDID="80" enumerationType="0A02" access="readWrite" available="true"/>
  </settingList>
  <statusList uid="0400" access="read">
    <status uid="0410" refCID="03" refDID="80" enumerationType="0A01" access="read" available="true"/>
    <statusList uid="0420" access="read">
      <status uid="0421" refCID="07" refDID="A5" access="read" available="true"/>
    </statusList>
  </statusList>
  <commandList uid="0500" access="writeOnly">
    <command uid="0510" refCID="01" refDID="00" access="writeOnly" available="true"/>
  </commandList>
  <eventList uid="0600">
    <event uid="0610" refCID="03" refDID="80" enumerationType="0A03" level="warning" handling="decision"/>
  </eventList>
  <selectedProgram uid="0700" access="readWrite" fullOptionSet="true"/>
  <activeProgram uid="0701" access="read" validate="false"/>
  <protectionPort uid="0702" access="read" available="false"/>
</device>`

const toasterMapping = `<?xml version="1.0" encoding="UTF-8"?>
<featureMappingFile>
  <featureDescription>
    <feature refUID="0110">Muster.Toaster.Program.Bagel</feature>
    <feature refUID="0210">Muster.Toaster.Option.TimeLeft</feature>
    <feature refUID="0211">Muster.Toaster.Option.Browning</feature>
    <feature refUID="0311">Muster.Toaster.Setting.CrumbTrayLight</feature>
    <feature refUID="0312">Muster.Toaster.Setting.LiftHeight</feature>
    <feature refUID="0410">Muster.Toaster.Status.Lift</feature>
    <feature refUID="0421">Muster.Toaster.Status.SlotTemperature</feature>
    <feature refUID="0510">Muster.Toaster.Command.Eject</feature>
    <feature refUID="0610">Muster.Toaster.Event.CrumbTrayFull</feature>
    <feature refUID="0700">Muster.Toaster.Root.Chosen</feature>
    <feature refUID="0701">Muster.Toaster.Root.Running</feature>
    <feature refUID="0702">Muster.Toaster.Root.Port</feature>
  </featureDescription>
  <enumDescriptionList>
    <enumDescription refENID="0A01" enumKey="Lift">
      <enumMember refValue="0">Down</enumMember>
      <enumMember refValue="1">Jammed</enumMember>
      <enumMember refValue="5">Up</enumMember>
      <enumMember refValue="9">Raised</enumMember>
    </enumDescription>
    <enumDescription refENID="0A03" enumKey="TrayState">
      <enumMember refValue="0">Fine</enumMember>
      <enumMember refValue="3">Full</enumMember>
    </enumDescription>
  </enumDescriptionList>
  <errorDescription>
    <error refEID="0E07">Muster.Toaster.Error.SlotBlocked</error>
  </errorDescription>
</featureMappingFile>`

func mustParse(t *testing.T) *Description {
	t.Helper()
	d, err := ParseDescription([]byte(toasterDescription), []byte(toasterMapping), nil)
	if err != nil {
		t.Fatalf("ParseDescription: %v", err)
	}
	return d
}

func mustEntry(t *testing.T, d *Description, name string) *Entry {
	t.Helper()
	e, ok := d.ByName(name)
	if !ok {
		t.Fatalf("%s not parsed", name)
	}
	return e
}

func TestParseDeviceInfo(t *testing.T) {
	want := DeviceInfo{Type: "Toaster", Brand: "Muster", Model: "T-800", Version: 7, Revision: 3}
	if d := mustParse(t); d.Info != want {
		t.Errorf("info = %+v, want %+v", d.Info, want)
	}
}

// Every element is parsed, in whatever depth of lists, with the kind of its
// element and the name of the mapping.
func TestParseEveryKind(t *testing.T) {
	want := map[int]struct {
		kind EntryKind
		leaf string
	}{
		0x0110: {KindProgram, "Program.Bagel"},
		0x0210: {KindOption, "Option.TimeLeft"}, 0x0211: {KindOption, "Option.Browning"},
		0x0311: {KindSetting, "Setting.CrumbTrayLight"}, 0x0312: {KindSetting, "Setting.LiftHeight"},
		0x0410: {KindStatus, "Status.Lift"}, 0x0421: {KindStatus, "Status.SlotTemperature"},
		0x0510: {KindCommand, "Command.Eject"},
		0x0610: {KindEvent, "Event.CrumbTrayFull"},
		0x0700: {KindSelectedProgram, "Root.Chosen"}, 0x0701: {KindActiveProgram, "Root.Running"},
		0x0702: {KindProtectionPort, "Root.Port"},
	}
	d := mustParse(t)
	if len(d.Entries) != len(want) {
		t.Errorf("%d entries, want %d", len(d.Entries), len(want))
	}
	for uid, w := range want {
		e, ok := d.ByUID(uid)
		if !ok {
			t.Errorf("uid 0x%04X not parsed", uid)
			continue
		}
		if e.Kind != w.kind || e.Name != "Muster.Toaster."+w.leaf {
			t.Errorf("uid 0x%04X = %s %q, want %s %q", uid, e.Kind, e.Name, w.kind, w.leaf)
		}
	}
}

func TestParseEnumStatus(t *testing.T) {
	e := mustEntry(t, mustParse(t), "Muster.Toaster.Status.Lift")
	if e.ContentType != "enumeration" || e.ProtocolType != ProtocolInteger {
		t.Errorf("types = %q/%q, want enumeration/Integer", e.ContentType, e.ProtocolType)
	}
	want := map[int]string{0: "Down", 1: "Jammed", 5: "Up", 9: "Raised"}
	if !e.IsEnum() || !maps.Equal(e.Enumeration, want) {
		t.Errorf("enumeration = %v, want %v", e.Enumeration, want)
	}
}

// A subset has the names of the enumeration it is taken from.
func TestParseEnumSubset(t *testing.T) {
	d := mustParse(t)
	want := map[int]string{5: "Up", 9: "Raised"}
	if got := d.Enumerations[0x0A02]; !maps.Equal(got, want) {
		t.Errorf("subset = %v, want %v", got, want)
	}
	if e := mustEntry(t, d, "Muster.Toaster.Setting.LiftHeight"); !maps.Equal(e.Enumeration, want) {
		t.Errorf("enumeration of the setting = %v, want %v", e.Enumeration, want)
	}
}

func TestParseBooleanSetting(t *testing.T) {
	e := mustEntry(t, mustParse(t), "Muster.Toaster.Setting.CrumbTrayLight")
	if e.ProtocolType != ProtocolBoolean || e.ContentType != "boolean" {
		t.Errorf("types = %q/%q", e.ProtocolType, e.ContentType)
	}
	if e.Access != "readwrite" || !e.Writable() || e.Available || e.InitValue != "true" {
		t.Errorf("setting = %+v", e)
	}
}

func TestParseBounds(t *testing.T) {
	d := mustParse(t)
	e := mustEntry(t, d, "Muster.Toaster.Option.Browning")
	if !e.HasMin || e.Min != 5 || !e.HasMax || e.Max != 95 || !e.HasStep || e.StepSize != 5 {
		t.Errorf("min/max/step = %v/%v/%v", e.Min, e.Max, e.StepSize)
	}
	if e := mustEntry(t, d, "Muster.Toaster.Option.TimeLeft"); e.HasMin || e.HasMax || e.HasStep {
		t.Errorf("bounds without attributes: %+v", e)
	}
}

func TestParseEvent(t *testing.T) {
	e := mustEntry(t, mustParse(t), "Muster.Toaster.Event.CrumbTrayFull")
	if e.Level != "warning" || e.Handling != "decision" || e.Enumeration[3] != "Full" {
		t.Errorf("event = %+v", e)
	}
}

func TestParseProgram(t *testing.T) {
	d := mustParse(t)
	e := mustEntry(t, d, "Muster.Toaster.Program.Bagel")
	if e.Execution != "startonly" {
		t.Errorf("execution = %q, want startonly (lowercased)", e.Execution)
	}
	want := []ProgramOption{
		{RefUID: 0x0210, Access: "read", Available: true, LiveUpdate: true},
		{RefUID: 0x0211, Access: "readwrite", Available: true, Default: true},
	}
	if !slices.Equal(e.Options, want) {
		t.Errorf("program options = %+v, want %+v", e.Options, want)
	}
	// The program roots name their programs by the last part of the name.
	if e := mustEntry(t, d, "Muster.Toaster.Root.Running"); e.Enumeration[0x0110] != "Bagel" {
		t.Errorf("active program enumeration = %v", e.Enumeration)
	}
}

// TestParseSkipsBadUID confirms per-entity isolation: an element with a
// non-hex uid is skipped, the rest of the device still parses (FK-3).
func TestParseSkipsBadUID(t *testing.T) {
	broken := `<?xml version="1.0"?><device>
      <description><type>X</type><brand>B</brand><model>M</model><version>1</version></description>
      <statusList uid="0001">
        <status access="read" refCID="01" uid="GARBAGE" />
        <status access="read" refCID="01" uid="1001" />
      </statusList>
    </device>`
	fm := `<featureMappingFile><featureDescription><feature refUID="1001">Muster.Toaster.Status.Lift</feature></featureDescription></featureMappingFile>`
	d, err := ParseDescription([]byte(broken), []byte(fm), nil)
	if err != nil {
		t.Fatalf("ParseDescription should tolerate bad element: %v", err)
	}
	if _, ok := d.ByUID(0x1001); !ok {
		t.Error("valid sibling 0x1001 should still be parsed")
	}
	if len(d.Entries) != 1 {
		t.Errorf("expected 1 entry (garbage skipped), got %d", len(d.Entries))
	}
}

func TestParseUppercaseExecution(t *testing.T) {
	// Some appliances send the value in capitals; the parser lowercases.
	dd := `<?xml version="1.0"?><device>
      <description><type>X</type><brand>B</brand><model>M</model><version>1</version></description>
      <programGroup uid="000B"><program execution="SELECTANDSTART" uid="1015"/></programGroup>
    </device>`
	fm := `<featureMappingFile><featureDescription><feature refUID="1015">Muster.Toaster.Program.Bagel</feature></featureDescription></featureMappingFile>`
	d, _ := ParseDescription([]byte(dd), []byte(fm), nil)
	e, _ := d.ByUID(0x1015)
	if e.Execution != "selectandstart" {
		t.Errorf("execution = %q, want selectandstart", e.Execution)
	}
}

func TestProtocolAndContentTypeTables(t *testing.T) {
	if ProtocolTypeFor(1) != ProtocolBoolean || ProtocolTypeFor(4) != ProtocolFloat {
		t.Error("protocol type table wrong")
	}
	if ProtocolTypeFor(130) != ProtocolObject {
		t.Error("list types (129..194) must be Object")
	}
	if ProtocolTypeFor(9999) != ProtocolString {
		t.Error("unknown refCID must default to String")
	}
	if ContentTypeFor(7) != "temperatureCelsius" || ContentTypeFor(17) != "percent" {
		t.Error("content type table wrong")
	}
}
