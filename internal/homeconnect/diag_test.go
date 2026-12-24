// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"
)

// The handshake's exchanges reach the recorder the context carries, at
// header level: resource, action, status — no data.
func TestSessionRecordsExchanges(t *testing.T) {
	st, err := diagreport.Open(diagreport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rec := st.Begin(diagreport.KindConnection, diagreport.Begin{Subject: "d", KeepLog: true})
	onConnect, responder := applianceScript(1, []map[string]any{{"service": "ci", "version": 1}})
	s := newTestSession(t, newScriptedSocket(onConnect, responder))
	if err := s.Connect(rec.Context(t.Context())); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close() }()
	r := rec.Finish(nil)
	resources := make([]string, 0, len(r.Messages))
	for _, m := range r.Messages {
		resources = append(resources, m.Resource)
		if m.Channel != "websocket" || m.Direction != "out" || m.Status == "" || m.Method == "" {
			t.Errorf("message %+v", m)
		}
	}
	if !contains(resources, "/ci/services") || !contains(resources, "/ci/authentication") {
		t.Fatalf("resources %v", resources)
	}
	for _, m := range r.Messages {
		if strings.Contains(m.Note, "nonce") {
			t.Errorf("a message carries data: %+v", m)
		}
	}
}

func TestExchangeStatus(t *testing.T) {
	req := &Message{Resource: "/ro/values", Action: ActionPost, MsgID: 7}
	code := 541
	if m := exchange(req, &Message{Code: &code}, &CodeResponseError{Code: 541}, time.Now()); m.Status != "541 ProcessStateNotCompliant" {
		t.Errorf("code status %q", m.Status)
	}
	if m := exchange(req, nil, ErrConnectionClosed, time.Now()); m.Status != "error" || !strings.Contains(m.Note, "msgID 7") {
		t.Errorf("error message %+v", m)
	}
	if m := exchange(req, &Message{}, nil, time.Now()); m.Status != "ok" {
		t.Errorf("ok status %q", m.Status)
	}
}

func TestSentinels(t *testing.T) {
	sock := newScriptedSocket(func() []*Message { return nil }, func(*Message) []*Message { return nil })
	s := NewSession(sock, SessionConfig{HandshakeTimeout: 50 * time.Millisecond, SendTimeout: time.Second})
	if err := s.Connect(t.Context()); !errors.Is(err, ErrHandshakeTimeout) {
		t.Fatalf("handshake: %v", err)
	}
	if !IsNotConnected(cryptoErrf(reasonNotConnected)) || IsNotConnected(cryptoErrf("hmac")) || IsNotConnected(errors.New("x")) {
		t.Error("IsNotConnected")
	}
}

// The Attempt hook wraps every attempt and sees its result.
func TestManagerAttemptHook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fail := errors.New("offline")
		calls := 0
		conn := &fakeConn{connectFn: func() error {
			calls++
			if calls == 1 {
				return fail
			}
			return nil
		}}
		var results []error
		m := NewManager(conn, ReconnectConfig{
			InitialBackoff: time.Second,
			Attempt: func(ctx context.Context) (context.Context, func(error)) {
				return ctx, func(err error) { results = append(results, err) }
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { _ = m.Run(ctx); close(done) }()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		cancel()
		<-done
		if len(results) != 2 || !errors.Is(results[0], fail) || results[1] != nil {
			t.Fatalf("results %v", results)
		}
	})
}
