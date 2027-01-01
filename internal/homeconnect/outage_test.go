// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// runManager runs a manager over conn for d of fake time.
func runManager(t *testing.T, conn Connectable, cfg ReconnectConfig, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { _ = NewManager(conn, cfg).Run(ctx); close(done) }()
	time.Sleep(d)
	synctest.Wait()
	cancel()
	<-done
}

// An appliance that accepts and drops at once is asked less and less often; a
// connection that stood for a while starts the pauses anew.
// Bite: reset the pause after every successful connect.
func TestThePauseGrowsForAFlappingAppliance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var attempts []time.Duration
		conn := &fakeConn{}
		conn.connectFn = func() error {
			attempts = append(attempts, time.Since(start))
			stands := time.Millisecond
			if len(attempts) == 6 {
				stands = 2 * stableConnection
			}
			time.AfterFunc(stands, conn.triggerDrop)
			return nil
		}
		runManager(t, conn, ReconnectConfig{InitialBackoff: time.Second, MaxBackoff: 8 * time.Second}, 31*time.Second+2*stableConnection)
		ms := time.Millisecond
		sixth := 23*time.Second + 5*ms
		want := []time.Duration{
			0, 1*time.Second + ms, 3*time.Second + 2*ms, 7*time.Second + 3*ms, 15*time.Second + 4*ms, sixth,
			sixth + 2*stableConnection + time.Second, sixth + 2*stableConnection + 3*time.Second + ms,
		}
		if len(attempts) < len(want) {
			t.Fatalf("attempts at %v, want %v", attempts, want)
		}
		for i, w := range want {
			if attempts[i] != w {
				t.Errorf("attempt %d at %v, want %v", i, attempts[i], w)
			}
		}
	})
}

// An appliance that is off for a day is a handful of warnings, not one per
// attempt. Bite: a log limit no longer than the longest pause.
func TestAnApplianceThatIsOffIsLoggedHourly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		conn := &fakeConn{connectFn: func() error { return errors.New("no route") }}
		runManager(t, conn, ReconnectConfig{Logger: slog.New(slog.NewTextHandler(&log, nil))}, 24*time.Hour)
		if n := strings.Count(log.String(), "homeconnect.offline"); n < 20 || n > 30 {
			t.Errorf("%d lines in a day, want about one an hour", n)
		}
	})
}

// connected returns a session over a scripted appliance that answers through
// responder, and the socket.
func connected(t *testing.T, cfg SessionConfig, responder func(base func(*Message) []*Message) func(*Message) []*Message) (*Session, *scriptedSocket) {
	t.Helper()
	onConnect, base := applianceScript(3, []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}})
	sock := newScriptedSocket(onConnect, responder(base))
	s := NewSession(sock, cfg)
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return s, sock
}

// An appliance whose network still answers the ping but that answers no request
// is reconnected after the second request in a row; one missed answer is not
// enough. Bite: do not count.
func TestUnansweredRequestsEndTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		silent := true
		s, _ := connected(t, SessionConfig{SendTimeout: time.Second}, func(base func(*Message) []*Message) func(*Message) []*Message {
			return func(m *Message) []*Message {
				if m.Resource == "/ro/values" && silent {
					return nil
				}
				if m.Resource == "/ro/values" {
					return []*Message{{SID: m.SID, MsgID: m.MsgID, Resource: m.Resource, Action: ActionResponse}}
				}
				return base(m)
			}
		})
		defer s.teardownCurrent()
		down := s.Disconnected()
		write := func() error {
			_, err := s.WriteValues(t.Context(), nil)
			synctest.Wait()
			return err
		}
		isDown := func() bool {
			select {
			case <-down:
				return true
			default:
				return false
			}
		}
		if err := write(); !errors.Is(err, ErrResponseTimeout) {
			t.Fatalf("first write: %v", err)
		}
		silent = false
		if err := write(); err != nil {
			t.Fatal(err)
		}
		silent = true
		_ = write()
		if isDown() {
			t.Fatal("reconnected although an answer came between the two missed ones")
		}
		if err := write(); !errors.Is(err, ErrResponseTimeout) {
			t.Fatalf("last write: %v", err)
		}
		if !isDown() {
			t.Error("two requests without an answer and the connection still counts as up")
		}
	})
}

// An appliance that has just been switched on may refuse the query of its
// values; it is asked again, so that values from before the outage are not
// shown as live. Bite: only log the refusal.
func TestARefusedInitialQueryIsRepeated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := 0
		s, _ := connected(t, SessionConfig{SendTimeout: time.Second}, func(base func(*Message) []*Message) func(*Message) []*Message {
			return func(m *Message) []*Message {
				if m.Resource != "/ro/allMandatoryValues" {
					return base(m)
				}
				asked++
				if asked < 3 {
					code := 500
					return []*Message{{SID: m.SID, MsgID: m.MsgID, Resource: m.Resource, Action: ActionResponse, Code: &code}}
				}
				return []*Message{{
					SID: m.SID, MsgID: m.MsgID, Resource: m.Resource, Action: ActionResponse,
					Data: []map[string]any{{"uid": 7, "value": 1}},
				}}
			}
		})
		defer s.teardownCurrent()
		got := make(chan *Message, 4)
		if err := s.PostConnectInit(t.Context(), func(m *Message) {
			if m.Resource == "/ro/allMandatoryValues" {
				got <- m
			}
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(got) != 1 || asked != 3 {
			t.Errorf("%d answers after %d queries within a minute, want the values at the third query and no more", len(got), asked)
		}
	})
}

// A `set` that arrives while the handshake runs is refused: it would go out with
// the message number of a handshake request. Bite: drop the check.
func TestNoWriteDuringTheHandshake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sock := newScriptedSocket(func() []*Message { return nil }, nil)
		s := NewSession(sock, SessionConfig{HandshakeTimeout: time.Minute, SendTimeout: time.Second})
		go func() { _ = s.Connect(t.Context()) }()
		synctest.Wait()
		if _, err := s.WriteValues(t.Context(), nil); !IsNotConnected(err) {
			t.Errorf("write during the handshake: %v, want not connected", err)
		}
		if sent := sock.sentResources(); len(sent) != 0 {
			t.Errorf("sent %v", sent)
		}
		s.teardownCurrent()
		synctest.Wait()
	})
}
