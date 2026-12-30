// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// closeLimit bounds an orderly close: the time the WebSocket library itself
// gives the sending of a close frame.
const closeLimit = 5 * time.Second

// wsLink is an open WebSocket and the connection it runs on. Its end never
// depends on the peer: the library's Close reads on until the peer's close
// frame, without a limit for the content of a frame the peer has announced.
type wsLink struct {
	ws  *websocket.Conn
	raw net.Conn
	// failed is set once the stream is of no more use, so there is nothing
	// to say goodbye to.
	failed     atomic.Bool
	closeLimit time.Duration
}

func newWSLink(ws *websocket.Conn, raw net.Conn) *wsLink {
	ws.SetReadLimit(readLimit)
	return &wsLink{ws: ws, raw: raw, closeLimit: closeLimit}
}

// receive reads one frame of the type the transport uses. decode turns it into
// the message. After an error of either the link is only good for close.
func (l *wsLink) receive(ctx context.Context, want websocket.MessageType, decode func([]byte) ([]byte, error)) (string, error) {
	typ, data, err := l.ws.Read(ctx)
	switch {
	case err != nil:
		err = fmt.Errorf("homeconnect: read: %w", err)
	case typ != want:
		err = cryptoErrf("unexpected frame type (%v)", typ)
	default:
		data, err = decode(data)
	}
	if err != nil {
		l.failed.Store(true)
		return "", err
	}
	return string(data), nil
}

// close ends the connection: at once after a failed read or check, else it
// tries to send a close frame and is over within closeLimit. A read that was
// cancelled just before has the library close the connection by itself.
func (l *wsLink) close() error {
	if l.failed.Load() {
		return l.ws.CloseNow()
	}
	// CloseNow does not end a Close that already runs; closing the connection
	// below does.
	limit := time.AfterFunc(l.closeLimit, func() { _ = l.raw.Close() })
	defer limit.Stop()
	return l.ws.Close(websocket.StatusNormalClosure, "")
}
