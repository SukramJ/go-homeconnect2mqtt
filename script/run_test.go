// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

// Package script_test runs the add-on's entrypoint with a faked bashio.
package script_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakes stands in for bashio and hc-util: two appliances entered by haId
// alone; hc-util takes the inventory from the newest ZIP and fails on one that
// is called broken.zip.
const fakes = `
bashio::log.info() { :; }
bashio::log.warning() { :; }
bashio::config() {
  case "$1" in
    mqtt_server) echo tcp://127.0.0.1:1 ;;
    'devices|keys') printf '0\n1\n' ;;
    'devices[0].name') echo Ofen ;;
    'devices[0].haid') echo HAID-1 ;;
    'devices[1].name') echo Herd ;;
    'devices[1].haid') echo HAID-2 ;;
    *) echo null ;;
  esac
}
bashio::config.has_value() { [ "$1" = mqtt_server ]; }
bashio::config.true() { false; }
hc-util() {
  local entries="" z h
  umask 077 # the real one writes the keys with mode 0600
  for z in "$2"/*.zip; do
    h="$(basename "$z" .zip)"
    if [ "$h" = broken ]; then printf '[{"haId":' > "$6"; return 1; fi
    entries="${entries:+$entries,}{\"haId\":\"$h\",\"connectionType\":\"AES\",\"psk64\":\"$(cat "$z")\",\"iv64\":\"iv-$h\"}"
  done
  echo "[$entries]" > "$6"
}
`

// The keys of an appliance survive a start without its ZIP: the ZIP was
// removed from /share, a backup was restored without /share, or it cannot be
// read. A new ZIP replaces the key of its own appliance only.
// Bite: delete the inventory before the parse.
func TestKeysSurviveAStartWithoutTheZIP(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	src, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	share := filepath.Join(dir, "share", "homeconnect")
	for _, d := range []string{share, filepath.Join(dir, "data")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	text := strings.NewReplacer(`"/share/`, `"`+dir+`/share/`, `"/data`, `"`+dir+`/data`, "> /data/", "> "+dir+"/data/",
		"exec /usr/bin/homeconnect2mqtt", "exec true").Replace(string(src))
	script := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(script, []byte(fakes+text), 0o600); err != nil {
		t.Fatal(err)
	}
	zip := func(name, key string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(share, name+".zip"), []byte(key), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	unzip := func(name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(share, name+".zip")); err != nil {
			t.Fatal(err)
		}
	}
	start := func(step string, want ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), bash, script).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
		devices, err := os.ReadFile(filepath.Join(dir, "data", "devices.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range want {
			if !strings.Contains(string(devices), `psk64: "`+key+`"`) {
				t.Errorf("%s: no key %s in\n%s", step, key, devices)
			}
		}
		info, err := os.Stat(filepath.Join(dir, "data", "profiles", "inventory.json"))
		if err != nil {
			t.Errorf("%s: %v", step, err)
		} else if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: the keys have mode %v", step, info.Mode().Perm())
		}
	}

	zip("HAID-1", "key-1")
	zip("HAID-2", "key-2")
	start("first start", "key-1", "key-2")
	unzip("HAID-1")
	start("one ZIP removed", "key-1", "key-2")
	unzip("HAID-2")
	start("no ZIP left", "key-1", "key-2")
	zip("HAID-2", "key-2-new")
	start("a new ZIP", "key-1", "key-2-new")
	zip("broken", "")
	start("a ZIP that cannot be read", "key-1", "key-2-new")
}
