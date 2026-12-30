// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"errors"
	"strconv"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"
)

// The session's failures a diagnostic report tells apart. Their texts are
// the ones the session has always logged.
var (
	// ErrHandshakeTimeout: the appliance accepted the connection, and did
	// not open the WebSocket or sent no /ei/initialValues within the
	// handshake timeout (docs/01-protocol.md §6.1).
	ErrHandshakeTimeout = errors.New("homeconnect: handshake timeout awaiting initialValues")
	// ErrConnectionClosed: the connection ended while a request waited for
	// its response.
	ErrConnectionClosed = errors.New("homeconnect: connection closed awaiting response")
	// ErrResponseTimeout: a request got no response within the send
	// timeout; the error names the resource and msgID.
	ErrResponseTimeout = errors.New("homeconnect: response timeout")
)

// reasonNotConnected is the CryptoError reason of a send or receive on a
// socket that is not connected.
const reasonNotConnected = "not connected"

// IsNotConnected reports whether err is a send or receive on a socket that
// is not connected (the appliance is offline), as opposed to a crypto
// failure on a live stream.
func IsNotConnected(err error) bool {
	ce, ok := errors.AsType[*CryptoError](err)
	return ok && ce.Reason == reasonNotConnected
}

// exchange is the header of one request/response for a diagnostic report:
// resource, action, msgID and the response code, never the data (a write
// carries the user's value, the authentication a nonce).
func exchange(req, resp *Message, err error, start time.Time) diagreport.Message {
	m := diagreport.Message{
		At:         start,
		Direction:  "out",
		Channel:    "websocket",
		Method:     string(req.Action),
		Resource:   req.Resource,
		DurationMS: time.Since(start).Milliseconds(),
		Note:       "msgID " + strconv.Itoa(req.MsgID),
	}
	switch {
	case resp != nil && resp.Code != nil:
		m.Status = strconv.Itoa(*resp.Code) + " " + CodeName(*resp.Code)
	case err != nil:
		m.Status = "error"
		m.Note += ": " + err.Error()
	case resp != nil:
		m.Status = "ok"
	}
	return m
}
