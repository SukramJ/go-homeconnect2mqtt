// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/diag"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/slug"
)

// The command refusals a report tells apart, beside ErrFeatureNotFound and
// ErrNotWritable.
var (
	// ErrUnroutable: the payload cannot be converted for the feature.
	ErrUnroutable = errors.New("command_unroutable")
	// ErrNoProgram: a program start found no program to start.
	ErrNoProgram = errors.New("no_program")
)

// commandFollow is how long a command report stays open after the
// refusal, so the appliance's next values and the log reach it. A test
// shortens it.
var commandFollow = 3 * time.Second

// Timings of the reports.
const (
	// commandHistory is the log before the refusal a command report
	// starts with: the dispatch of the command.
	commandHistory = 30 * time.Second
	// dropHistory is the log before a drop a connection report starts
	// with: what the connection did before it ended.
	dropHistory = 2 * time.Minute
)

// diagState is a device's part of the reports: which connection report is
// due, and whether a command report is open.
type diagState struct {
	mu sync.Mutex
	// attempted is set after the first connect attempt.
	attempted bool
	// failing is set while the connection is down after a failed attempt
	// that already has its report: the retries cut no new one.
	failing bool
	// dropped is set when an established connection ended; the next
	// attempt's report is a drop report.
	dropped bool
	// commandOpen is set while a command report is open; a refusal in the
	// meantime reaches that report through its log.
	commandOpen bool
	// watchers receive the device's value updates for learn recordings.
	watchers  map[int]func(*homeconnect.Entity)
	nextWatch int
}

// model names a device's product type for the reports.
func (d *Device) model() string {
	if d.app == nil {
		return ""
	}
	info := d.app.Info()
	return strings.TrimSpace(info.Brand + " " + info.Model)
}

// identify names the device's identifiers and those of the configuration in
// rec.
func (b *Bridge) identify(rec *diagreport.Recorder, d *Device) {
	rec.Identify("device", d.name, slug.Slug(d.name), d.haID, d.host)
	diag.IdentifyConfig(rec, b.cfg)
}

// noteDrop records that d's established connection ended.
func (b *Bridge) noteDrop(d *Device) {
	d.diag.mu.Lock()
	d.diag.dropped = true
	d.diag.mu.Unlock()
}

// connAttempt is the reconnect manager's Attempt hook for d: it cuts a
// connection report for the first attempt after the start, for the first
// after a drop, and for the first failure in a row; the retries of a
// failing connection record nothing until it is up again.
func (b *Bridge) connAttempt(d *Device) func(context.Context) (context.Context, func(error)) {
	return func(ctx context.Context) (context.Context, func(error)) {
		d.diag.mu.Lock()
		first, dropped, failing := !d.diag.attempted, d.diag.dropped, d.diag.failing
		d.diag.attempted, d.diag.dropped = true, false
		d.diag.mu.Unlock()
		settle := func(err error) {
			d.diag.mu.Lock()
			d.diag.failing = err != nil
			d.diag.mu.Unlock()
		}
		if b.reports == nil || (failing && !dropped) {
			return ctx, settle
		}
		trigger, begin := "reconnect", diagreport.Begin{Subject: d.name, Model: d.model()}
		switch {
		case dropped:
			trigger, begin.History, begin.KeepLog = "drop", dropHistory, true
		case first:
			trigger = "start"
		}
		begin.Trigger = trigger
		rec := b.reports.Begin(diagreport.KindConnection, begin)
		b.identify(rec, d)
		rec.Env("connection_type", d.connType)
		st := rec.Step(diag.StepConnect, diagreport.Attr{Key: "connection_type", Value: d.connType})
		return rec.Context(ctx), func(err error) {
			st.End(err)
			rec.Finish(err)
			settle(err)
		}
	}
}

// reportCommand records a refused or failed `set`: the request, the
// typed cause, the feature as the appliance reports it a moment later and
// the log in between. One report per device at a time; a refusal while
// one is open reaches it through the log.
func (b *Bridge) reportCommand(d *Device, req setRequest, event string, err error) {
	if b.reports == nil || err == nil {
		return
	}
	d.diag.mu.Lock()
	if d.diag.commandOpen {
		d.diag.mu.Unlock()
		return
	}
	d.diag.commandOpen = true
	d.diag.mu.Unlock()

	rec := b.reports.Begin(diagreport.KindCommand, diagreport.Begin{
		Subject: d.name, Model: d.model(), Trigger: "set", History: commandHistory, KeepLog: true,
	})
	b.identify(rec, d)
	st := rec.Step("set",
		diagreport.Attr{Key: "topic", Value: req.topic},
		diagreport.Attr{Key: "payload", Value: req.payload},
		diagreport.Attr{Key: "event", Value: event})
	st.End(err)
	go func() {
		time.Sleep(commandFollow)
		if e, ok := b.commandEntity(d, req.topic); ok {
			rec.Section(featureSection(e))
		}
		rec.Finish(err)
		d.diag.mu.Lock()
		d.diag.commandOpen = false
		d.diag.mu.Unlock()
	}()
}

// commandEntity resolves the feature a command topic names, if any.
func (b *Bridge) commandEntity(d *Device, topic string) (*homeconnect.Entity, bool) {
	if d.app == nil {
		return nil, false
	}
	rel, ok := d.topics.Relative(topic)
	if !ok {
		return nil, false
	}
	return b.resolveEntity(d, rel)
}

// featureSection is a feature as the appliance reports it now: the
// readback of a command. "Accepted and reported back" is all a report can
// say; whether the appliance physically did it, it cannot see (#93).
func featureSection(e *homeconnect.Entity) diagreport.Section {
	attrs := []diagreport.Attr{
		{Key: "feature", Value: e.Name()},
		{Key: "uid", Value: fmt.Sprint(e.UID())},
		{Key: "access", Value: e.Access()},
		{Key: "writable", Value: fmt.Sprint(e.Writable())},
		{Key: "available", Value: fmt.Sprint(e.Available())},
	}
	if e.HasValue() {
		attrs = append(attrs, diagreport.Attr{Key: "value", Value: fmt.Sprint(e.Value())})
	}
	return diagreport.Section{
		Source: "homeconnect", Title: "Feature after the command", Attrs: attrs,
		Text: "The value the appliance reported a few seconds after the command. It says what the appliance accepted, not what it physically did.",
	}
}

// Classify reads a command report's cause into a code. It is asked
// after diag.Classify, which handles the start and the connections.
func Classify(r *diagreport.Report, err error) (diagreport.Code, []string, bool) {
	if err == nil || r.Kind != diagreport.KindCommand {
		return "", nil, false
	}
	ev := []string{err.Error()}
	if ce, ok := errors.AsType[*homeconnect.CodeResponseError](err); ok {
		switch ce.Code {
		case 541:
			return diag.CodeWriteWindowClosed, ev, true
		case 537, 538, 539:
			return diag.CodeRemoteControlOff, ev, true
		default:
			return diag.CodeWriteRefused, ev, true
		}
	}
	switch {
	case errors.Is(err, ErrFeatureNotFound), errors.Is(err, ErrUnroutable),
		errors.Is(err, ErrDeviceNotFound), errors.Is(err, ErrNoProgram):
		return diagreport.CodeCommandUnroutable, ev, true
	case errors.Is(err, homeconnect.ErrProgramNotSelected):
		return diag.CodeWriteRefused, ev, true
	case errors.Is(err, ErrNotWritable):
		return diag.CodeFeatureNotWritable, ev, true
	case homeconnect.IsNotConnected(err):
		return diag.CodeDeviceOffline, ev, true
	case errors.Is(err, homeconnect.ErrResponseTimeout):
		return diag.CodeResponseTimeout, ev, true
	case errors.Is(err, homeconnect.ErrConnectionClosed):
		return diag.CodeDeviceClosed, ev, true
	}
	return "", nil, false
}
