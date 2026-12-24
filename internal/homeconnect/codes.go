// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"fmt"
	"net/http"
	"strings"
)

// The response codes of an appliance (docs/01-protocol.md §9) have three
// parts: an extract of the HTTP status codes, a block of six refusals that
// each exist for an access, for a write and for a read, and single refusals.
// The names appear in error texts, logs and diagnostic reports.

// httpCodes are the HTTP status codes in use, with the name where it is not
// the one of the HTTP registry.
var httpCodes = map[int]string{
	http.StatusOK: "", http.StatusAccepted: "",

	http.StatusBadRequest: "", http.StatusForbidden: "", http.StatusNotFound: "",
	http.StatusMethodNotAllowed: "", http.StatusTooManyRequests: "",
	http.StatusRequestEntityTooLarge: "RequestEntityTooLong",
	http.StatusRequestURITooLong:     "RequestUriTooLong",

	http.StatusInternalServerError: "", http.StatusNotImplemented: "", http.StatusBadGateway: "",
	http.StatusServiceUnavailable: "", http.StatusGatewayTimeout: "",
	http.StatusInsufficientStorage: "InsufficientMemory",
}

// The block of refusals: firstRefusal is the code of refusals[0] for an
// access of any kind; a write is one above, a read two, and the next refusal
// three.
const firstRefusal = 512

var (
	refusals = [...]string{"UnknownUID", "Busy", "NoAccess", "NoAccessByList", "NotAvailable", "NotAvailableByList"}
	accesses = [...]string{"", "WriteRequest", "ReadRequest"}
)

// singleCodes are the refusals outside the block, by what refuses.
var singleCodes = map[int]string{
	// the request itself
	530: "NoExecution", 535: "CmdViolation", 536: "InvalidFormat",
	531: "ValueOutOfRange", 532: "InvalidUIDValue",
	533: "Incomplete", 534: "Inconsistent",
	// what the user allows at the appliance
	537: "RemoteControlNotActive", 538: "RemoteStartNotActive", 539: "LockedByLocalControl",
	// the state of the appliance or of its program
	540: "DeviceStateNotCompliant", 541: "ProcessStateNotCompliant",
	// a connection the appliance needs for it
	542: "BackendNotConnected", 543: "EnergyManagementNotConnected", 544: "NotInLocalWiFi",
}

// CodeName returns the symbolic name for a response code, or "Unknown".
func CodeName(code int) string {
	if name, ok := httpCodes[code]; ok {
		if name == "" {
			name = strings.ReplaceAll(http.StatusText(code), " ", "")
		}
		return name
	}
	if at := code - firstRefusal; at >= 0 && at < len(refusals)*len(accesses) {
		return accesses[at%len(accesses)] + refusals[at/len(accesses)]
	}
	if name, ok := singleCodes[code]; ok {
		return name
	}
	return "Unknown"
}

// CodeResponseError is returned when an appliance answers a request with a
// non-nil error code (docs/01-protocol.md §6.5, §9).
type CodeResponseError struct {
	Code     int
	Resource string
}

// Error implements error.
func (e *CodeResponseError) Error() string {
	return fmt.Sprintf("homeconnect: %s -> code %d (%s)", e.Resource, e.Code, CodeName(e.Code))
}

// codeError builds a *CodeResponseError from a message, or nil when the
// response carries no error code.
func codeError(m *Message) error {
	if m.Code == nil {
		return nil
	}
	return &CodeResponseError{Code: *m.Code, Resource: m.Resource}
}
