// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// scriptedSocket is a message-level fake Socket: it plays the appliance
// side by enqueuing server frames on connect and reacting to each client
// message via responder.
type scriptedSocket struct {
	onConnect func() []*Message
	responder func(*Message) []*Message

	inbound chan string
	done    chan struct{}

	mu     sync.Mutex
	sent   []*Message
	raw    []string
	pingFn func(context.Context) error
}

func newScriptedSocket(onConnect func() []*Message, responder func(*Message) []*Message) *scriptedSocket {
	return &scriptedSocket{
		onConnect: onConnect,
		responder: responder,
		inbound:   make(chan string, 64),
		done:      make(chan struct{}),
	}
}

func (f *scriptedSocket) enqueue(msgs []*Message) {
	for _, m := range msgs {
		b, _ := m.Encode()
		f.inbound <- string(b)
	}
}

func (f *scriptedSocket) Connect(_ context.Context) error {
	// Like a real dial, a reconnect yields a fresh, open connection.
	f.mu.Lock()
	select {
	case <-f.done:
		f.done = make(chan struct{})
	default:
	}
	onConnect := f.onConnect
	f.mu.Unlock()
	if onConnect != nil {
		f.enqueue(onConnect())
	}
	return nil
}

func (f *scriptedSocket) Send(_ context.Context, message string) error {
	msg, err := DecodeMessage([]byte(message))
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.sent = append(f.sent, msg)
	f.raw = append(f.raw, message)
	responder := f.responder
	f.mu.Unlock()
	if responder != nil {
		f.enqueue(responder(msg))
	}
	return nil
}

func (f *scriptedSocket) Receive(ctx context.Context) (string, error) {
	f.mu.Lock()
	done := f.done
	f.mu.Unlock()
	select {
	case t := <-f.inbound:
		return t, nil
	case <-done:
		return "", errors.New("socket closed")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (f *scriptedSocket) Ping(ctx context.Context) error {
	f.mu.Lock()
	fn := f.pingFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

func (f *scriptedSocket) setPing(fn func(context.Context) error) {
	f.mu.Lock()
	f.pingFn = fn
	f.mu.Unlock()
}

func (f *scriptedSocket) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

func (f *scriptedSocket) sentResources() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.sent))
	for i, m := range f.sent {
		out[i] = m.Resource
	}
	return out
}

// rawFrame returns the first frame sent for resource exactly as it went on
// the wire.
func (f *scriptedSocket) rawFrame(resource string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, m := range f.sent {
		if m.Resource == resource {
			return f.raw[i]
		}
	}
	return ""
}

func respondOK(req *Message, data []map[string]any) *Message {
	return &Message{SID: req.SID, MsgID: req.MsgID, Resource: req.Resource, Version: req.Version, Action: ActionResponse, Data: data}
}

// applianceScript builds a server that completes the handshake. ciVersion
// controls whether the authentication branch is exercised; services lists
// the advertised services.
func applianceScript(ciVersion int, services []map[string]any) (onConnect func() []*Message, responder func(*Message) []*Message) {
	onConnect = func() []*Message {
		return []*Message{{
			SID: 42, MsgID: 1000, Resource: "/ei/initialValues", Version: 2, Action: ActionPost,
			Data: []map[string]any{{"edMsgID": 500}},
		}}
	}
	responder = func(req *Message) []*Message {
		switch req.Resource {
		case "/ei/initialValues":
			return nil // client RESPONSE, no reply
		case "/ci/services":
			return []*Message{respondOK(req, services)}
		case "/ci/authentication":
			return []*Message{respondOK(req, []map[string]any{{"nonce": "server-nonce"}})}
		case "/ci/info", "/iz/info", "/ni/info":
			return []*Message{respondOK(req, []map[string]any{{"deviceID": "X"}})}
		case "/ro/allDescriptionChanges", "/ro/allMandatoryValues":
			return []*Message{respondOK(req, []map[string]any{{"uid": 4133, "value": 1}})}
		default:
			return nil
		}
	}
	_ = ciVersion
	return onConnect, responder
}

func newTestSession(t *testing.T, sock Socket) *Session {
	t.Helper()
	return NewSession(sock, SessionConfig{
		AppName:          "test-app",
		AppID:            "DEADBEEF",
		SendTimeout:      2 * time.Second,
		HandshakeTimeout: 2 * time.Second,
	})
}

func TestHandshakeCIv1(t *testing.T) {
	services := []map[string]any{
		{"service": "ci", "version": 1},
		{"service": "ro", "version": 1},
		{"service": "ni", "version": 1},
	}
	onConnect, responder := applianceScript(1, services)
	sock := newScriptedSocket(onConnect, responder)
	s := newTestSession(t, sock)

	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()

	if v, _ := s.ServiceVersion("ci"); v != 1 {
		t.Errorf("ci version = %d, want 1", v)
	}
	s.mu.Lock()
	sid := s.sID
	s.mu.Unlock()
	if sid != 42 {
		t.Errorf("sID = %d, want 42", sid)
	}

	res := sock.sentResources()
	// ci v1 must exercise authentication + ci/info.
	if !contains(res, "/ci/authentication") || !contains(res, "/ci/info") {
		t.Errorf("ci<3 path not taken: %v", res)
	}
	if !contains(res, "/ni/info") {
		t.Errorf("ni/info not requested: %v", res)
	}
}

func TestHandshakeCIv3SkipsAuth(t *testing.T) {
	services := []map[string]any{
		{"service": "ci", "version": 3},
		{"service": "ro", "version": 1},
	}
	onConnect, responder := applianceScript(3, services)
	sock := newScriptedSocket(onConnect, responder)
	s := newTestSession(t, sock)

	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()

	if contains(sock.sentResources(), "/ci/authentication") {
		t.Errorf("ci>=3 must skip authentication: %v", sock.sentResources())
	}
}

func TestPostConnectInitTolerates500(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, base := applianceScript(3, services)
	responder := func(req *Message) []*Message {
		if req.Resource == "/ro/allMandatoryValues" {
			code := 500
			return []*Message{{SID: req.SID, MsgID: req.MsgID, Resource: req.Resource, Action: ActionResponse, Code: &code}}
		}
		return base(req)
	}
	sock := newScriptedSocket(onConnect, responder)
	s := newTestSession(t, sock)
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()

	var applied []string
	if err := s.PostConnectInit(t.Context(), func(m *Message) { applied = append(applied, m.Resource) }); err != nil {
		t.Fatalf("PostConnectInit must tolerate 500, got %v", err)
	}
	if len(applied) != 1 || applied[0] != "/ro/allDescriptionChanges" {
		t.Errorf("applied %v, want the description changes and nothing of the refused request", applied)
	}
}

func TestSendSyncTimeout(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, base := applianceScript(3, services)
	responder := func(req *Message) []*Message {
		if req.Resource == "/ro/values" {
			return nil // never answer
		}
		return base(req)
	}
	sock := newScriptedSocket(onConnect, responder)
	s := NewSession(sock, SessionConfig{SendTimeout: 150 * time.Millisecond, HandshakeTimeout: 2 * time.Second})
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()

	_, err := s.sendSync(t.Context(), &Message{Resource: "/ro/values", Action: ActionGet})
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestNotifyRouting(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, responder := applianceScript(3, services)
	sock := newScriptedSocket(onConnect, responder)
	s := newTestSession(t, sock)

	got := make(chan *Message, 1)
	s.OnNotify(func(m *Message) {
		if m.Resource == "/ro/values" {
			got <- m
		}
	})
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()

	// Server pushes an unsolicited NOTIFY.
	sock.enqueue([]*Message{{Resource: "/ro/values", Action: ActionNotify, Data: []map[string]any{{"uid": 1, "value": 7}}}})
	select {
	case m := <-got:
		if m.Data[0]["value"].(float64) != 7 {
			t.Errorf("notify value = %v", m.Data[0]["value"])
		}
	case <-time.After(time.Second):
		t.Fatal("notify not routed to handler")
	}
}

func TestHandshakeTimeoutNoInitialValues(t *testing.T) {
	sock := newScriptedSocket(func() []*Message { return nil }, func(*Message) []*Message { return nil })
	s := NewSession(sock, SessionConfig{HandshakeTimeout: 120 * time.Millisecond, SendTimeout: time.Second})
	err := s.Connect(t.Context())
	if err == nil {
		t.Fatal("expected handshake timeout")
	}
}

// A failed handshake must not leave a socket or receive loop behind
// (docs/05-resilience.md: per-device isolation, no leaks across retries).
func TestConnectFailureClosesSocket(t *testing.T) {
	sock := newScriptedSocket(func() []*Message { return nil }, nil)
	s := NewSession(sock, SessionConfig{HandshakeTimeout: 100 * time.Millisecond, SendTimeout: time.Second})
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("expected handshake failure")
	}
	select {
	case <-sock.done:
	default:
		t.Error("socket not closed after failed connect")
	}
}

// The receive loop must outlive the connect context: the reconnect
// manager's connectOnce cancels its timeout context right after a
// successful Connect, which must not tear down the fresh connection.
func TestReceiveLoopSurvivesConnectCtxCancel(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, responder := applianceScript(3, services)
	sock := newScriptedSocket(onConnect, responder)
	s := newTestSession(t, sock)

	got := make(chan *Message, 1)
	s.OnNotify(func(m *Message) {
		if m.Resource == "/ro/values" {
			got <- m
		}
	})

	ctx, cancel := context.WithCancel(t.Context())
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()
	cancel() // what connectOnce's deferred cancel does after success

	sock.enqueue([]*Message{{Resource: "/ro/values", Action: ActionNotify, Data: []map[string]any{{"uid": 1, "value": 7}}}})
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("receive loop died with the connect context")
	}
	select {
	case <-s.Disconnected():
		t.Fatal("connection dropped by connect ctx cancel")
	default:
	}
}

// heartbeatSession builds a connected session whose heartbeat fires only
// when the test sends on the returned tick channel (fixed clock per the
// project test conventions; the interval itself is inert).
func heartbeatSession(t *testing.T, sock *scriptedSocket) (s *Session, ticks chan time.Time) {
	t.Helper()
	ticks = make(chan time.Time)
	s = NewSession(sock, SessionConfig{
		SendTimeout:      2 * time.Second,
		HandshakeTimeout: 2 * time.Second,
		Heartbeat:        time.Hour,
		heartbeatTick: func(time.Duration) (<-chan time.Time, func()) {
			return ticks, func() {}
		},
	})
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, ticks
}

// A failed heartbeat ping must drop the connection so the reconnect
// manager reacts (docs/01-protocol.md §1).
func TestHeartbeatDropsOnPingFailure(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, responder := applianceScript(3, services)
	sock := newScriptedSocket(onConnect, responder)
	sock.setPing(func(context.Context) error { return errors.New("peer dead") })
	s, ticks := heartbeatSession(t, sock)

	ticks <- time.Time{} // one heartbeat tick -> failing ping
	select {
	case <-s.Disconnected():
	case <-time.After(2 * time.Second):
		t.Fatal("failed ping did not drop the connection")
	}
}

// A healthy heartbeat must not disturb the connection.
func TestHeartbeatKeepsHealthyConnection(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, responder := applianceScript(3, services)
	sock := newScriptedSocket(onConnect, responder)
	pinged := make(chan struct{}, 8)
	sock.setPing(func(context.Context) error {
		pinged <- struct{}{}
		return nil
	})
	s, ticks := heartbeatSession(t, sock)

	for range 3 {
		ticks <- time.Time{}
		select {
		case <-pinged:
		case <-time.After(2 * time.Second):
			t.Fatal("heartbeat tick did not trigger a ping")
		}
	}
	select {
	case <-s.Disconnected():
		t.Fatal("healthy heartbeat dropped the connection")
	default:
	}
}

// Reconnecting on a session whose previous attempt failed must not leave
// two receive loops running (the old loop raced the new connection's
// state before per-connection state existed).
func TestReconnectAfterFailedAttempt(t *testing.T) {
	services := []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}}
	onConnect, responder := applianceScript(3, services)
	sock := newScriptedSocket(func() []*Message { return nil }, nil)
	s := NewSession(sock, SessionConfig{HandshakeTimeout: 80 * time.Millisecond, SendTimeout: time.Second})
	if err := s.Connect(t.Context()); err == nil {
		t.Fatal("expected first attempt to fail")
	}

	// Second attempt on a fresh socket script succeeds.
	sock2 := newScriptedSocket(onConnect, responder)
	s2 := NewSession(sock2, SessionConfig{HandshakeTimeout: 2 * time.Second, SendTimeout: time.Second})
	if err := s2.Connect(t.Context()); err != nil {
		t.Fatalf("second Connect: %v", err)
	}
	defer func() { _ = s2.Close() }()

	// Same-session retry: the failed session reconnects once its socket
	// script can complete the handshake.
	sock.mu.Lock()
	sock.onConnect = onConnect
	sock.responder = responder
	sock.mu.Unlock()
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("retry Connect: %v", err)
	}
	_ = s.Close()
}

func contains(s []string, v string) bool {
	return slices.Contains(s, v)
}

// The initialValues RESPONSE must carry its keys in the order deviceType,
// deviceName, deviceID: some firmwares parse it positionally and answer
// /ci/services with 403 otherwise (#64).
func TestHandshakeInitialValuesWireOrder(t *testing.T) {
	cases := []struct {
		name      string
		eiVersion int
		want      string
	}{
		{"ei v1 integer deviceType", 1, `"data":[{"deviceType":2,"deviceName":"test-app","deviceID":"DEADBEEF"}]`},
		{"ei v2 Application", 2, `"data":[{"deviceType":"Application","deviceName":"test-app","deviceID":"DEADBEEF"}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, responder := applianceScript(1, []map[string]any{{"service": "ci", "version": 3}})
			onConnect := func() []*Message {
				return []*Message{{
					SID: 42, MsgID: 1000, Resource: "/ei/initialValues", Version: tc.eiVersion, Action: ActionPost,
					Data: []map[string]any{{"edMsgID": 500}},
				}}
			}
			sock := newScriptedSocket(onConnect, responder)
			s := newTestSession(t, sock)
			if err := s.Connect(t.Context()); err != nil {
				t.Fatalf("Connect: %v", err)
			}
			defer func() { _ = s.Close() }()

			frame := sock.rawFrame("/ei/initialValues")
			if !strings.Contains(frame, tc.want) {
				t.Errorf("initialValues frame = %s, want data %s", frame, tc.want)
			}
			if !strings.HasPrefix(frame, `{"sID":42,"msgID":1000,"resource":"/ei/initialValues",`) {
				t.Errorf("initialValues envelope = %s", frame)
			}
		})
	}
}

// TestPostConnectInitSurvivesAPanicInApply: a payload that makes the handler
// panic costs that payload, not the connection.
func TestPostConnectInitSurvivesAPanicInApply(t *testing.T) {
	onConnect, base := applianceScript(3, []map[string]any{{"service": "ci", "version": 3}, {"service": "ro", "version": 1}})
	s := newTestSession(t, newScriptedSocket(onConnect, base))
	if err := s.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()
	if err := s.PostConnectInit(t.Context(), func(*Message) { panic("bad payload") }); err != nil {
		t.Errorf("PostConnectInit = %v, want nil", err)
	}
}
