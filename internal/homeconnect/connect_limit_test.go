// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// promptly is how long an operation that has nothing to wait for may take. It
// is a hang detector, far above the time the operation needs.
const promptly = 4 * time.Second

// returnsPromptly runs fn, fails the test when it does not return, and gives
// back its error.
func returnsPromptly(t *testing.T, what string, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(promptly):
		t.Fatalf("%s did not return within %v", what, promptly)
		return nil
	}
}

// silentListener accepts connections and never writes.
func silentListener(t *testing.T) string {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	return ln.Addr().String()
}

// TestConnectEndsWithTheHandshakeTimeout: an address that accepts the
// connection and does not answer the upgrade ends the attempt.
func TestConnectEndsWithTheHandshakeTimeout(t *testing.T) {
	s := NewSession(newClientSocket(t, "ws://"+silentListener(t)+wsPath), SessionConfig{
		HandshakeTimeout: 50 * time.Millisecond, SendTimeout: 50 * time.Millisecond,
	})
	err := returnsPromptly(t, "Connect", func() error { return s.Connect(context.Background()) })
	if !errors.Is(err, ErrHandshakeTimeout) {
		t.Errorf("Connect = %v, want ErrHandshakeTimeout", err)
	}
}

// TestUnreachableIsNoHandshakeTimeout: only an address that accepted the
// connection had a handshake to miss.
func TestUnreachableIsNoHandshakeTimeout(t *testing.T) {
	s := NewSession(newClientSocket(t, "ws://127.0.0.1:1/homeconnect"), SessionConfig{HandshakeTimeout: time.Second})
	if err := s.Connect(t.Context()); err == nil || errors.Is(err, ErrHandshakeTimeout) {
		t.Errorf("Connect = %v, want a dial error", err)
	}
}

// TestAESSocketOutlivesItsConnectContext: the context of Connect bounds the
// attempt and not the connection.
func TestAESSocketOutlivesItsConnectContext(t *testing.T) {
	s := newClientSocket(t, fakeAppliance(t))
	ctx, cancel := context.WithTimeout(t.Context(), promptly)
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	cancel()
	defer func() { _ = s.Close() }()
	time.Sleep(20 * time.Millisecond) // what watches ctx has run
	if err := s.Send(t.Context(), "hello"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got, err := s.Receive(t.Context()); err != nil || got != "echo:hello" {
		t.Fatalf("Receive = %q, %v", got, err)
	}
}

// stalledSocket opens, delivers the appliance's first message, and takes
// nothing that is sent, like a peer that stops reading.
type stalledSocket struct{ *scriptedSocket }

func (stalledSocket) Send(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestConnectLimitCoversTheWholeAttempt: an attempt whose steps have no
// limit of their own left ends with ConnectLimit, and not before.
func TestConnectLimitCoversTheWholeAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		onConnect, _ := applianceScript(1, nil)
		limit := ConnectLimit(time.Minute, 20*time.Second)
		s := NewSession(stalledSocket{newScriptedSocket(onConnect, nil)}, SessionConfig{
			HandshakeTimeout: time.Minute, SendTimeout: 20 * time.Second,
		})
		m := NewManager(sessionConn{s}, ReconnectConfig{InitialBackoff: time.Hour, ConnectTimeout: limit})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { _ = m.Run(ctx); close(done) }()
		defer func() { cancel(); <-done }()

		time.Sleep(limit - time.Nanosecond)
		synctest.Wait()
		if got := m.State(); got != StateConnecting {
			t.Fatalf("state before the limit = %q, want connecting", got)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if got := m.State(); got != StateOffline {
			t.Fatalf("state at the limit = %q, want offline", got)
		}
	})
}

// sessionConn is a Session with the first values, as an Appliance opens it.
type sessionConn struct{ *Session }

func (c sessionConn) Connect(ctx context.Context) error {
	if err := c.Session.Connect(ctx); err != nil {
		return err
	}
	return c.PostConnectInit(ctx, func(*Message) {})
}

// TestConnectLimitCountsEveryRequest: an appliance that has every optional
// service and answers each request at its last moment still connects.
func TestConnectLimitCountsEveryRequest(t *testing.T) {
	onConnect, responder := applianceScript(1, []map[string]any{
		{"service": "ci", "version": 1},
		{"service": "iz", "version": 1},
		{"service": "ni", "version": 1},
		{"service": "ro", "version": 1},
	})
	sock := newScriptedSocket(onConnect, responder)
	if err := (sessionConn{newTestSession(t, sock)}).Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	waited := 0
	for _, m := range sock.sent {
		if m.Action == ActionGet {
			waited++
		}
	}
	if waited != initRequests {
		t.Errorf("an attempt waits for %d requests, initRequests is %d", waited, initRequests)
	}
}

// stallsAt is a socket that takes nothing any more from the message for one
// resource on.
type stallsAt struct {
	*scriptedSocket
	resource string
}

func (s stallsAt) Send(ctx context.Context, message string) error {
	if strings.Contains(message, `"`+s.resource+`"`) {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.scriptedSocket.Send(ctx, message)
}

// TestLimitDuringTheExchangeIsAHandshakeTimeout: an appliance that was
// connected when the attempt ran out of time is not reported as unreachable.
func TestLimitDuringTheExchangeIsAHandshakeTimeout(t *testing.T) {
	for _, resource := range []string{"/ei/initialValues", "/ci/services", "/ro/allMandatoryValues"} {
		t.Run(resource, func(t *testing.T) {
			sock := stallsAt{newScriptedSocket(applianceScript(1, nil)), resource}
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			err := sessionConn{newTestSession(t, sock)}.Connect(ctx)
			if !errors.Is(err, ErrHandshakeTimeout) || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Connect = %v, want ErrHandshakeTimeout", err)
			}
		})
	}
}
