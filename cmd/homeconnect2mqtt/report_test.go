// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/diag"
)

// The report of a failed start, as it goes into an issue, names neither the
// broker nor the login nor the home, whichever step failed; no form of it
// holds a password or a key.
// Bite: drop IdentifyHost, one IdentifyConfig, or the note of loadDeviceSpecs
// from serve.
func TestFailedStartReport(t *testing.T) {
	const (
		device = "devices:\n  - name: Sentinel Küche\n    haid: SENTINEL-HAID-1\n    host: sentinel-host\n" +
			"    connection_type: AES\n    psk64: c2VudGluZWwtcHNrLXNlbnRpbmVsLXBzay1zZW50aW4\n    iv64: c2VudGluZWwtaXYtMTIzNA\n"
		login = "MQTT_LOGIN: sentinel-login\nMQTT_PASSWORD: secret-mqtt-1\n"
	)
	for _, tc := range []struct {
		name, config, devices string
		step                  string // the last one, failed; empty when the start failed between two
		full                  string // the full report has it
	}{
		{
			"no configuration file", "", "", diag.StepConfig, "sentinel-person",
		},
		{
			"configuration refused", "MQTT_SERVER: tcp://sentinel-broker:1883\n" + login +
				"WEB_ENABLE: true\nWEB_ALLOWED_HOSTS: [sentinel-nas]\nWEB_TRUSTED_PROXIES: [sentinel-broker]\nMQTT_TOPIC: sentinel/topic\n",
			device, diag.StepConfig, "sentinel-broker",
		},
		{
			"device refused", "MQTT_SERVER: tcp://sentinel-broker:1883\n" + login,
			strings.Replace(device, "AES", "BT", 1), diag.StepDevices, "Sentinel Küche",
		},
		{
			"no description", "MQTT_SERVER: tcp://sentinel-broker:1883\n" + login,
			device + "    description: /sentinel/none.json\n", diag.StepDevices, "/sentinel/none.json",
		},
		{
			"certificate", "MQTT_SERVER: ssl://sentinel-broker\nWEB_USER: sentinel-user\nWEB_PASSWORD: secret-web-3\n" + login +
				"MQTT_TLS_CA: /none/sentinel-broker/sentinel-login/sentinel-user/secret-mqtt-1/secret-web-3.crt\n",
			device + "    description: DESC\n", "", "/none/sentinel-broker/sentinel-login",
		},
		{
			"broker", "MQTT_SERVER: \"foo://sentinel-user:secret-url-2@sentinel-broker\"\n" + login,
			device + "    description: DESC\n", diag.StepMQTT, "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "sentinel-person")
			data := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home) // Windows
			t.Setenv("HC2M_DATA_DIR", data)
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			write := func(name, text string) string {
				p := filepath.Join(home, name)
				if text != "" {
					if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return p
			}
			desc := write("desc.json", `{}`)
			args := []string{
				"--config", write("config.yaml", tc.config),
				"--devices", write("devices.yaml", strings.Replace(tc.devices, "DESC", desc, 1)),
			}
			if code := run(args, io.Discard); code == 0 {
				t.Fatal("the start did not fail")
			}
			st, err := diagreport.Open(diagreport.Options{Dir: filepath.Join(data, "diagreports"), Catalog: diag.Catalog()})
			if err != nil {
				t.Fatal(err)
			}
			heads := st.List(diagreport.KindStartup)
			if len(heads) != 1 {
				t.Fatalf("%d start reports, want 1", len(heads))
			}
			r, err := st.Get(heads[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if last := r.Steps[len(r.Steps)-1]; tc.step != "" && (last.Name != tc.step || last.Error == nil) {
				t.Fatalf("last step %+v, want %s failed", last, tc.step)
			}
			full, _ := r.JSON(diagreport.Full)
			public, _ := r.JSON(diagreport.Public)
			if !strings.Contains(string(full), tc.full) {
				t.Errorf("the full report lacks %q:\n%s", tc.full, full)
			}
			for name, text := range map[string]string{"full": string(full), "public": string(public), "issue": r.Issue()} {
				for _, s := range []string{"secret-", "c2VudGluZWw"} {
					if strings.Contains(text, s) {
						t.Errorf("%s holds a secret %s…", name, s)
					}
				}
				low := strings.ToLower(text)
				if i := strings.Index(low, "sentinel"); i >= 0 && name != "full" {
					t.Errorf("%s: …%s…", name, low[max(0, i-80):min(len(low), i+80)])
				}
			}
		})
	}
}
