// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package profile

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A cached description is replaced, never rewritten in place: the add-on saves
// every description again at each start, and a full disk or a power cut in the
// middle would leave a cut one. Bite: os.WriteFile.
func TestDescriptionsAndKeysAreReplacedAsAWhole(t *testing.T) {
	save := map[string]func(path, text string) error{
		"description": func(path, text string) error { return SaveDescriptionJSON(path, &Description{Vib: text}) },
		"inventory": func(path, text string) error {
			return WriteInventory(path, []*DeviceProfile{{HaID: "H", PSK64: text}})
		},
	}
	for name, write := range save {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path, other := filepath.Join(dir, "file.json"), filepath.Join(dir, "other")
			if err := write(path, "first"); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(path, other); err != nil {
				t.Skip("no hard links:", err)
			}
			if err := write(path, "second"); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(other); !strings.Contains(string(b), "first") {
				t.Errorf("the former file was written over: %s", b)
			}
			if b, _ := os.ReadFile(path); !strings.Contains(string(b), "second") {
				t.Errorf("the file holds %s", b)
			}
			// The same content needs no disk.
			if os.Geteuid() == 0 {
				return
			}
			if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a directory nothing can be created in
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // so that it can be removed
			if err := write(path, "second"); err != nil {
				t.Errorf("unchanged content was written again: %v", err)
			}
			if err := write(path, "third"); err == nil {
				t.Error("no error although nothing can be written")
			}
			if b, _ := os.ReadFile(path); !strings.Contains(string(b), "second") {
				t.Errorf("a failed write left %s", b)
			}
		})
	}
}

// A newer export put beside the former one holds the same appliance twice: the
// ZIP written last counts, whatever the names are, and the other one is named
// in the log. Bite: append every profile.
func TestOneProfilePerAppliance(t *testing.T) {
	dir := t.TempDir()
	add := func(name, key string, at time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		data := buildZip(t, map[string]string{
			"0606060606.json":                  strings.Replace(profileJSONTLS, "dGxzc2VjcmV0", key, 1),
			"0606060606_DeviceDescription.xml": toasterDescription,
			"0606060606_FeatureMapping.xml":    toasterMapping,
		})
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	add("a.zip", "bmV3", now)
	add("b.zip", "b2xk", now.Add(-time.Hour))
	var log bytes.Buffer
	profs, err := ParseArchiveDir(dir, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if len(profs) != 1 || profs[0].PSK64 != "bmV3" {
		t.Errorf("%d profiles, want the one of a.zip", len(profs))
	}
	if !strings.Contains(log.String(), "b.zip") {
		t.Errorf("the log does not name the ZIP passed over: %s", log.String())
	}
}
