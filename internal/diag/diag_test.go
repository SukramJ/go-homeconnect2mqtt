// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package diag

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/go-bridgeui/diagreport"
	"sukramj.dev/go-mqtt"
	"sukramj.dev/go-mqtt/protocol"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

func failedAt(kind diagreport.Kind, step string) *diagreport.Report {
	r := &diagreport.Report{Kind: kind}
	if step != "" {
		r.Steps = []diagreport.Step{
			{Name: "before", Result: diagreport.StepSucceeded},
			{Name: step, Result: diagreport.StepFailed},
		}
	}
	return r
}

func TestClassify(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	for _, tc := range []struct {
		name string
		r    *diagreport.Report
		err  error
		want diagreport.Code
	}{
		{"config", failedAt(diagreport.KindStartup, StepConfig), &config.ValidationError{Issues: []string{"MQTT_SERVER: empty"}}, diagreport.CodeConfigInvalid},
		{"config yaml", failedAt(diagreport.KindStartup, StepConfig), errors.New("yaml: bad"), diagreport.CodeConfigInvalid},
		{"devices profile", failedAt(diagreport.KindStartup, StepDevices), fmt.Errorf("x: %w", profile.ErrInvalidProfile), CodeProfileInvalid},
		{"devices appliance", failedAt(diagreport.KindStartup, StepDevices), fmt.Errorf("x: %w", profile.ErrApplianceNotInProfile), CodeApplianceNotInProfile},
		{"devices yaml", failedAt(diagreport.KindStartup, StepDevices), errors.New("no name"), diagreport.CodeConfigInvalid},
		{"mqtt auth", failedAt(diagreport.KindStartup, StepMQTT), fmt.Errorf("mqtt: %w", &mqtt.ReasonError{Packet: "CONNECT", Code: protocol.NotAuthorized}), diagreport.CodeMQTTAuthRefused},
		{"mqtt user", failedAt(diagreport.KindStartup, StepMQTT), &mqtt.ReasonError{Packet: "CONNECT", Code: protocol.BadUserNameOrPassword}, diagreport.CodeMQTTAuthRefused},
		{"mqtt other reason", failedAt(diagreport.KindStartup, StepMQTT), &mqtt.ReasonError{Packet: "CONNECT", Code: 0x80}, diagreport.CodeInternal},
		{"mqtt ca", failedAt(diagreport.KindStartup, StepMQTT), fmt.Errorf("x: %w", mqtt.ErrInvalidCAFile), diagreport.CodeMQTTTLS},
		{"mqtt dial", failedAt(diagreport.KindStartup, StepMQTT), dial, diagreport.CodeMQTTUnreachable},
		{"conn dial", failedAt(diagreport.KindConnection, StepConnect), dial, CodeDeviceUnreachable},
		{"conn dns", failedAt(diagreport.KindConnection, StepConnect), &net.DNSError{Name: "x"}, CodeDeviceUnreachable},
		{"conn timeout", failedAt(diagreport.KindConnection, StepConnect), os.ErrDeadlineExceeded, CodeDeviceUnreachable},
		{"conn context timeout", failedAt(diagreport.KindConnection, StepConnect), context.DeadlineExceeded, CodeDeviceUnreachable},
		{"tls psk", failedAt(diagreport.KindConnection, StepConnect), homeconnect.ErrTLSPSKUnsupported, CodeTLSPSKUnsupported},
		{"not connected", failedAt(diagreport.KindConnection, StepConnect), &homeconnect.CryptoError{Reason: "not connected"}, CodeDeviceUnreachable},
		{"crypto", failedAt(diagreport.KindConnection, StepConnect), &homeconnect.CryptoError{Reason: "hmac mismatch"}, CodeCryptoDesync},
		{"handshake", failedAt(diagreport.KindConnection, StepConnect), homeconnect.ErrHandshakeTimeout, CodeInitTimeout},
		{"closed", failedAt(diagreport.KindConnection, StepConnect), homeconnect.ErrConnectionClosed, CodeDeviceClosed},
		{"response timeout", failedAt(diagreport.KindConnection, StepConnect), fmt.Errorf("%w for /ci/info", homeconnect.ErrResponseTimeout), CodeResponseTimeout},
		{"services 403", failedAt(diagreport.KindConnection, StepConnect), fmt.Errorf("get services: %w", &homeconnect.CodeResponseError{Code: 403, Resource: "/ci/services"}), CodeServicesForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ev, ok := Classify(tc.r, tc.err)
			if !ok || got != tc.want || len(ev) == 0 {
				t.Fatalf("Classify = %q %v %v, want %q", got, ev, ok, tc.want)
			}
			if _, known := Catalog()[got]; !known {
				if _, common := diagreport.CommonCatalog()[got]; !common {
					t.Fatalf("%q is in no catalog", got)
				}
			}
		})
	}
	for _, tc := range []struct {
		r   *diagreport.Report
		err error
	}{
		{failedAt(diagreport.KindStartup, StepConfig), nil},
		{failedAt(diagreport.KindConnection, StepConnect), errors.New("odd")},
		{failedAt(diagreport.KindStartup, StepMQTT), errors.New("odd")},
		{failedAt(diagreport.KindCommand, "set"), homeconnect.ErrHandshakeTimeout},
	} {
		if code, _, ok := Classify(tc.r, tc.err); ok {
			t.Errorf("Classify(%s, %v) = %q, want unclassified", tc.r.Kind, tc.err, code)
		}
	}
}

func TestDescribe(t *testing.T) {
	if e := Describe(fmt.Errorf("w: %w", &homeconnect.CodeResponseError{Code: 541, Resource: "/ro/values"})); e == nil || e.Status != "541 ProcessStateNotCompliant" || e.Code != "/ro/values" {
		t.Errorf("code response %+v", e)
	}
	if e := Describe(&mqtt.ReasonError{Packet: "CONNECT", Code: protocol.NotAuthorized}); e == nil || !strings.HasPrefix(e.Status, "0x87") {
		t.Errorf("reason %+v", e)
	}
	if e := Describe(&homeconnect.CryptoError{Reason: "hmac"}); e == nil || e.Class != "CryptoError" || e.Code != "hmac" {
		t.Errorf("crypto %+v", e)
	}
	if e := Describe(&net.OpError{Op: "dial", Err: errors.New("x")}); e == nil || e.Code != "dial" {
		t.Errorf("net %+v", e)
	}
	if Describe(errors.New("plain")) != nil {
		t.Error("a plain error got typed data")
	}
}

func TestCatalogComplete(t *testing.T) {
	common := diagreport.CommonCatalog()
	for code, e := range Catalog() {
		if _, clash := common[code]; clash {
			t.Errorf("%q overrides a common code", code)
		}
		if e.Summary == "" || len(e.Steps) == 0 {
			t.Errorf("%q has no summary or no steps", code)
		}
		for _, g := range e.Steps {
			if g.ID == "" || g.Text == "" {
				t.Errorf("%q has an empty step", code)
			}
		}
	}
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDir(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"HC2M_DATA_DIR": "data", "XDG_STATE_HOME": "x", "HOME": "h"}, filepath.Join("data", "diagreports")},
		{map[string]string{"XDG_STATE_HOME": "x", "HOME": "h"}, filepath.Join("x", "homeconnect2mqtt", "diagreports")},
		{map[string]string{"HOME": "h"}, filepath.Join("h", ".local", "state", "homeconnect2mqtt", "diagreports")},
		{map[string]string{}, ""},
	} {
		if got := Dir(env(tc.env)); got != tc.want {
			t.Errorf("Dir(%v) = %q, want %q", tc.env, got, tc.want)
		}
	}
}

func TestInstall(t *testing.T) {
	none := func(string) bool { return false }
	if got := Install(env(map[string]string{"SUPERVISOR_TOKEN": "t"}), none); got != "addon" {
		t.Errorf("addon: %q", got)
	}
	if got := Install(env(nil), func(p string) bool { return p == "/.dockerenv" }); got != "container" {
		t.Errorf("container: %q", got)
	}
	if got := Install(env(nil), none); got != "binary" {
		t.Errorf("binary: %q", got)
	}
	if b := Bridge(); b.Name != "homeconnect2mqtt" || b.Repository != Repository || b.Build == "" {
		t.Errorf("bridge %+v", b)
	}
}

// The environment names the switches, never a secret or an address.
func TestEnvironmentKeepsSecrets(t *testing.T) {
	cfg := &config.Config{
		MQTTServer: "ssl://broker.home.lan:8883", MQTTLogin: "user", MQTTPassword: "pw-123",
		WebPassword: "web-456", HASSEnable: true, Language: "de",
	}
	if got := Environment(func() *config.Config { return nil }, nil)(); len(got) != 1 {
		t.Errorf("without config: %+v", got)
	}
	attrs := Environment(func() *config.Config { return cfg }, func() []string { return []string{"AES", "TLS"} })()
	s := fmt.Sprint(attrs)
	for _, leak := range []string{"pw-123", "web-456", "broker.home.lan", "user"} {
		if strings.Contains(s, leak) {
			t.Errorf("environment carries %q: %s", leak, s)
		}
	}
	for _, want := range []string{"{mqtt_scheme ssl}", "{mqtt_tls true}", "{mqtt_login true}", "{connection_types AES,TLS}", "{web_auth true}"} {
		if !strings.Contains(s, want) {
			t.Errorf("environment misses %s: %s", want, s)
		}
	}
	if got := Secrets(cfg, "k1"); len(got) != 3 || got[0] != "pw-123" || got[2] != "k1" {
		t.Errorf("secrets %v", got)
	}
}
