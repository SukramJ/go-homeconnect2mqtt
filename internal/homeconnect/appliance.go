// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// Appliance is the high-level device: it turns a parsed description into
// live entities, runs the connect + post-init sequence and routes NOTIFY
// updates to entities. per docs/02-data-model.md §6 and docs/01-protocol.md §6.
type Appliance struct {
	session sessionAPI
	desc    *profile.Description
	logger  *slog.Logger

	mu       sync.RWMutex
	byUID    map[int]*Entity
	byName   map[string]*Entity
	entities []*Entity

	updateMu sync.RWMutex
	onUpdate func(*Entity)
	// selectionReported is closed and replaced (under updateMu) after every
	// update of the selected program.
	selectionReported chan struct{}

	// programMu is held by the holder of its one element: a selection and the
	// start that relies on it are not mixed with those of another request.
	programMu chan struct{}
}

// Names of the features a start by command uses.
const (
	selectedProgramFeature = "BSH.Common.Root.SelectedProgram"
	startProgramCommand    = "BSH.Common.Command.StartProgram"
)

// ErrProgramNotSelected means the command StartProgram was not sent: the
// appliance does not report the named program as the selected one.
var ErrProgramNotSelected = errors.New("homeconnect: the program was not started, because the appliance does not report it as selected")

// sessionAPI is the slice of *Session the appliance needs, narrowed so
// tests can inject a fake.
type sessionAPI interface {
	OnNotify(func(*Message))
	Connect(ctx context.Context) error
	PostConnectInit(ctx context.Context, apply func(*Message)) error
	Close() error
	Disconnected() <-chan struct{}
	WriteValues(ctx context.Context, data []map[string]any) (*Message, error)
	SendRaw(ctx context.Context, m *Message) (*Message, error)
}

// ProgramStartStrategy selects how a program is started; the right one is
// device-specific (FK-4, docs/05-resilience.md).
type ProgramStartStrategy int

// Program start strategies.
const (
	// StartStandard posts to /ro/activeProgram (most appliances).
	StartStandard ProgramStartStrategy = iota
	// StartHob posts directly to /ro/selectedProgram (hobs, validate=false).
	StartHob
	// StartCommand selects the program and then executes
	// BSH.Common.Command.StartProgram, which has no program of its own.
	StartCommand
)

// NewAppliance builds an appliance over a session and parsed description.
func NewAppliance(session sessionAPI, desc *profile.Description, logger *slog.Logger) *Appliance {
	if logger == nil {
		logger = slog.Default()
	}
	a := &Appliance{
		session: session,
		desc:    desc,
		logger:  logger,
		byUID:   map[int]*Entity{},
		byName:  map[string]*Entity{},

		selectionReported: make(chan struct{}),
		programMu:         make(chan struct{}, 1),
	}
	a.buildEntities()
	return a
}

// buildEntities creates one Entity per description entry, isolating any
// single bad entry (FK-3) — though parsing already filtered those.
func (a *Appliance) buildEntities() {
	for _, entry := range a.desc.Entries {
		e := newEntity(entry)
		a.entities = append(a.entities, e)
		a.byUID[e.UID()] = e
		if e.Name() != "" {
			a.byName[e.Name()] = e
		}
	}
}

// OnUpdate registers a callback fired after each entity value/state change.
func (a *Appliance) OnUpdate(fn func(*Entity)) {
	a.updateMu.Lock()
	a.onUpdate = fn
	a.updateMu.Unlock()
}

// Entities returns all entities sorted by feature name then uid (stable
// ordering for publishing/discovery).
func (a *Appliance) Entities() []*Entity {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]*Entity, len(a.entities))
	copy(out, a.entities)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name() != out[j].Name() {
			return out[i].Name() < out[j].Name()
		}
		return out[i].UID() < out[j].UID()
	})
	return out
}

// Entity returns an entity by uid.
func (a *Appliance) Entity(uid int) (*Entity, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	e, ok := a.byUID[uid]
	return e, ok
}

// EntityByName returns an entity by feature name.
func (a *Appliance) EntityByName(name string) (*Entity, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	e, ok := a.byName[name]
	return e, ok
}

// Info exposes the device metadata.
func (a *Appliance) Info() profile.DeviceInfo { return a.desc.Info }

// Connect registers the NOTIFY handler, runs the session handshake and
// applies the bulk post-init values. A tolerated 500 leaves entities
// un-synced but the connection up (FK-2). The session applies them where it
// applies a NOTIFY, so updates come one at a time and in the order of
// arrival.
func (a *Appliance) Connect(ctx context.Context) error {
	a.session.OnNotify(a.handleNotify)
	if err := a.session.Connect(ctx); err != nil {
		return err
	}
	return a.session.PostConnectInit(ctx, a.applyMessage)
}

// Close tears down the underlying session.
func (a *Appliance) Close() error { return a.session.Close() }

// Disconnected returns a channel closed when the connection drops, so the
// reconnect manager can react (FK-1).
func (a *Appliance) Disconnected() <-chan struct{} { return a.session.Disconnected() }

// ApplyValues applies a batch of update items directly (used for replay,
// diagnostics and tests). Each item is routed to its entity exactly like a
// NOTIFY would be, but on the calling goroutine: not for use while connected.
func (a *Appliance) ApplyValues(items []map[string]any) {
	for _, item := range items {
		a.applyItem(item)
	}
}

// handleNotify routes value/description updates to entities.
func (a *Appliance) handleNotify(msg *Message) {
	switch msg.Resource {
	case "/ro/values", "/ro/descriptionChange":
		a.applyMessage(msg)
	default:
		// Other notifications are ignored at this layer.
	}
}

// applyMessage applies every data item of a message to its entity.
func (a *Appliance) applyMessage(msg *Message) {
	if msg == nil {
		return
	}
	for _, item := range msg.Data {
		a.applyItem(item)
	}
}

func (a *Appliance) applyItem(item map[string]any) {
	uid, ok := asInt(item["uid"])
	if !ok {
		return
	}
	a.mu.RLock()
	e, ok := a.byUID[uid]
	a.mu.RUnlock()
	if !ok {
		a.logger.Debug("homeconnect.unknown_uid", slog.Int("uid", uid))
		return
	}
	e.update(item)
	a.updateMu.Lock()
	cb := a.onUpdate
	if e.Name() == selectedProgramFeature {
		close(a.selectionReported)
		a.selectionReported = make(chan struct{})
	}
	a.updateMu.Unlock()
	if cb != nil {
		cb(e)
	}
}

// WriteValue normalises and writes a single feature value (uid resolved by
// the bridge). A hood fan stage takes the path of
// writeHoodVentingLevel; programs are started by StartProgram.
func (a *Appliance) WriteValue(ctx context.Context, uid int, value any) error {
	a.mu.RLock()
	e, ok := a.byUID[uid]
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("homeconnect: unknown uid %d", uid)
	}
	if !e.Writable() {
		return fmt.Errorf("homeconnect: feature %d not writable (access %q, available %v)", uid, e.Access(), e.Available())
	}
	raw, err := e.resolveWriteValue(value)
	if err != nil {
		return err
	}
	if handled, err := a.writeHoodVentingLevel(ctx, e, raw); handled {
		return err
	}
	resp, err := a.session.WriteValues(ctx, []map[string]any{{"uid": uid, "value": raw}})
	if err != nil {
		return err
	}
	// Optimistically set the shadow value (real value follows via NOTIFY).
	if resp != nil && resp.Code == nil {
		e.setShadow(raw)
	}
	return nil
}

// Hood feature names used by the venting-level start path.
const (
	hoodVentingLevel   = "Cooking.Common.Option.Hood.VentingLevel"
	hoodIntensiveLevel = "Cooking.Common.Option.Hood.IntensiveLevel"
	hoodVentingProgram = "Cooking.Common.Program.Hood.Venting"
)

// writeHoodVentingLevel applies a hood fan stage by (re)starting the Venting
// program with the stage as its option: on a Bosch DWK87FN60/03, according to
// the reporter, a /ro/values write of VentingLevel changed only the reported
// stage, while the program start changed the motor speed (issue #93; patch by
// @Benniphx). The valid stages come from the
// VentingLevel enumeration of the profile; a stage above 0 it does not list
// is refused before anything is sent, even without a Venting program.
// The stage the enumeration names FanOff is sent as DELETE /ro/activeProgram
// instead (docs/05-resilience.md FK-4 item 4): on a DWK87FN60/03 the
// /ro/values write left the fan running (reporter, #93); the DELETE is
// untested on hardware.
// handled is false when the write is not a hood fan stage (appliance type
// not Hood, another feature, no enumeration, a non-numeric value, stage 0 or
// below unless named FanOff, no Venting program); the caller then falls back
// to the /ro/values write.
func (a *Appliance) writeHoodVentingLevel(ctx context.Context, e *Entity, raw any) (handled bool, err error) {
	if e.Name() != hoodVentingLevel || !e.Desc.IsEnum() || a.Info().Type != "Hood" {
		return false, nil
	}
	stage, numeric := asInt(raw)
	if !numeric {
		return false, nil
	}
	if e.Desc.Enumeration[stage] == "FanOff" {
		return a.stopHoodVenting(ctx, e, stage)
	}
	if stage <= 0 {
		return false, nil
	}
	_, listed := e.Desc.Enumeration[stage]
	if !listed {
		return true, fmt.Errorf("homeconnect: unsupported hood stage %d", stage)
	}
	program, ok := a.EntityByName(hoodVentingProgram)
	if !ok {
		return false, nil
	}
	options := []map[string]any{{"uid": e.UID(), "value": stage}}
	intensive, resetIntensive := a.EntityByName(hoodIntensiveLevel)
	resetIntensive = resetIntensive && intensive.Writable() && intensive.Desc.Enumeration[0] == "IntensiveStageOff"
	if resetIntensive {
		options = append(options, map[string]any{"uid": intensive.UID(), "value": 0})
	}
	resp, err := a.StartProgram(ctx, program.UID(), options, StartStandard)
	if err != nil {
		return true, err
	}
	if resp == nil {
		return true, nil
	}
	if cerr := codeError(resp); cerr != nil {
		return true, cerr
	}
	// Optimistically set the shadow values, as the /ro/values path does
	// (the real values follow via NOTIFY).
	e.setShadow(stage)
	if resetIntensive {
		intensive.setShadow(0)
	}
	return true, nil
}

// stopHoodVenting sends DELETE /ro/activeProgram (FK-4 item 4) for the FanOff
// stage when the profile has a Venting program; its effect is untested on
// hardware. Otherwise the caller falls
// back to the /ro/values write. A refusal is returned and sets no shadow value.
func (a *Appliance) stopHoodVenting(ctx context.Context, e *Entity, stage int) (handled bool, err error) {
	if _, ok := a.EntityByName(hoodVentingProgram); !ok {
		return false, nil
	}
	resp, err := a.StopActiveProgram(ctx)
	if err != nil {
		return true, err
	}
	if resp == nil {
		return true, nil
	}
	if cerr := codeError(resp); cerr != nil {
		return true, cerr
	}
	e.setShadow(stage)
	return true, nil
}

// SelectProgram posts the chosen program (without starting it) to
// /ro/selectedProgram (docs/01-protocol.md §7).
func (a *Appliance) SelectProgram(ctx context.Context, programUID int, options []map[string]any) (*Message, error) {
	unlock, err := a.lockProgram(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return a.selectProgram(ctx, programUID, options)
}

// lockProgram takes programMu, or gives up with ctx.
func (a *Appliance) lockProgram(ctx context.Context) (unlock func(), err error) {
	select {
	case a.programMu <- struct{}{}:
		return func() { <-a.programMu }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *Appliance) selectProgram(ctx context.Context, programUID int, options []map[string]any) (*Message, error) {
	data := map[string]any{"program": programUID}
	if options != nil {
		data["options"] = options
	}
	return a.session.SendRaw(ctx, &Message{Resource: "/ro/selectedProgram", Action: ActionPost, Data: []map[string]any{data}})
}

// StartProgram starts a program using the device-specific strategy (FK-4):
// the standard /ro/activeProgram post, a direct /ro/selectedProgram post
// for hobs, or a selection followed by the BSH.Common.Command.StartProgram
// command.
func (a *Appliance) StartProgram(ctx context.Context, programUID int, options []map[string]any, strategy ProgramStartStrategy) (*Message, error) {
	switch strategy {
	case StartHob:
		return a.SelectProgram(ctx, programUID, options)
	case StartCommand:
		return a.startByCommand(ctx, programUID, options)
	default:
		data := map[string]any{"program": programUID}
		if options != nil {
			data["options"] = options
		}
		return a.session.SendRaw(ctx, &Message{Resource: "/ro/activeProgram", Action: ActionPost, Data: []map[string]any{data}})
	}
}

// startByCommand selects the program, waits until the appliance reports it as
// the selected one, and sends the command StartProgram. The command starts
// whatever is selected (docs/05-resilience.md FK-4), and the answer to the
// selection only says that the request was taken (docs/01-protocol.md §7). ctx
// bounds the wait.
func (a *Appliance) startByCommand(ctx context.Context, programUID int, options []map[string]any) (*Message, error) {
	if _, ok := a.EntityByName(selectedProgramFeature); !ok {
		return nil, fmt.Errorf("%w: it has no feature %s", ErrProgramNotSelected, selectedProgramFeature)
	}
	unlock, err := a.lockProgram(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	resp, err := a.selectProgram(ctx, programUID, options)
	if err != nil {
		return resp, err
	}
	if resp != nil {
		if cerr := codeError(resp); cerr != nil {
			return resp, cerr
		}
	}
	if err := a.awaitSelected(ctx, programUID); err != nil {
		return nil, err
	}
	return a.StartSelected(ctx)
}

// awaitSelected waits until the appliance reports programUID as selected.
func (a *Appliance) awaitSelected(ctx context.Context, programUID int) error {
	dropped := a.session.Disconnected()
	for {
		a.updateMu.RLock()
		reported := a.selectionReported
		a.updateMu.RUnlock()
		if uid, ok := a.SelectedProgram(); ok && uid == programUID {
			return nil
		}
		select {
		case <-reported:
		case <-dropped:
			return fmt.Errorf("%w: %w", ErrProgramNotSelected, ErrConnectionClosed)
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", ErrProgramNotSelected, ctx.Err())
		}
	}
}

// SelectedProgram is the uid of the program the appliance reports as selected;
// false when it reports none of its programs.
func (a *Appliance) SelectedProgram() (uid int, ok bool) {
	sel, ok := a.EntityByName(selectedProgramFeature)
	if !ok || !sel.HasValue() {
		return 0, false
	}
	if uid, ok = asInt(sel.ValueRaw()); !ok {
		return 0, false
	}
	e, ok := a.Entity(uid)
	return uid, ok && e.Desc.Kind == profile.KindProgram
}

// StartSelected sends the command StartProgram: the appliance starts the
// program that is selected there.
func (a *Appliance) StartSelected(ctx context.Context) (*Message, error) {
	cmd, ok := a.EntityByName(startProgramCommand)
	if !ok {
		return nil, fmt.Errorf("homeconnect: StartProgram command not available")
	}
	return a.session.WriteValues(ctx, []map[string]any{{"uid": cmd.UID(), "value": true}})
}

// StopActiveProgram clears the active program via DELETE /ro/activeProgram,
// the path of a hood fan-off (docs/05-resilience.md FK-4 item 4).
func (a *Appliance) StopActiveProgram(ctx context.Context) (*Message, error) {
	return a.session.SendRaw(ctx, &Message{Resource: "/ro/activeProgram", Action: ActionDelete})
}
