// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package diag

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/SukramJ/go-bridgeui/diagreport"
	"sukramj.dev/go-mqtt"
	"sukramj.dev/go-mqtt/protocol"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// The step names of the start report; Classify reads which one failed.
const (
	StepConfig  = "config"
	StepDevices = "devices"
	StepMapping = "mapping"
	StepMQTT    = "mqtt"
	// StepConnect is the one step of a connection report.
	StepConnect = "connect"
)

// Classify reads the start and connection failures of this bridge into its
// codes and the common ones. It does not know the command path's
// sentinels; the bridge package classifies those.
func Classify(r *diagreport.Report, err error) (diagreport.Code, []string, bool) {
	if err == nil {
		return "", nil, false
	}
	failed := failedStep(r)
	switch r.Kind {
	case diagreport.KindStartup:
		switch failed {
		case StepConfig:
			return diagreport.CodeConfigInvalid, configEvidence(err), true
		case StepDevices:
			if code, ok := profileCode(err); ok {
				return code, []string{err.Error()}, true
			}
			return diagreport.CodeConfigInvalid, []string{"devices.yaml: " + err.Error()}, true
		case StepMQTT:
			return mqttCode(err)
		}
	case diagreport.KindConnection:
		return connectionCode(err)
	case diagreport.KindCommand, diagreport.KindDiscovery, diagreport.KindDevice, diagreport.KindRecording:
		// The bridge package classifies commands; the rest are the
		// built-in rules'.
	}
	return "", nil, false
}

// CheckAppliance is the start report's finding for an entry of devices.yaml the
// bridge runs without.
const CheckAppliance = "appliance"

// failedStep names the last failed step of r, "" when none failed.
func failedStep(r *diagreport.Report) string {
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if r.Steps[i].Result == diagreport.StepFailed {
			return r.Steps[i].Name
		}
	}
	return ""
}

func configEvidence(err error) []string {
	if ve, ok := errors.AsType[*config.ValidationError](err); ok {
		return append([]string(nil), ve.Issues...)
	}
	return []string{err.Error()}
}

func profileCode(err error) (diagreport.Code, bool) {
	switch {
	case errors.Is(err, profile.ErrApplianceNotInProfile):
		return CodeApplianceNotInProfile, true
	case errors.Is(err, profile.ErrInvalidProfile), errors.Is(err, profile.ErrParser):
		return CodeProfileInvalid, true
	}
	return "", false
}

// mqttCode classifies a failed broker connection.
func mqttCode(err error) (diagreport.Code, []string, bool) {
	if re, ok := errors.AsType[*mqtt.ReasonError](err); ok {
		ev := []string{"broker reason code 0x" + strconv.FormatUint(uint64(re.Code), 16) + " " + re.Code.String()}
		if re.Code == protocol.NotAuthorized || re.Code == protocol.BadUserNameOrPassword {
			return diagreport.CodeMQTTAuthRefused, ev, true
		}
		return diagreport.CodeInternal, ev, true
	}
	if isTLS(err) {
		return diagreport.CodeMQTTTLS, []string{err.Error()}, true
	}
	if isNet(err) {
		return diagreport.CodeMQTTUnreachable, []string{err.Error()}, true
	}
	return "", nil, false
}

func isTLS(err error) bool {
	if errors.Is(err, mqtt.ErrInvalidCAFile) {
		return true
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return true
	}
	if _, ok := errors.AsType[tls.AlertError](err); ok {
		return true
	}
	_, ok := errors.AsType[tls.RecordHeaderError](err)
	return ok
}

func isNet(err error) bool {
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	return errors.Is(err, os.ErrDeadlineExceeded)
}

// connectionCode classifies a failed connect attempt to an appliance.
// The order matters: a crypto error on a socket that is not connected is
// the appliance being away, not a key mismatch.
func connectionCode(err error) (diagreport.Code, []string, bool) {
	ev := []string{err.Error()}
	if ce, ok := errors.AsType[*homeconnect.CodeResponseError](err); ok && ce.Code == 403 && ce.Resource == "/ci/services" {
		return CodeServicesForbidden, ev, true
	}
	switch {
	case errors.Is(err, homeconnect.ErrTLSPSKUnsupported):
		return CodeTLSPSKUnsupported, ev, true
	case homeconnect.IsNotConnected(err):
		return CodeDeviceUnreachable, ev, true
	case homeconnect.IsCryptoError(err):
		return CodeCryptoDesync, ev, true
	case errors.Is(err, homeconnect.ErrHandshakeTimeout):
		return CodeInitTimeout, ev, true
	case errors.Is(err, homeconnect.ErrConnectionClosed):
		return CodeDeviceClosed, ev, true
	case errors.Is(err, homeconnect.ErrResponseTimeout):
		return CodeResponseTimeout, ev, true
	case isNet(err), errors.Is(err, context.DeadlineExceeded):
		return CodeDeviceUnreachable, ev, true
	}
	return "", nil, false
}

// Describe adds the typed fields of this bridge's errors to a step's
// error: the appliance's response code, the broker's reason code, the
// crypto failure's reason, the network operation.
func Describe(err error) *diagreport.StepError {
	if ce, ok := errors.AsType[*homeconnect.CodeResponseError](err); ok {
		return &diagreport.StepError{
			Class: "CodeResponseError", Status: strconv.Itoa(ce.Code) + " " + homeconnect.CodeName(ce.Code),
			Code: ce.Resource, Message: err.Error(),
		}
	}
	if re, ok := errors.AsType[*mqtt.ReasonError](err); ok {
		return &diagreport.StepError{
			Class: "ReasonError", Status: fmt.Sprintf("0x%02x %s", byte(re.Code), re.Code), Code: re.Packet, Message: err.Error(),
		}
	}
	if ce, ok := errors.AsType[*homeconnect.CryptoError](err); ok {
		return &diagreport.StepError{Class: "CryptoError", Code: ce.Reason, Message: err.Error()}
	}
	if oe, ok := errors.AsType[*net.OpError](err); ok {
		return &diagreport.StepError{Class: "net.OpError", Code: oe.Op, Message: err.Error()}
	}
	return nil
}
