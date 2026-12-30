// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// ConnectionType selects the transport, derived from the profile's
// connectionType field (docs/03-profile-format.md §3).
type ConnectionType string

// Connection types.
const (
	ConnectionAES ConnectionType = "AES"
	ConnectionTLS ConnectionType = "TLS"
)

// wsPath is the fixed WebSocket endpoint path on every appliance.
const wsPath = "/homeconnect"

// readLimit caps a single inbound frame. Appliance messages are small
// JSON blobs; this only guards against a misbehaving peer.
const readLimit = 1 << 20 // 1 MiB

// Socket is the transport contract the session layer talks to. Both the
// AES and TLS-PSK transports satisfy it; Send/Receive exchange already
// decoded UTF-8 message text.
type Socket interface {
	Connect(ctx context.Context) error
	Send(ctx context.Context, message string) error
	Receive(ctx context.Context) (string, error)
	Ping(ctx context.Context) error
	Close() error
}

// applianceURL builds the WebSocket URL for host. An IPv6 literal may be
// given with or without brackets and gets them once; a link-local zone id
// is percent-encoded per RFC 6874.
func applianceURL(host string, secure bool) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", cryptoErrf("empty host")
	}
	scheme, port := "ws", "80"
	if secure {
		scheme, port = "wss", "443"
	}
	h := host
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if strings.Contains(h, ":") { // IPv6 literal
		if i := strings.IndexByte(h, '%'); i >= 0 {
			h = h[:i] + "%25" + h[i+1:] // zone id
		}
		h = "[" + h + "]"
	}
	return fmt.Sprintf("%s://%s:%s%s", scheme, h, port, wsPath), nil
}

// AESSocket is the ws://host:80 transport with app-layer AES-CBC + HMAC
// crypto, per docs/01-protocol.md §1/§3.
type AESSocket struct {
	url    string
	crypto *AESCrypto

	// sendMu orders Encrypt with the wire write: the TX chain (CBC IV +
	// rolling HMAC, docs/01-protocol.md §3.2/§3.3) must advance in the
	// exact order frames hit the wire, or the peer desyncs fatally.
	sendMu sync.Mutex

	mu   sync.Mutex
	conn *websocket.Conn
}

var _ Socket = (*AESSocket)(nil)

// NewAESSocket builds an AES transport for host using the given psk/iv.
func NewAESSocket(host string, psk, iv []byte) (*AESSocket, error) {
	u, err := applianceURL(host, false)
	if err != nil {
		return nil, err
	}
	crypto, err := NewAESCrypto(psk, iv)
	if err != nil {
		return nil, err
	}
	return &AESSocket{url: u, crypto: crypto}, nil
}

// Connect dials the WebSocket and resets the crypto chains so a reconnect
// always starts from the static iv with zeroed HMAC chains.
func (s *AESSocket) Connect(ctx context.Context) error {
	conn, err := dialAES(ctx, s.url)
	if err != nil {
		return fmt.Errorf("homeconnect: dial %s: %w", s.url, err)
	}
	// Chain reset and conn swap happen atomically w.r.t. Send (same lock),
	// so an in-flight Send can never advance the fresh chain for a frame
	// aimed at the stale connection.
	s.sendMu.Lock()
	s.crypto.Reset()
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	s.sendMu.Unlock()
	return nil
}

// dialAES connects and upgrades. A connection that was accepted and not
// upgraded before ctx expires is an ErrHandshakeTimeout.
func dialAES(ctx context.Context, url string) (*websocket.Conn, error) {
	var accepted atomic.Bool
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second} // as http.DefaultTransport
	transport := &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		DisableKeepAlives: true, // it serves this one connection
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dialer.DialContext(ctx, network, addr)
			if err == nil {
				accepted.Store(true)
			}
			return c, err
		},
	}
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if accepted.Load() {
			err = attemptErr(ctx, err)
		}
		return nil, err
	}
	conn.SetReadLimit(readLimit)
	return conn, nil
}

// attemptErr is the reason an attempt failed after the appliance had accepted
// the connection: the end of ctx where that is what stopped it, else err.
func attemptErr(ctx context.Context, err error) error {
	switch cause := ctx.Err(); {
	case cause == nil:
		return err
	case errors.Is(cause, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrHandshakeTimeout, cause)
	default:
		return cause
	}
}

func (s *AESSocket) currentConn() (*websocket.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return nil, cryptoErrf(reasonNotConnected)
	}
	return s.conn, nil
}

// Send encrypts message and writes it as a binary frame. Conn capture,
// Encrypt and Write all happen under one lock so concurrent sends (or a
// send racing a reconnect's chain reset) cannot put frames on the wire in
// a different order than the crypto chain advanced.
func (s *AESSocket) Send(ctx context.Context, message string) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	conn, err := s.currentConn()
	if err != nil {
		return err
	}
	frame, err := s.crypto.Encrypt([]byte(message))
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageBinary, frame)
}

// Receive reads one frame and decrypts it. A non-binary frame is treated
// as a fatal desync (CryptoError) so the caller reconnects rather than
// reading on a chain that can no longer line up (docs/01 §3.4).
func (s *AESSocket) Receive(ctx context.Context) (string, error) {
	conn, err := s.currentConn()
	if err != nil {
		return "", err
	}
	typ, data, err := conn.Read(ctx)
	if err != nil {
		return "", fmt.Errorf("homeconnect: read: %w", err)
	}
	if typ != websocket.MessageBinary {
		return "", cryptoErrf("non-binary frame (%v)", typ)
	}
	plain, err := s.crypto.Decrypt(data)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Ping sends a WebSocket ping and waits for the pong, the heartbeat used
// to detect a dead peer (docs/01 §1). The pong is processed by the
// connection's read path, so a Receive loop must be running concurrently
// (as it always is in the session layer) for Ping to complete.
func (s *AESSocket) Ping(ctx context.Context) error {
	conn, err := s.currentConn()
	if err != nil {
		return err
	}
	return conn.Ping(ctx)
}

// Close tears down the WebSocket.
func (s *AESSocket) Close() error {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close(websocket.StatusNormalClosure, "")
}
