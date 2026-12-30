// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// rawFrames is a server that upgrades and then writes frames as they are,
// and keeps the connection open.
func rawFrames(t *testing.T, frames ...[]byte) string {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj := &hijacked{ResponseWriter: w}
		if _, err := websocket.Accept(hj, r, nil); err != nil {
			return
		}
		for _, f := range frames {
			_, _ = hj.conn.Write(f)
		}
		<-release
		_ = hj.conn.Close()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	return "ws" + strings.TrimPrefix(srv.URL, "http") + wsPath
}

// hijacked keeps the connection websocket.Accept takes over.
type hijacked struct {
	http.ResponseWriter
	conn net.Conn
}

func (h *hijacked) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := http.NewResponseController(h.ResponseWriter).Hijack()
	h.conn = c
	return c, rw, err
}

// announced is the head of a binary frame of 1 MiB whose content never comes.
var announced = []byte{0x82, 127, 0, 0, 0, 0, 0, 0x10, 0, 0}

// TestFailedConnectionClosesAtOnce: after a frame that fails its check, the
// connection ends without waiting for a frame the peer only announced.
func TestFailedConnectionClosesAtOnce(t *testing.T) {
	bad := append([]byte{0x82, 32}, make([]byte, 32)...) // binary, 32 bytes, fails the check
	s := NewSession(newClientSocket(t, rawFrames(t, bad, announced)), SessionConfig{
		HandshakeTimeout: time.Minute, SendTimeout: time.Minute,
	})
	err := returnsPromptly(t, "Connect", func() error { return s.Connect(context.Background()) })
	if !IsCryptoError(err) {
		t.Errorf("Connect = %v, want the failed check", err)
	}
}

// TestOrderlyCloseHasALimit: a connection without a failure is closed with a
// close frame, and a peer that only announces data cannot draw that out.
func TestOrderlyCloseHasALimit(t *testing.T) {
	s := newClientSocket(t, rawFrames(t, announced))
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	s.conn.closeLimit = 50 * time.Millisecond
	_ = returnsPromptly(t, "Close", s.Close)
}

// TestOrderlyCloseSendsACloseFrame: the appliance is told of an orderly end.
func TestOrderlyCloseSendsACloseFrame(t *testing.T) {
	got := make(chan websocket.StatusCode, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_, _, err = c.Read(r.Context())
		got <- websocket.CloseStatus(err)
	}))
	defer srv.Close()
	s := newClientSocket(t, "ws"+strings.TrimPrefix(srv.URL, "http")+wsPath)
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if code := <-got; code != websocket.StatusNormalClosure {
		t.Errorf("close status = %v, want normal closure", code)
	}
}
