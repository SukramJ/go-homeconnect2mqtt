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
bashio::log.error() { echo "error: $1"; }
bashio::log.warning() { echo "warning: $1"; }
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
    entries="${entries:+$entries,}{\"haId\":\"$h\",\"connectionType\":\"AES\",\"psk64\":$(jq -Rs . "$z"),\"iv64\":\"iv-$h\"}"
  done
  echo "[$entries]" > "$6"
}
`

// The keys of an appliance survive a start without its ZIP: the ZIP was
// removed from /share, a backup was restored without /share, or it cannot be
// read. A new ZIP replaces the key of its own appliance only.
// Bite: delete the inventory before the parse.
func TestKeysSurviveAStartWithoutTheZIP(t *testing.T) {
	a := newAddOn(t)
	start := func(step string, want ...string) {
		t.Helper()
		devices := a.start(t, step)
		for _, key := range want {
			if !strings.Contains(devices, `psk64: "`+key+`"`) {
				t.Errorf("%s: no key %s in\n%s", step, key, devices)
			}
		}
		info, err := os.Stat(filepath.Join(a.data, "profiles", "inventory.json"))
		if err != nil {
			t.Errorf("%s: %v", step, err)
		} else if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: the keys have mode %v", step, info.Mode().Perm())
		}
	}

	a.zip(t, "HAID-1", "key-1")
	a.zip(t, "HAID-2", "key-2")
	start("first start", "key-1", "key-2")
	a.unzip(t, "HAID-1")
	start("one ZIP removed", "key-1", "key-2")
	a.unzip(t, "HAID-2")
	start("no ZIP left", "key-1", "key-2")
	a.zip(t, "HAID-2", "key-2-new")
	start("a new ZIP", "key-1", "key-2-new")
	a.zip(t, "broken", "")
	start("a ZIP that cannot be read", "key-1", "key-2-new")
}

// A start that changes nothing writes nothing, and one that cannot write, as on
// a full disk, goes on with the files of the last start.
// Bite: write the files in place.
func TestTheFilesOfTheLastStartStay(t *testing.T) {
	a := newAddOn(t)
	a.zip(t, "HAID-1", "key-1")
	before := a.start(t, "first start")
	info := func(name string) os.FileInfo {
		t.Helper()
		fi, err := os.Stat(filepath.Join(a.data, name))
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	devices, config := info("devices.yaml"), info("config.yaml")
	if devices.Mode().Perm() != 0o600 {
		t.Errorf("devices.yaml holds the keys with mode %v", devices.Mode().Perm())
	}
	a.start(t, "nothing new")
	if !os.SameFile(devices, info("devices.yaml")) || !info("config.yaml").ModTime().Equal(config.ModTime()) {
		t.Error("a start that changes nothing wrote the files again")
	}

	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	if err := os.Chmod(a.data, 0o500); err != nil { //nolint:gosec // G302: a directory
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(a.data, 0o700) }) //nolint:gosec // G302: a directory
	a.zip(t, "HAID-1", "key-1-new")
	if got := a.start(t, "nothing can be written"); got != before {
		t.Errorf("devices.yaml was\n%s\nis\n%s", before, got)
	}
}

// A damaged inventory costs the keys taken from it, and not the start.
// Bite: let the lookup's exit code end the script.
func TestADamagedInventoryDoesNotEndTheStart(t *testing.T) {
	a := newAddOn(t)
	a.start(t, "first start")
	if err := os.WriteFile(filepath.Join(a.data, "profiles", "inventory.json"), []byte(`[{"haId":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := a.start(t, "damaged"); !strings.Contains(got, "HAID-2") {
		t.Errorf("devices.yaml lacks an appliance:\n%s", got)
	}
	if !strings.Contains(a.out, "inventory.json") {
		t.Errorf("nothing in the log:\n%s", a.out)
	}
}

// What an option holds is the value and not YAML.
// Bite: put the value between quotes as it is.
func TestAnOptionIsNoYAML(t *testing.T) {
	a := newAddOn(t)
	a.zip(t, "HAID-1", `a"b\c`)
	if got := a.start(t, "start"); !strings.Contains(got, `psk64: "a\"b\\c"`) {
		t.Errorf("devices.yaml:\n%s", got)
	}
}

// In `export X="$(…)"` the shell drops the exit code of the command, so the
// add-on would start with an empty value when the Supervisor does not answer.
func TestNoExportHidesAnError(t *testing.T) {
	script, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(script)) {
		if _, rest, ok := strings.Cut(line, "export "); ok && strings.Contains(rest, "$(") {
			t.Errorf("assign first, export after: %s", strings.TrimSpace(line))
		}
	}
}

// addOn is the entrypoint with its directories in a temporary one.
type addOn struct {
	bash, script, share, data string
	out                       string // of the last start
}

func newAddOn(t *testing.T) *addOn {
	t.Helper()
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
	text := strings.NewReplacer(`"/share/`, `"`+dir+`/share/`, `"/data`, `"`+dir+`/data`, "keep /data/", "keep "+dir+"/data/",
		"exec /usr/bin/homeconnect2mqtt", "exec true").Replace(string(src))
	script := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(script, []byte(fakes+text), 0o600); err != nil {
		t.Fatal(err)
	}
	return &addOn{bash: bash, script: script, share: share, data: filepath.Join(dir, "data")}
}

func (a *addOn) zip(t *testing.T, name, key string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a.share, name+".zip"), []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (a *addOn) unzip(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(a.share, name+".zip")); err != nil {
		t.Fatal(err)
	}
}

// start runs the entrypoint and returns the devices.yaml it leaves.
func (a *addOn) start(t *testing.T, step string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), a.bash, a.script).CombinedOutput()
	if a.out = string(out); err != nil {
		t.Fatalf("%s: %v\n%s", step, err, out)
	}
	devices, err := os.ReadFile(filepath.Join(a.data, "devices.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(devices)
}
