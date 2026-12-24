// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

// Package diag is this bridge's part of the diagnostic reports
// (go-bridgeui diagreport): its codes and their guided steps, the
// classifier that reads a report's error into a code, the typed error data
// of a step, the environment every report carries, and where the reports
// are kept. notes/diagreport-facts.md names the signal behind every code.
package diag

import "github.com/SukramJ/go-bridgeui/diagreport"

// The codes of this bridge. A code once published keeps its meaning.
const (
	// CodeDeviceUnreachable: the appliance's address did not answer.
	CodeDeviceUnreachable diagreport.Code = "device-unreachable"
	// CodeTLSPSKUnsupported: a TLS appliance on the CGo-free build.
	CodeTLSPSKUnsupported diagreport.Code = "tls-psk-unsupported"
	// CodeCryptoDesync: the encrypted stream failed its check; the keys
	// do not match the appliance.
	CodeCryptoDesync diagreport.Code = "crypto-desync"
	// CodeInitTimeout: the appliance accepted the connection but did not
	// start the handshake in time.
	CodeInitTimeout diagreport.Code = "init-timeout"
	// CodeServicesForbidden: the appliance refused the service list (403).
	CodeServicesForbidden diagreport.Code = "services-forbidden"
	// CodeDeviceClosed: the appliance ended the connection mid-request.
	CodeDeviceClosed diagreport.Code = "device-closed"
	// CodeResponseTimeout: a request got no response in time.
	CodeResponseTimeout diagreport.Code = "response-timeout"
	// CodeDeviceOffline: a command found the appliance not connected.
	CodeDeviceOffline diagreport.Code = "device-offline"
	// CodeProfileInvalid: the profile file could not be read.
	CodeProfileInvalid diagreport.Code = "profile-invalid"
	// CodeApplianceNotInProfile: a device names an appliance the profile
	// does not contain.
	CodeApplianceNotInProfile diagreport.Code = "appliance-not-in-profile"
	// CodeWriteWindowClosed: the appliance refused a write in its current
	// state (541) after the retries.
	CodeWriteWindowClosed diagreport.Code = "write-window-closed"
	// CodeRemoteControlOff: remote control or remote start is off at the
	// appliance, or it is locked locally (537, 538, 539).
	CodeRemoteControlOff diagreport.Code = "remote-control-off"
	// CodeFeatureNotWritable: the feature was not writable after the
	// retries.
	CodeFeatureNotWritable diagreport.Code = "feature-not-writable"
	// CodeWriteRefused: the appliance answered a write with another error
	// code.
	CodeWriteRefused diagreport.Code = "write-refused"
)

// The guided step ids of this bridge's codes.
const (
	GuideCheckDevicePower   = "check-device-power"
	GuideCheckDeviceHost    = "check-device-host"
	GuideUseTLSPSKBuild     = "use-tlspsk-build"
	GuideReloadProfile      = "reload-profile"
	GuideRaiseHandshake     = "raise-handshake-timeout"
	GuideEnableRemote       = "enable-remote-control"
	GuideCheckProgramState  = "check-program-state"
	GuideCheckDeviceDevices = "check-devices-yaml"
	GuideWaitReconnect      = "wait-reconnect"
)

var (
	issue      = diagreport.Guide{ID: diagreport.GuideReportIssue, Text: "Open an issue with this report."}
	power      = diagreport.Guide{ID: GuideCheckDevicePower, Text: "Check that the appliance is powered and connected to your Wi-Fi (Home Connect app)."}
	host       = diagreport.Guide{ID: GuideCheckDeviceHost, Text: "Check the appliance's host in devices.yaml: a fixed IP address or a name your network resolves."}
	reload     = diagreport.Guide{ID: GuideReloadProfile, Text: "Download the profile again (hc-util / the add-on's profile_zip) and restart: the appliance's keys change when it is paired again."}
	devicesYML = diagreport.Guide{ID: GuideCheckDeviceDevices, Text: "Check devices.yaml against the profile: name, haid and description file."}
	remote     = diagreport.Guide{ID: GuideEnableRemote, Text: "Enable remote control (and remote start for programs) on the appliance; it is off while the appliance is operated locally."}
	program    = diagreport.Guide{ID: GuideCheckProgramState, Text: "Check the appliance's state: some settings can only change while it is idle, others only while a program runs."}
	reconnect  = diagreport.Guide{ID: GuideWaitReconnect, Text: "Wait for the bridge to reconnect; it retries on its own."}
)

// Catalog returns this bridge's codes; they extend the common catalog.
func Catalog() diagreport.Catalog {
	c := diagreport.Catalog{}
	for _, e := range []diagreport.Entry{
		{Code: CodeDeviceUnreachable, Responsibility: diagreport.ResponsibilityEnvironment, Summary: "The appliance could not be reached on the network.", Steps: []diagreport.Guide{power, host}},
		{Code: CodeTLSPSKUnsupported, Responsibility: diagreport.ResponsibilityUser, Summary: "This appliance needs TLS-PSK, which this build of the bridge does not include.", Steps: []diagreport.Guide{
			{ID: GuideUseTLSPSKBuild, Text: "Use the add-on or the image built with TLS-PSK (make build-tlspsk); the plain binary only speaks the AES transport."},
		}},
		{Code: CodeCryptoDesync, Responsibility: diagreport.ResponsibilityUser, Summary: "The encrypted connection failed its check: the keys do not match the appliance.", Steps: []diagreport.Guide{reload, issue}},
		{Code: CodeInitTimeout, Responsibility: diagreport.ResponsibilityDevice, Summary: "The appliance accepted the connection but did not start the handshake in time.", Steps: []diagreport.Guide{
			power,
			{ID: GuideRaiseHandshake, Text: "Raise HANDSHAKE_TIMEOUT if the appliance is slow to wake up."},
			issue,
		}},
		{Code: CodeServicesForbidden, Responsibility: diagreport.ResponsibilityBridge, Summary: "The appliance refused the bridge's request for its services (403).", Steps: []diagreport.Guide{issue}},
		{Code: CodeDeviceClosed, Responsibility: diagreport.ResponsibilityDevice, Summary: "The appliance ended the connection while a request was pending.", Steps: []diagreport.Guide{reconnect, power}},
		{Code: CodeResponseTimeout, Responsibility: diagreport.ResponsibilityDevice, Summary: "The appliance did not answer a request in time.", Steps: []diagreport.Guide{reconnect, power}},
		{Code: CodeDeviceOffline, Responsibility: diagreport.ResponsibilityEnvironment, Summary: "The appliance is not connected.", Steps: []diagreport.Guide{reconnect, power}},
		{Code: CodeProfileInvalid, Responsibility: diagreport.ResponsibilityUser, Summary: "The appliance profile could not be read.", Steps: []diagreport.Guide{reload, devicesYML}},
		{Code: CodeApplianceNotInProfile, Responsibility: diagreport.ResponsibilityUser, Summary: "A device in devices.yaml is not in the profile.", Steps: []diagreport.Guide{devicesYML, reload}},
		{Code: CodeWriteWindowClosed, Responsibility: diagreport.ResponsibilityDevice, Summary: "The appliance refused the change in its current state.", Steps: []diagreport.Guide{program, remote}},
		{Code: CodeRemoteControlOff, Responsibility: diagreport.ResponsibilityUser, Summary: "Remote control is off at the appliance, or it is operated locally.", Steps: []diagreport.Guide{remote}},
		{Code: CodeFeatureNotWritable, Responsibility: diagreport.ResponsibilityDevice, Summary: "The appliance does not offer this feature for writing right now.", Steps: []diagreport.Guide{program, remote, issue}},
		{Code: CodeWriteRefused, Responsibility: diagreport.ResponsibilityDevice, Summary: "The appliance refused the change.", Steps: []diagreport.Guide{program, issue}},
	} {
		c[e.Code] = e
	}
	return c
}
