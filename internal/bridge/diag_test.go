// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/diag"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
)

// memReports is an in-memory store with this bridge's catalog and
// classifiers, and a capture with the given secrets, as main wires it.
func memReports(t *testing.T, secrets ...string) (*diagreport.Store, *slog.Logger) {
	t.Helper()
	red := diagreport.NewRedactor(secrets...)
	red.AddSecretKey(diag.SecretKeys...)
	capture := diagreport.NewCapture(slog.NewTextHandler(noopWriter{}, nil), diagreport.CaptureOptions{Redactor: red})
	st, err := diagreport.Open(diagreport.Options{
		Bridge: diag.Bridge(), Capture: capture, Catalog: diag.Catalog(),
		Classifiers: []diagreport.Classifier{diag.Classify, Classify}, Describe: diag.Describe,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, slog.New(capture)
}

// waitReport returns the newest report of kind, waiting for it.
func waitReport(t *testing.T, st *diagreport.Store, kind diagreport.Kind) *diagreport.Report {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if l := st.List(kind); len(l) > 0 {
			r, err := st.Get(l[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %s report", kind)
	return nil
}

func shortFollow(t *testing.T) {
	t.Helper()
	old := commandFollow
	commandFollow = time.Millisecond
	t.Cleanup(func() { commandFollow = old })
}

func TestCommandReportCodes(t *testing.T) {
	shortFollow(t)
	for _, tc := range []struct {
		name, rel, payload string
		code               int // response code of the /ro/values write, 0 for none
		want               diagreport.Code
	}{
		{name: "unknown feature", rel: "No/Such/Feature", payload: "1", want: diagreport.CodeCommandUnroutable},
		{name: "conversion", rel: "BSH/Common/Setting/PowerState", payload: "maybe", want: diagreport.CodeCommandUnroutable},
		{name: "write window", rel: "BSH/Common/Setting/PowerState", payload: "true", code: 541, want: diag.CodeWriteWindowClosed},
		{name: "remote off", rel: "BSH/Common/Setting/PowerState", payload: "true", code: 537, want: diag.CodeRemoteControlOff},
		{name: "refused", rel: "BSH/Common/Setting/PowerState", payload: "true", code: 531, want: diag.CodeWriteRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testBridge()
			st, logger := memReports(t)
			b.reports, b.logger = st, logger
			dev, sock := connectedDevice(t, "Dishwasher")
			if tc.code != 0 {
				sock.override = func(req *homeconnect.Message, _ int) (*homeconnect.Message, bool) {
					if req.Resource != "/ro/values" {
						return nil, false
					}
					code := tc.code
					return &homeconnect.Message{SID: req.SID, MsgID: req.MsgID, Resource: req.Resource, Action: homeconnect.ActionResponse, Code: &code}, true
				}
			}
			sendSet(t, b, dev, tc.rel, []byte(tc.payload))
			r := waitReport(t, st, diagreport.KindCommand)
			if r.Diagnosis.Code != tc.want || r.Outcome != diagreport.OutcomeFailed || r.Subject != "d" {
				t.Fatalf("diagnosis %+v outcome %s subject %q", r.Diagnosis, r.Outcome, r.Subject)
			}
			if len(r.Steps) != 1 || r.Steps[0].Name != "set" || r.Steps[0].Error == nil {
				t.Fatalf("steps %+v", r.Steps)
			}
			if tc.code != 0 && r.Steps[0].Error.Class != "CodeResponseError" {
				t.Errorf("step error %+v", r.Steps[0].Error)
			}
			if !strings.Contains(fmt.Sprint(r.Log), "bridge.") {
				t.Errorf("log misses the refusal: %+v compact=%v trunc=%v steps=%+v", r.Log, r.Compact, r.Truncated, r.Steps)
			}
		})
	}
}

// The readback section names the feature as the appliance reports it.
func TestCommandReportReadback(t *testing.T) {
	shortFollow(t)
	b := testBridge()
	st, logger := memReports(t)
	b.reports, b.logger = st, logger
	dev, sock := connectedDevice(t, "Dishwasher")
	sock.override = func(req *homeconnect.Message, _ int) (*homeconnect.Message, bool) {
		if req.Resource != "/ro/values" {
			return nil, false
		}
		code := 541
		return &homeconnect.Message{SID: req.SID, MsgID: req.MsgID, Resource: req.Resource, Action: homeconnect.ActionResponse, Code: &code}, true
	}
	sendSet(t, b, dev, "BSH/Common/Setting/PowerState", []byte("true"))
	r := waitReport(t, st, diagreport.KindCommand)
	if len(r.Sections) != 1 || !strings.Contains(fmt.Sprint(r.Sections[0].Attrs), "BSH.Common.Setting.PowerState") {
		t.Fatalf("sections %+v", r.Sections)
	}
}

// A successful set records nothing; refusals while a report is open
// add no second one.
func TestCommandReportOnlyFailures(t *testing.T) {
	b := testBridge()
	st, logger := memReports(t)
	b.reports, b.logger = st, logger
	dev, _ := connectedDevice(t, "Dishwasher")
	sendSet(t, b, dev, "BSH/Common/Setting/PowerState", []byte("true"))
	if l := st.List(diagreport.KindCommand); len(l) != 0 {
		t.Fatalf("success recorded: %+v", l)
	}
	old := commandFollow
	commandFollow = 200 * time.Millisecond
	t.Cleanup(func() { commandFollow = old })
	sendSet(t, b, dev, "No/Such/One", []byte("1"))
	sendSet(t, b, dev, "No/Such/Two", []byte("1"))
	waitReport(t, st, diagreport.KindCommand)
	time.Sleep(50 * time.Millisecond)
	if l := st.List(diagreport.KindCommand); len(l) != 1 {
		t.Fatalf("got %d command reports, want 1", len(l))
	}
}

func TestConnAttemptReports(t *testing.T) {
	b := testBridge()
	st, _ := memReports(t)
	b.reports = st
	d := &Device{name: "d", haID: "HAID-d", host: "192.168.1.9", connType: "AES"}
	attempt := b.connAttempt(d)
	run := func(err error) {
		_, done := attempt(context.Background())
		done(err)
	}
	count := func() int { return len(st.List(diagreport.KindConnection)) }

	run(fmt.Errorf("dial: %w", &os.SyscallError{Syscall: "connect", Err: errors.New("refused")}))
	if count() != 1 {
		t.Fatalf("first failure: %d reports", count())
	}
	if r := waitReport(t, st, diagreport.KindConnection); r.Trigger != "start" || r.Outcome != diagreport.OutcomeFailed {
		t.Fatalf("first report %+v", r.Summary())
	}
	run(errors.New("still down"))
	run(errors.New("still down"))
	if count() != 1 {
		t.Fatalf("retries cut reports: %d", count())
	}
	run(nil) // back up: no report while failing
	if count() != 1 {
		t.Fatalf("recovery cut a report: %d", count())
	}
	b.noteDrop(d)
	run(nil)
	if count() != 2 {
		t.Fatalf("drop: %d reports", count())
	}
	b.noteDrop(d)
	run(homeconnect.ErrHandshakeTimeout)
	if count() != 3 {
		t.Fatalf("second drop: %d reports", count())
	}
	// A coarse clock (Windows) can give reports the same start, so they
	// are told apart by content rather than by order.
	var drops, timeouts int
	for _, sum := range st.List(diagreport.KindConnection) {
		switch {
		case sum.Trigger == "drop" && sum.Outcome == diagreport.OutcomeSucceeded:
			drops++
		case sum.Trigger == "drop" && sum.Code == diag.CodeInitTimeout:
			timeouts++
		}
	}
	if drops != 1 || timeouts != 1 {
		t.Fatalf("drop reports %+v", st.List(diagreport.KindConnection))
	}
}

// No rendering of a report carries a secret; the public one carries no
// identifier in clear text.
func TestReportsKeepSecrets(t *testing.T) {
	const psk, iv = "c2VjcmV0LXBzay12YWx1ZS0xMjM0NTY3ODkw", "aXYtc2VjcmV0LXZhbHVl"
	b := testBridge()
	st, logger := memReports(t, psk, iv, "mqtt-pass-123")
	b.reports, b.logger = st, logger
	d := &Device{name: "kitchen-dishwasher", haID: "SIEMENS-SN123456789-68A40E000000", host: "192.168.1.77", connType: "AES"}
	ctx, done := b.connAttempt(d)(context.Background())
	logger.DebugContext(ctx, "handshake", slog.String("device", d.name), slog.String("psk64", psk),
		slog.String("note", "keys "+psk+" / "+iv+" password=mqtt-pass-123"), slog.String("host", d.host), slog.String("haid", d.haID))
	done(homeconnect.ErrHandshakeTimeout)
	r := waitReport(t, st, diagreport.KindConnection)
	full, err := r.JSON(diagreport.Full)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := r.JSON(diagreport.Public)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{string(full), string(pub), r.Markdown(diagreport.Full), r.Issue()} {
		for _, secret := range []string{psk, iv, "mqtt-pass-123"} {
			if strings.Contains(s, secret) {
				t.Fatalf("a rendering carries secret %q", secret)
			}
		}
	}
	if !strings.Contains(string(full), "handshake") {
		t.Fatal("the full report misses the log record")
	}
	for _, id := range []string{d.name, d.haID, d.host, "SN123456789"} {
		if strings.Contains(string(pub), id) || strings.Contains(r.Issue(), id) {
			t.Fatalf("the public report carries identifier %q", id)
		}
	}
}

func TestClassifyCommandErrors(t *testing.T) {
	cmd := &diagreport.Report{Kind: diagreport.KindCommand}
	for _, tc := range []struct {
		err  error
		want diagreport.Code
	}{
		{fmt.Errorf("%w: x", ErrNotWritable), diag.CodeFeatureNotWritable},
		{fmt.Errorf("%w: x", ErrNoProgram), diagreport.CodeCommandUnroutable},
		{&homeconnect.CodeResponseError{Code: 539}, diag.CodeRemoteControlOff},
		{fmt.Errorf("%w for /ro/values", homeconnect.ErrResponseTimeout), diag.CodeResponseTimeout},
		{homeconnect.ErrConnectionClosed, diag.CodeDeviceClosed},
		{&homeconnect.CryptoError{Reason: "not connected"}, diag.CodeDeviceOffline},
	} {
		if got, _, ok := Classify(cmd, tc.err); !ok || got != tc.want {
			t.Errorf("Classify(%v) = %q, %v; want %q", tc.err, got, ok, tc.want)
		}
	}
	if _, _, ok := Classify(cmd, errors.New("other")); ok {
		t.Error("an unknown error was classified")
	}
	if _, _, ok := Classify(&diagreport.Report{Kind: diagreport.KindConnection}, ErrNotWritable); ok {
		t.Error("a connection report was classified as a command")
	}
}

// Every kind of report names the broker, the login and the appliance, also
// where only the log mentions them. Bite: drop identify from one of them.
func TestEveryReportNamesTheHome(t *testing.T) {
	shortFollow(t)
	b := testBridge()
	b.cfg.MQTTServer, b.cfg.MQTTLogin, b.cfg.WebUser = "tcp://sentinel-broker:1883", "sentinel-login", "sentinel-web"
	st, logger := memReports(t)
	b.reports, b.logger = st, logger
	dev, _ := connectedDevice(t, "Dishwasher")
	dev.name = "Sentinel Küche"
	b.devices = []*Device{dev}
	note := func(ctx context.Context) {
		logger.WarnContext(ctx, "lost sentinel-broker as sentinel-login, sentinel-web, homeassistant/device/sentinel_kuche/config, Sentinel Küche",
			slog.String("device", dev.name))
	}

	ctx, done := b.connAttempt(dev)(t.Context())
	note(ctx)
	done(homeconnect.ErrHandshakeTimeout)
	note(t.Context()) // the history of the command report
	sendSet(t, b, dev, "No/Such/Feature", []byte("1"))
	rec := st.Begin(diagreport.KindDevice, diagreport.Begin{Subject: dev.name, KeepLog: true})
	ctx = rec.Context(t.Context())
	note(ctx)
	_, _, err := b.Onboarding().DeviceProfile(ctx, dev.name)
	rec.Finish(err)
	rec = st.Begin(diagreport.KindRecording, diagreport.Begin{Subject: dev.name, KeepLog: true})
	ctx = rec.Context(t.Context())
	note(ctx)
	_, _, stop, err := b.Onboarding().Watch(ctx, dev.name, rec)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	rec.Finish(nil)

	for _, kind := range []diagreport.Kind{diagreport.KindConnection, diagreport.KindCommand, diagreport.KindDevice, diagreport.KindRecording} {
		r := waitReport(t, st, kind)
		full, _ := r.JSON(diagreport.Full)
		public, _ := r.JSON(diagreport.Public)
		if !strings.Contains(string(full), "lost sentinel-broker as sentinel-login") {
			t.Errorf("%s: the full report lacks the log line", kind)
		}
		for name, text := range map[string]string{"public": string(public), "issue": r.Issue()} {
			low := strings.ToLower(text)
			if i := strings.Index(low, "sentinel"); i >= 0 {
				t.Errorf("%s, %s: …%s…", kind, name, low[max(0, i-60):min(len(low), i+60)])
			}
		}
	}
}
