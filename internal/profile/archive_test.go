// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package profile

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// buildZipStored is buildZip with method Store (no deflate). The zip-bomb
// tests move tens of MiB; skipping compression keeps them fast under -race.
func buildZipStored(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

const profileJSONAES = `{
  "haId": "0102030405",
  "deviceDescriptionFileName": "0102030405_DeviceDescription.xml",
  "featureMappingFileName": "0102030405_FeatureMapping.xml",
  "connectionType": "AES",
  "key": "c2VjcmV0a2V5",
  "iv": "aXZpdml2aXY",
  "brand": "BOSCH",
  "type": "Dishwasher",
  "vib": "SMV6ZCX01G",
  "model": "T-800"
}`

func TestParseArchiveBytes(t *testing.T) {
	zipData := buildZip(t, map[string]string{
		"0102030405.json":                  profileJSONAES,
		"0102030405_DeviceDescription.xml": toasterDescription,
		"0102030405_FeatureMapping.xml":    toasterMapping,
	})
	profiles, err := ParseArchiveBytes(zipData, nil)
	if err != nil {
		t.Fatalf("ParseArchiveBytes: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile, got %d", len(profiles))
	}
	p := profiles[0]
	if p.HaID != "0102030405" || p.ConnectionType != ConnectionAES {
		t.Errorf("profile header = %+v", p)
	}
	if p.PSK64 != "c2VjcmV0a2V5" || p.IV64 != "aXZpdml2aXY" {
		t.Error("keys not mapped")
	}
	if p.DefaultHost() != "0102030405" {
		t.Errorf("AES default host = %q", p.DefaultHost())
	}
	if _, ok := p.Description.ByName("Muster.Toaster.Setting.LiftHeight"); !ok {
		t.Error("description not parsed from archive")
	}
	// The cached description carries the haId to the daemon, which uses it
	// as the device segment of every topic.
	if p.Description.HaID != "0102030405" {
		t.Errorf("Description.HaID = %q, want the index's haId", p.Description.HaID)
	}
	if p.Description.Vib != "SMV6ZCX01G" {
		t.Errorf("Description.Vib = %q, want the index's model code", p.Description.Vib)
	}
}

func TestDefaultHostTLS(t *testing.T) {
	p := &DeviceProfile{HaID: "0102030405", ConnectionType: ConnectionTLS, Brand: "BOSCH", Type: "Dishwasher"}
	if got := p.DefaultHost(); got != "BOSCH-Dishwasher-0102030405" {
		t.Errorf("TLS default host = %q", got)
	}
}

func TestParseArchiveMissingXML(t *testing.T) {
	zipData := buildZip(t, map[string]string{"0102030405.json": profileJSONAES})
	_, err := ParseArchiveBytes(zipData, nil)
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("expected ErrInvalidProfile, got %v", err)
	}
}

func TestParseArchiveNoJSON(t *testing.T) {
	zipData := buildZip(t, map[string]string{"readme.txt": "hi"})
	_, err := ParseArchiveBytes(zipData, nil)
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("expected ErrInvalidProfile, got %v", err)
	}
}

func TestParseArchiveNotAZip(t *testing.T) {
	_, err := ParseArchiveBytes([]byte("not a zip"), nil)
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("expected ErrInvalidProfile, got %v", err)
	}
}

// indexJSON builds a minimal device index referencing the shared XML fixtures.
func indexJSON(haID string) string {
	return fmt.Sprintf(`{"haId":%q,"deviceDescriptionFileName":"dd.xml",`+
		`"featureMappingFileName":"fm.xml","connectionType":"AES","key":"a2V5","iv":"aXY"}`, haID)
}

func TestParseArchiveRejectsUnsafeHaID(t *testing.T) {
	cases := []struct {
		name string
		haID string
	}{
		{"parent traversal", "../../../pwn"},
		{"dot", "."},
		{"dotdot", ".."},
		{"forward slash", "a/b"},
		{"backslash", `a\b`},
		{"absolute", "/etc/pwn"},
		{"empty", ""},
		{"space", "ha id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zipData := buildZip(t, map[string]string{
				"bad.json": indexJSON(tc.haID),
				"dd.xml":   toasterDescription,
				"fm.xml":   toasterMapping,
			})
			// The unsafe profile is skipped (lenient loading); with nothing
			// left, the archive as a whole is invalid.
			_, err := ParseArchiveBytes(zipData, slog.New(slog.DiscardHandler))
			if !errors.Is(err, ErrInvalidProfile) {
				t.Errorf("haId %q: expected ErrInvalidProfile, got %v", tc.haID, err)
			}
		})
	}
}

func TestParseArchiveSkipsUnsafeHaIDKeepsValid(t *testing.T) {
	zipData := buildZip(t, map[string]string{
		"bad.json":  indexJSON("../evil"),
		"good.json": indexJSON("GOODDEVICE-01"),
		"dd.xml":    toasterDescription,
		"fm.xml":    toasterMapping,
	})
	profiles, err := ParseArchiveBytes(zipData, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("ParseArchiveBytes: %v", err)
	}
	if len(profiles) != 1 || profiles[0].HaID != "GOODDEVICE-01" {
		t.Fatalf("expected only the valid profile, got %+v", profiles)
	}
}

func TestParseArchiveZipBombEntry(t *testing.T) {
	zipData := buildZipStored(t, map[string]string{
		"0102030405.json":                  profileJSONAES,
		"0102030405_DeviceDescription.xml": toasterDescription,
		"0102030405_FeatureMapping.xml":    toasterMapping,
		"huge.bin":                         strings.Repeat("\x00", maxEntrySize+1),
	})
	_, err := ParseArchiveBytes(zipData, slog.New(slog.DiscardHandler))
	if !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("expected ErrInvalidProfile for oversized entry, got %v", err)
	}
	if !strings.Contains(err.Error(), "huge.bin") {
		t.Errorf("error should name the offending entry: %v", err)
	}
}

func TestParseArchiveZipBombTotal(t *testing.T) {
	// Five entries at exactly the per-entry limit pass individually but blow
	// the whole-archive cap (5 * 16 MiB > 64 MiB).
	files := map[string]string{}
	chunk := strings.Repeat("\x00", maxEntrySize)
	for i := range 5 {
		files[fmt.Sprintf("part%d.bin", i)] = chunk
	}
	_, err := ParseArchiveBytes(buildZipStored(t, files), slog.New(slog.DiscardHandler))
	if !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("expected ErrInvalidProfile for oversized archive, got %v", err)
	}
	if !strings.Contains(err.Error(), "archive declares") {
		t.Errorf("expected the total-size guard to trip: %v", err)
	}
}

func TestLoadDevices(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devices.yaml")
	content := `devices:
  - name: dishwasher
    host: 192.168.1.50
    connection_type: aes
    psk64: abc
    iv64: def
    description: ./d.json
  - name: hob
    connection_type: TLS
    psk64: xyz
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	devs, err := LoadDevices(path)
	if err != nil {
		t.Fatalf("LoadDevices: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("expected 2 devices, got %d", len(devs))
	}
	if devs[0].ConnectionType != ConnectionAES {
		t.Errorf("connection type not upper-cased: %q", devs[0].ConnectionType)
	}
}

func TestLoadDevicesValidation(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"no name":   "devices:\n  - connection_type: AES\n    psk64: a\n    iv64: b\n",
		"bad type":  "devices:\n  - name: x\n    connection_type: FOO\n    psk64: a\n",
		"no psk":    "devices:\n  - name: x\n    connection_type: AES\n",
		"aes no iv": "devices:\n  - name: x\n    connection_type: AES\n    psk64: a\n",
		"duplicate": "devices:\n  - name: x\n    connection_type: TLS\n    psk64: a\n  - name: x\n    connection_type: TLS\n    psk64: b\n",
		"bad haid":  "devices:\n  - name: x\n    haid: ../x\n    connection_type: TLS\n    psk64: a\n",
		"empty":     "devices: []\n",
	}
	for label, content := range cases {
		path := filepath.Join(dir, "d.yaml")
		_ = os.WriteFile(path, []byte(content), 0o600)
		devices, err := LoadDevices(path)
		if clash := label == "duplicate" || label == "empty"; clash != (err != nil) {
			t.Errorf("%s: LoadDevices = %v", label, err)
		} else if !clash && devices[0].Validate() == nil {
			t.Errorf("%s: expected validation error", label)
		}
	}
}

// TestResolveHaID pins where the topic's device segment comes from: the
// explicit `haid`, then the cached description, then the description's
// file name — which hc-util parse has always written as <haId>.json, and
// which is all an installation from before 0.15.0 has — and nothing else.
// A device with none is refused with what to do about it, rather than
// published under a segment that would move again once the haId is known.
func TestResolveHaID(t *testing.T) {
	desc := &Description{HaID: "FROM-PROFILE"}
	old := &Description{} // a cache written before 0.15.0
	cases := []struct {
		name   string
		dc     DeviceConfig
		desc   *Description
		want   string
		source HaIDSource
		err    error
	}{
		{"explicit wins", DeviceConfig{Name: "dw", HaID: "EXPLICIT", Description: "p/FILE.json"}, desc, "EXPLICIT", HaIDFromConfig, nil},
		{"from the description", DeviceConfig{Name: "dw", Description: "p/FILE.json"}, desc, "FROM-PROFILE", HaIDFromDescription, nil},
		{"an existing install: the file hc-util named", DeviceConfig{Name: "dw", Description: "./profiles/0102030405.json"}, old, "0102030405", HaIDFromFileName, nil},
		{"a renamed file still yields a segment", DeviceConfig{Name: "dw", Description: "/data/dishwasher.json"}, old, "dishwasher", HaIDFromFileName, nil},
		{"a file name that is no haId", DeviceConfig{Name: "dw", Description: "/data/Geschirrspüler.json"}, old, "", 0, ErrNoHaID},
		{"no description path", DeviceConfig{Name: "dw"}, old, "", 0, ErrNoHaID},
		{"no description at all", DeviceConfig{Name: "dw"}, nil, "", 0, ErrNoHaID},
	}
	for _, c := range cases {
		got, source, err := ResolveHaID(c.dc, c.desc)
		if got != c.want || source != c.source || !errors.Is(err, c.err) {
			t.Errorf("%s: ResolveHaID = (%q, %v, %v), want (%q, %v, %v)", c.name, got, source, err, c.want, c.source, c.err)
		}
	}
	if _, _, err := ResolveHaID(DeviceConfig{Name: "dw"}, &Description{HaID: "../x"}); err == nil {
		t.Error("an unsafe haId from the description was accepted")
	}
	_, _, err := ResolveHaID(DeviceConfig{Name: "Geschirrspüler"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Geschirrspüler") || !strings.Contains(err.Error(), "haid") {
		t.Errorf("the refusal does not name the device and the key: %v", err)
	}
}

func TestDescriptionJSONRoundTrip(t *testing.T) {
	d := mustParse(t)
	d.HaID, d.Vib = "0102030405", "SMV6ZCX01G"
	dir := t.TempDir()
	path := filepath.Join(dir, "desc.json")
	if err := SaveDescriptionJSON(path, d); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := LoadDescriptionJSON(path, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Index must be rebuilt so lookups work after load.
	e, ok := loaded.ByName("Muster.Toaster.Setting.LiftHeight")
	if !ok || e.UID != 0x0312 {
		t.Errorf("round-trip lost entry Muster.Toaster.Setting.LiftHeight")
	}
	if len(loaded.Entries) != len(d.Entries) {
		t.Errorf("entry count changed: %d -> %d", len(d.Entries), len(loaded.Entries))
	}
	if loaded.Vib != d.Vib {
		t.Errorf("Vib = %q after the round trip, want %q", loaded.Vib, d.Vib)
	}
	if loaded.HaID != d.HaID {
		t.Errorf("round-trip lost the haId: %q -> %q", d.HaID, loaded.HaID)
	}
}

func TestRedact(t *testing.T) {
	if !IsSecretKey("psk") || !IsSecretKey("iv") || IsSecretKey("haId") {
		t.Error("secret key classification wrong")
	}
	if Redact("") != "" {
		t.Error("empty redaction")
	}
	if Redact("ab") != "****" {
		t.Error("short redaction")
	}
	if got := Redact("supersecret"); got == "supersecret" {
		t.Errorf("value not redacted: %q", got)
	}
}

// TestValidateDeviceName is about names. The device name is the
// operator's and is slugified into the identifiers of discovery; the rules are
// at validateDeviceName.
func TestValidateDeviceName(t *testing.T) {
	t.Parallel()
	accept := []string{
		"Dishwasher",
		"Geschirrspüler",           // the default-language case
		"Waschmaschine / Trockner", // no: contains "/" — see reject
		"Küche 2",
		"café",
		"A",
	}
	// "Waschmaschine / Trockner" is in fact rejected; keep the accepted
	// list honest.
	accept = accept[:2]
	accept = append(accept, "Küche 2", "café", "A", "Backofen-EG")
	for _, n := range accept {
		if err := validateDeviceName(n); err != nil {
			t.Errorf("validateDeviceName(%q) = %v, want nil", n, err)
		}
	}

	reject := map[string]string{
		"a+b":      "plus is a single-level wildcard in the subscription filter",
		"#":        "hash would subscribe the daemon to every topic on the broker",
		"+":        "plus would swallow every sibling appliance's command tree",
		"a\x00b":   "control character, a protocol violation (MQTT 5.0 §1.5.4)",
		"a\nb":     "control character",
		"ÜÄÖ":      "no ASCII alphanumeric: node id and device identifier would both be empty",
		"---":      "no ASCII alphanumeric",
		"\xff\xfe": "not valid UTF-8",
	}
	for n, why := range reject {
		if err := validateDeviceName(n); err == nil {
			t.Errorf("validateDeviceName(%q) = nil, want an error (%s)", n, why)
		}
	}
}

// TestLoadDevicesRejectsAWildcardName proves the check is reached for an entry
// as the loader returns it, not only unit-testable in isolation.
func TestLoadDevicesRejectsAWildcardName(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "devices.yaml")
	content := "devices:\n  - name: \"a+b\"\n    connection_type: TLS\n    psk64: a\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	devices, err := LoadDevices(path)
	if err != nil {
		t.Fatal(err)
	}
	if devices[0].Validate() == nil {
		t.Fatal("Validate accepted a device name containing the MQTT wildcard \"+\"")
	}
}
