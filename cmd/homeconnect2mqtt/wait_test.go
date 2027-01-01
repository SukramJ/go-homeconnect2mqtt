// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// After a power cut the broker may be ready later than the bridge: the start
// waits for it instead of ending the process, which a Home Assistant add-on
// would not survive without a person. Stopping it while it waits is a normal
// stop. Bite: call lifecycle.Start directly.
func TestStartWaitsForTheBroker(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nobody listens: the broker is still booting

	dir := t.TempDir()
	t.Setenv("HC2M_DATA_DIR", dir)
	t.Setenv("HOME", dir)
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	_, port, _ := strings.Cut(addr, ":")
	desc := write("desc.json", "{}")
	args := []string{
		"--config", write("config.yaml", "MQTT_SERVER: tcp://127.0.0.1:"+port+"\n"),
		"--devices", write("devices.yaml", "devices:\n  - name: Ofen\n    haid: TEST-HAID-1\n    host: 127.0.0.1\n"+
			"    connection_type: AES\n    psk64: c2VudGluZWwtcHNrLXNlbnRpbmVsLXBzay1zZW50aW4\n    iv64: c2VudGluZWwtaXYtMTIzNA\n"+
			"    description: "+desc+"\n"),
	}
	done := make(chan error, 1)
	go func() {
		if code := run(args, io.Discard); code != 0 {
			done <- fmt.Errorf("exit code %d", code)
			return
		}
		done <- nil
	}()

	select {
	case err := <-done:
		t.Fatalf("the daemon ended while the broker was away: %v", err)
	case <-time.After(500 * time.Millisecond):
	}

	if ln, err = net.Listen("tcp", addr); err != nil {
		t.Skipf("the port was taken meanwhile: %v", err)
	}
	defer func() { _ = ln.Close() }()
	_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Second))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatalf("no second attempt once the broker was there: %v", err)
	}
	defer func() { _ = conn.Close() }()

	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a stop while waiting ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the daemon did not stop")
	}
}
