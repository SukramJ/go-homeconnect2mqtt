// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

//go:build tlspsk

package homeconnect

import (
	"context"
	"errors"
	"testing"
	"time"
)

// In the cgo `tlspsk` build the OpenSSL transport is wired in at init, so
// Connect must attempt a real dial rather than returning ErrTLSPSKUnsupported.
// Pointed at a closed port it fails with a dial error — proof the override is
// live (a full handshake is exercised by hc-util against real hardware).
func TestTLSSocketWiredInTLSPSKBuild(t *testing.T) {
	s, err := NewTLSSocket("127.0.0.1", testPSK) // nothing listening on :443
	if err != nil {
		t.Fatalf("NewTLSSocket: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.Connect(ctx); err == nil {
		_ = s.Close()
		t.Fatal("Connect to a closed port unexpectedly succeeded")
	} else if errors.Is(err, ErrTLSPSKUnsupported) {
		t.Error("tlspsk build still returns ErrTLSPSKUnsupported; init() override not active")
	}
}

// TestTLSHandshakeEndsWithItsContext: a peer that accepts the connection and
// stays silent holds up the handshake only as long as the context lasts.
func TestTLSHandshakeEndsWithItsContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{"cancelled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(50*time.Millisecond, cancel)
			return ctx, cancel
		}, context.Canceled},
		{"expired", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 50*time.Millisecond)
		}, ErrHandshakeTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := tc.ctx()
			defer cancel()
			err := returnsPromptly(t, "dialSSLPSK", func() error {
				_, err := dialSSLPSK(ctx, silentListener(t), testPSK)
				return err
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("dialSSLPSK = %v, want %v", err, tc.want)
			}
		})
	}
}
