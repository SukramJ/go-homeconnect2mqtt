// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/diag"
)

// logBuffer is the daemon's log.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// freePort is an address nobody listens on.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// startDaemon runs the daemon without a broker and with the page on webBind, for
// one appliance nobody answers for and one whose entry has no key.
func startDaemon(t *testing.T, webBind string) (dir string, logged *logBuffer) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("HC2M_DATA_DIR", dir)
	desc := filepath.Join(dir, "TEST-1.json")
	for name, text := range map[string]string{
		desc: `{}`,
		filepath.Join(dir, "config.yaml"): fmt.Sprintf("MQTT_SERVER: tcp://%s\nWEB_ENABLE: true\nWEB_BIND: %s\nHASS_ENABLE: true\n",
			freePort(t), webBind),
		filepath.Join(dir, "devices.yaml"): fmt.Sprintf("devices:\n"+
			"  - {name: dishwasher, haid: TEST-1, host: %s, connection_type: AES, psk64: %s, iv64: %s, description: %s}\n"+
			"  - {name: oven, haid: SENTINEL-2, host: 127.0.0.1, connection_type: TLS, description: %s}\n",
			freePort(t), strings.Repeat("A", 43), strings.Repeat("A", 22), desc, desc),
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logged = &logBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, filepath.Join(dir, "config.yaml"), filepath.Join(dir, "devices.yaml"), "../../mapping.yaml", logged)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(9 * time.Second):
			t.Error("the daemon takes longer to stop than docker waits")
		}
	})
	return dir, logged
}

func waitUntil(t *testing.T, what string, logged *logBuffer, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s; log:\n%s", what, logged)
}

// fetch is a GET of the page, or 0 when it does not answer.
func fetch(t *testing.T, url string) (code int, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Without its broker the bridge shows its page, which says what is missing: the
// broker, and the appliance whose entry cannot be used. The health check stays
// green, because starting the bridge again would bring back neither.
func TestThePageRunsWithoutABroker(t *testing.T) {
	bind := freePort(t)
	dir, logged := startDaemon(t, bind)
	var code int
	var body string
	waitUntil(t, "the page", logged, func() bool { code, body = fetch(t, "http://"+bind+"/api/health"); return code != 0 })
	if code != http.StatusOK {
		t.Errorf("health answers %d: %s", code, body)
	}
	for _, want := range []string{"val.disconnected", "health.unusable", "oven"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q: %s", want, body)
		}
	}
	if !strings.Contains(logged.String(), "homeconnect2mqtt.appliance_unusable") {
		t.Errorf("the log does not name the appliance:\n%s", logged)
	}
	if n := strings.Count(logged.String(), "level=WARN"); n > 15 {
		t.Errorf("%d warnings within seconds of a missing broker:\n%s", n, logged)
	}
	waitUntil(t, "the start report", logged, func() bool {
		m, _ := filepath.Glob(filepath.Join(dir, "diagreports", "*.json"))
		return len(m) > 0
	})
	st, err := diagreport.Open(diagreport.Options{Dir: filepath.Join(dir, "diagreports"), Catalog: diag.Catalog()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.Get(st.List(diagreport.KindStartup)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	full, _ := r.JSON(diagreport.Full)
	public, _ := r.JSON(diagreport.Public)
	if !strings.Contains(string(full), "missing psk64") {
		t.Errorf("the start report does not name the appliance:\n%s", full)
	}
	if strings.Contains(string(public), "SENTINEL-2") || strings.Contains(string(public), "oven") {
		t.Errorf("the public report names the appliance:\n%s", public)
	}
}

// A taken web port costs the page, not the bridge.
func TestATakenWebPortDoesNotEndTheBridge(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, logged := startDaemon(t, ln.Addr().String())
	waitUntil(t, "the port in the log", logged, func() bool { return strings.Contains(logged.String(), "web.listen_failed") })
	// startDaemon fails the test when the daemon has ended with an error.
}
