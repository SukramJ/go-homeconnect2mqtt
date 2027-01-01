// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"sukramj.dev/go-hamqtt/publisher"
	"sukramj.dev/go-hamqtt/publisher/gomqtt"

	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/i18n"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/layout"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// commandDrainTimeout bounds the router's shutdown drain: the router's
// publisher.CommandConfig.StopDrain, and the context stopCommands hands
// Stop.
const commandDrainTimeout = 5 * time.Second

// commandRouter wires the inbound half onto publisher.CommandRouter:
// one route per device, covering that device's command sub-tree, plus the
// instance's maintenance commands.
//
// # The filter
//
// The feature path is variable-depth — a Home Connect feature is a dotted
// name of any length — so no fixed-arity filter covers the command tree
// and "<name>/set/<haId>/#" is forced. Before 0.15.0 the equivalent filter
// was "<root>/<device>/#", which also matched all 689 of this daemon's own
// state, availability and connection-state publishes for the device.
// The function now sits at the second level, so the command tree and the
// status tree are disjoint by an MQTT filter, and the state plane is told
// `<name>/set/#` as its collision guard (haplane.Config.SetFilter). What
// still stands guard on top of that:
//
//   - MQTT 5.0 No Local, so the broker does not forward this daemon's own
//     publishes back to it at all. The shipped go-hamqtt transport adapter
//     implements publisher.NoLocalSubscriber and the router uses it.
//   - publisher.CommandConfig.DeliverRetained, off. A retained `set` is
//     ignored (openccu-loom ADR 0083): it is somebody's `mosquitto_pub -r`
//     left behind, and the broker replays it on every (re)subscribe.
//   - [shouldDispatch], which states the same two rules once more where a
//     test can reach them.
//
// # The payload
//
// Every route is a publisher.CommandRouter.HandleSet route, so the payload
// arrives normalised per mqtt-smarthome 2.0 §5.3: a plain value and
// `{"val": …}` are the same thing, an empty payload never reaches a
// handler, and malformed JSON is logged at warn with its topic and payload
// by the router itself.
//
// # One route per device, and no overlap
//
// A broker sends one PUBLISH copy per matching subscription, and a client
// that re-matches each copy against its whole filter list runs every
// matching handler per copy — so two overlapping routes run a handler
// twice per published message, which openccu-loom measured against
// Mosquitto and needed a separate connection to fix. The routes here are
// "<name>/set/<haId>/#" per configured device and bridge.New refuses a
// duplicate haId, so they differ in a literal level and cannot overlap;
// the maintenance route is "<name>/maintenance/set/#", disjoint by its
// second level; publisher.CommandRouter refuses the pair at registration
// if they ever do overlap. The migration sweep's windows stay outside the
// command tree for the same reason (see migrate.go), and the birth
// subscription is under the discovery prefix, so neither can multiply a
// command.
//
// It only builds the router. [Bridge.subscribe] starts it, because a broker that
// is away or refuses a subscription is no reason to end.
func (b *Bridge) commandRouter(ctx context.Context) (*publisher.CommandRouter, error) {
	router := publisher.NewCommandRouter(gomqtt.Transport(b.mqtt), b.commandConfig(ctx))
	for _, d := range b.devices {
		dev := d
		filter := dev.topics.CommandFilter()
		if err := router.HandleSet(filter, func(hctx context.Context, cmd publisher.Command, v publisher.SetValue) {
			b.onCommand(hctx, dev, cmd, v)
		}); err != nil {
			// A rejected route is a composition mistake — a malformed
			// filter, a duplicate, an overlap — not a broker condition,
			// so it fails the boot rather than being retried.
			return nil, fmt.Errorf("bridge: route %s: %w", filter, err)
		}
	}
	if b.instance != nil {
		if err := b.instance.Register(router); err != nil {
			return nil, fmt.Errorf("bridge: maintenance route: %w", err)
		}
	}
	return router, nil
}

// commandConfig is the router's policy, in one function rather than a
// literal inside commandRouter.
//
// It is a function for the same reason mqttClientConfig is one: two of
// these fields are policy an assertion has to be able to reach.
// DeliverRetained in particular is masked downstream by shouldDispatch's
// own retained check — both are wanted, a retained command re-fires a
// stale write on every (re)subscribe — so a test that only watched the
// outcome would pass with either of them gone.
// TestTheRouterItselfDropsARetainedDelivery builds a router from THIS
// value, which is what makes the policy observable on its own.
func (b *Bridge) commandConfig(ctx context.Context) publisher.CommandConfig {
	return publisher.CommandConfig{
		// QoS 1, stated rather than defaulted, and no longer MQTT_QOS:
		// openccu-loom ADR 0083 subscribes `set` at QoS 1 in all six
		// projects, because a lost write on a flaky link is the failure
		// operators report. A subscription QoS is an upper bound, so a
		// consumer that publishes at QoS 0 still gets QoS 0.
		QoS: publisher.QoSAtLeastOnce,
		// A retained command is somebody's `mosquitto_pub -r` left behind,
		// and the broker replays it on every (re)subscribe.
		DeliverRetained: false,
		// Stated because shutdown relies on the drain (see stopCommands):
		// since go-hamqtt v0.42.0 Stop runs accepted commands only within
		// this budget, on its own clock, and discards what has not started.
		// It is the drain bound this daemon
		// already chose; a running handler is never abandoned.
		StopDrain: commandDrainTimeout,
		// The handler context derives from this, not from Start's: a
		// handler whose write was cancelled because the call that started
		// the router returned is a defect with nothing in the log.
		Lifecycle: ctx,
		Logger:    b.logger,
	}
}

// onCommand is the routed-command handler. It runs on a router worker,
// never on the transport's read loop, which is what makes the blocking
// Home Connect calls in handleSet safe: the old code had to spawn a
// goroutine per delivery for exactly that reason, and an unbounded one at
// that. Order is preserved per topic, which the goroutine gave up.
func (b *Bridge) onCommand(ctx context.Context, d *Device, cmd publisher.Command, v publisher.SetValue) {
	if !shouldDispatch(d, cmd.Topic, cmd.Retained) {
		return
	}
	b.handleSet(ctx, d, setRequest{topic: cmd.Topic, payload: string(cmd.Payload), value: v})
}

// shouldDispatch decides, without side effects, whether an inbound message
// on the device sub-tree is a command this daemon should act on.
//
// It is a function rather than an inline pair of early returns because the
// alternative is untestable: a handler that returns early leaves no trace,
// so deleting either check below is invisible to every test that can be
// written against the handler itself.
//
// Both checks earn their place:
//
//   - Retained. publisher.CommandConfig.DeliverRetained is off, so the
//     router already drops these — but the router's policy and this
//     daemon's are two statements, and the one that costs an operator a
//     re-fired write on every reconnect is worth asserting twice. A
//     retained delivery at subscribe time is not a forward, so MQTT 5.0
//     No Local does not cover it either.
//   - A command topic of THIS device, with an item below it.
func shouldDispatch(d *Device, topic string, retained bool) bool {
	if retained {
		return false
	}
	_, ok := d.topics.Relative(topic)
	return ok
}

// subscribeBirth watches the Home Assistant status topic and re-publishes
// discovery for every device when HA comes back online (docs/04 §6.3).
//
// For the announcement the broker retained it goes through
// [Bridge.republishDiscovery] rather than looping over the devices here, and that is the fix for a race this
// handler drove rather than merely risked.
//
// Home Assistant publishes homeassistant/status RETAINED, and this handler
// deliberately keeps retained deliveries (an HA that came up before this
// daemon did announced itself once, and the replay is the only copy this
// daemon will ever see). So the broker replays `online` INLINE on the
// SUBSCRIBE below — which [Bridge.settle] makes BEFORE
// refreshDiscoveryOnce and before `started` closes. A handler that
// published the fleet directly therefore published every appliance's
// document into precisely the window HASS_DISCOVERY_REFRESH was about to
// clear: the refresh retracted the document it had just written, Home
// Assistant removed the device and all 687 entities, and the settle delay
// plus a republish put them back. The end state was correct and the cost
// was a whole extra migration per boot per appliance, a second concurrent
// fleet-wide snapshot window, and a window with no config at all that a
// shutdown or a link drop inside it makes permanent.
//
// republishDiscovery is the one path that waits on `started`, coalesces
// against the (re)connect pass and honours StopDiscovery, so routing this
// handler through it makes the gate the invariant #45 stated rather than
// the invariant one of the two asynchronous publishers happened to keep.
// It also serialises the two passes against each other, which closes the
// interleaving in which one pass's document write lands before the
// refresh's retraction while its runtime bookkeeping lands after — the
// broker holding a retraction the runtime claims as a document, and the
// sweep then clearing the per-entity leftovers too.
func (b *Bridge) subscribeBirth(ctx context.Context) error {
	if b.hass == nil {
		return nil
	}
	_, err := b.mqtt.Subscribe(ctx, b.plane.BirthTopic(), b.qos, func(msg *mqtt.Message) {
		if !strings.EqualFold(strings.TrimSpace(string(msg.Payload)), "online") {
			return
		}
		// Off the read-loop goroutine: the pass does per-device MQTT
		// publishes and the adapter calls this handler synchronously
		// inline, so a pass run here would stall PUBACK/PINGRESP
		// processing. See [mqtt.MessageHandler].
		//
		// A retained announcement comes with every subscription, so beside the
		// pass of the connection, which writes the same documents; only a live
		// one says that Home Assistant has started now.
		pass := b.resendDiscovery
		if msg.Retain {
			pass = b.republishDiscovery
		}
		go b.guard("birth", func() { pass(ctx) })
	})
	return err
}

// setRequest is one normalised `set`: the value, and the topic and raw
// payload every rejection is logged with (mqtt-smarthome 2.0 §3.3).
type setRequest struct {
	topic   string
	payload string
	value   publisher.SetValue
}

// reject logs a `set` this daemon will not carry out, at warn, with its
// topic and payload — the spec's MUST for a rejected or failed request —
// and records a command report with err, the typed cause.
func (b *Bridge) reject(ctx context.Context, d *Device, req setRequest, msg string, err error, attrs ...slog.Attr) {
	// Logged first: the report starts with the device's recent log, this
	// line included.
	defer b.reportCommand(d, req, msg, err)
	all := append([]slog.Attr{
		slog.String("device", d.name),
		slog.String("topic", req.topic),
		slog.String("payload", req.payload),
	}, attrs...)
	b.logger.LogAttrs(ctx, slog.LevelWarn, msg, all...)
}

// rejection is a request that was not carried out: the typed cause, the
// event it is logged as, and the attributes of that line.
type rejection struct {
	event string
	cause error
	attrs []slog.Attr
}

func (r *rejection) Error() string { return r.cause.Error() }
func (r *rejection) Unwrap() error { return r.cause }

func refuse(event string, cause error, attrs ...slog.Attr) error {
	return &rejection{event: event, cause: cause, attrs: attrs}
}

// handleSet carries out an incoming `set` and logs one that failed.
func (b *Bridge) handleSet(ctx context.Context, d *Device, req setRequest) {
	rel, ok := d.topics.Relative(req.topic)
	if !ok {
		return // not a command topic of this device
	}
	err := b.carryOut(ctx, d, rel, req.value)
	if err == nil {
		return
	}
	if r, ok := errors.AsType[*rejection](err); ok {
		b.reject(ctx, d, req, r.event, r.cause, r.attrs...)
		return
	}
	b.reject(ctx, d, req, "bridge.command_failed", err, slog.String("err", err.Error()))
}

// carryOut runs the request for the relative topic path rel: a synthetic
// start/stop control, or a write to a feature.
func (b *Bridge) carryOut(ctx context.Context, d *Device, rel string, v publisher.SetValue) error {
	// The relative paths the discovery layer advertises as the two
	// synthetic buttons' command_topic. Both sides read layout.ControlPath,
	// so a press can never land on a path nothing handles. A control is an
	// action item: any non-empty payload fires it, and the router has already
	// dropped an empty one.
	switch rel {
	case layout.ControlPath(layout.ControlStartProgram):
		ctx, cancel := b.commandContext(ctx)
		defer cancel()
		return b.startSelectedProgram(ctx, d)
	case layout.ControlPath(layout.ControlStopProgram):
		ctx, cancel := b.commandContext(ctx)
		defer cancel()
		return b.stopProgram(ctx, d)
	}
	entity, ok := b.resolveEntity(d, rel)
	if !ok {
		return refuse("bridge.command_unknown_feature", fmt.Errorf("%w: %s", ErrFeatureNotFound, rel))
	}
	return b.apply(ctx, d, entity, v)
}

// commandContext bounds one request, the waiting for a closed write window
// included.
func (b *Bridge) commandContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, b.cfg.SendTimeoutDuration()+b.cmdRetryDelay*time.Duration(b.cmdRetries+1))
}

// apply gives a feature a value, wherever the request came from (MQTT or the
// web). It takes the device-specific path for a program (FK-4) and gates a
// write on the dynamic access window (FK-5).
func (b *Bridge) apply(ctx context.Context, d *Device, e *homeconnect.Entity, v publisher.SetValue) error {
	ctx, cancel := b.commandContext(ctx)
	defer cancel()

	if (isProgramKind(e.Desc.Kind) || e.Desc.Kind == profile.KindProgram) && v.Structured() {
		return refuse("bridge.command_rejected", fmt.Errorf("%w: a program takes a plain value", ErrUnroutable),
			slog.String("reason", "a program takes a plain value"))
	}
	switch e.Desc.Kind {
	case profile.KindProgram:
		if isStopValue(v.Text) { // a program feature may be toggled with an explicit stop
			return b.stopProgram(ctx, d)
		}
		return b.startProgram(ctx, d, e.UID())
	case profile.KindSelectedProgram:
		uid, err := b.namedProgram(d, v.Text)
		if err != nil {
			return err
		}
		_, err = d.app.SelectProgram(ctx, uid, nil)
		return programCallError("select", err)
	case profile.KindActiveProgram:
		if isStopValue(v.Text) {
			return b.stopProgram(ctx, d)
		}
		uid, err := b.namedProgram(d, v.Text)
		if err != nil {
			return err
		}
		return b.startProgram(ctx, d, uid)
	default:
		value, err := b.writeValue(e, v)
		if err != nil {
			return refuse("bridge.command_rejected", fmt.Errorf("%w: %w", ErrUnroutable, err), slog.String("err", err.Error()))
		}
		return b.writeWithWindow(ctx, d, e, value)
	}
}

// writeValue converts a normalised value into the value written to the
// appliance, per mqtt-smarthome 2.0 §5.3:
//
//   - an enum by token, case-insensitively, or by a label in the configured
//     language, which the spec allows; the token wins, and a value that fits
//     several members of this enumeration is refused (i18n.EnumMember). What
//     is neither may still be the number of a member;
//   - a boolean from true/false, 1/0, on/off or yes/no, in any case;
//   - a number rounded to the feature's step and clamped to its range,
//     where the appliance reported them;
//   - an Object feature from a structured JSON body;
//   - anything else as the plain text.
func (b *Bridge) writeValue(e *homeconnect.Entity, v publisher.SetValue) (any, error) {
	if v.Structured() {
		if e.Desc.ProtocolType != profile.ProtocolObject {
			return nil, errors.New("a structured value is only accepted by an object feature")
		}
		var body any
		if err := json.Unmarshal(v.Params, &body); err != nil {
			return nil, fmt.Errorf("structured value: %w", err)
		}
		return body, nil
	}
	if e.Desc.IsEnum() {
		values := slices.Sorted(maps.Keys(e.Desc.Enumeration))
		names := make([]string, len(values))
		for i, n := range values {
			names[i] = e.Desc.Enumeration[n]
		}
		switch i, err := i18n.EnumMember(v.Text, b.cfg.Language, names); {
		case err == nil:
			return values[i], nil
		case errors.Is(err, i18n.ErrAmbiguousMember):
			return nil, fmt.Errorf("%q: %w", v.Text, err)
		}
		return v.Text, nil
	}
	switch e.Desc.ProtocolType {
	case profile.ProtocolBoolean:
		return v.Bool()
	case profile.ProtocolInteger, profile.ProtocolFloat:
		bd := e.Bounds()
		lo, hi, step := math.Inf(-1), math.Inf(1), 0.0
		if bd.HasMin {
			lo = bd.Min
		}
		if bd.HasMax {
			hi = bd.Max
		}
		switch {
		case bd.HasStep && bd.Step > 0:
			step = bd.Step
		case e.Desc.ProtocolType == profile.ProtocolInteger:
			step = 1
		}
		return v.Number(lo, hi, step)
	default:
		return v.Text, nil
	}
}

// resolveEntity maps a relative topic path back to an entity, handling both
// the dotted feature name and the _uid/<n> fallback path.
func (b *Bridge) resolveEntity(d *Device, rel string) (*homeconnect.Entity, bool) {
	name, uid, byUID := layout.FeatureName(rel)
	if byUID {
		return d.app.Entity(uid)
	}
	if name == "" {
		return nil, false
	}
	return d.app.EntityByName(name)
}

// writeWithWindow writes a value, retrying within the dynamic access
// window: a not-yet-writable feature or a 541 ProcessStateNotCompliant is
// retried a bounded number of times (FK-5). The error is that of the last
// attempt, also when ctx ends the waiting.
func (b *Bridge) writeWithWindow(ctx context.Context, d *Device, e *homeconnect.Entity, value any) error {
	for attempt := 0; ; attempt++ {
		var failed error
		if e.Writable() {
			err := d.app.WriteValue(ctx, e.UID(), value)
			if err == nil {
				return nil
			}
			if errors.Is(err, homeconnect.ErrInvalidValue) {
				err = fmt.Errorf("%w: %w", ErrUnroutable, err)
			}
			failed = refuse("bridge.write_failed", err, slog.Int("uid", e.UID()), slog.String("err", err.Error()))
			if !isWriteWindowError(err) {
				return failed
			}
		} else {
			failed = refuse("bridge.write_not_writable", fmt.Errorf("%w: %s (access %s)", ErrNotWritable, e.Name(), e.Access()),
				slog.Int("uid", e.UID()), slog.String("access", e.Access()))
		}
		if attempt >= b.cmdRetries {
			return failed
		}
		select {
		case <-ctx.Done():
			return failed
		case <-time.After(b.cmdRetryDelay):
		}
	}
}

// startSelectedProgram starts the program currently chosen in the
// selected-program select, on the path startStrategy picks for the device.
func (b *Bridge) startSelectedProgram(ctx context.Context, d *Device) error {
	sp, ok := d.app.EntityByName("BSH.Common.Root.SelectedProgram")
	if !ok {
		return refuse("bridge.no_selected_program", fmt.Errorf("%w: the appliance has no selected-program feature", ErrNoProgram))
	}
	sel, ok := sp.Value().(string)
	if !ok || sel == "" {
		return refuse("bridge.no_program_selected", fmt.Errorf("%w: no program is selected", ErrNoProgram))
	}
	if b.startStrategy(d) == homeconnect.StartCommand {
		_, err := d.app.StartSelected(ctx)
		return programCallError("start", err)
	}
	uid, ok := d.app.SelectedProgram()
	if !ok {
		var err error
		if uid, err = b.namedProgram(d, sel); err != nil {
			return err
		}
	}
	return b.startProgram(ctx, d, uid)
}

func (b *Bridge) startProgram(ctx context.Context, d *Device, programUID int) error {
	_, err := d.app.StartProgram(ctx, programUID, nil, b.startStrategy(d))
	return programCallError("start", err)
}

func (b *Bridge) stopProgram(ctx context.Context, d *Device) error {
	_, err := d.app.StopActiveProgram(ctx)
	return programCallError("stop", err)
}

// programCallError is the rejection for a failed program call, nil for nil.
func programCallError(action string, err error) error {
	if err == nil {
		return nil
	}
	return refuse("bridge.program_call_failed", err, slog.String("action", action), slog.String("err", err.Error()))
}

// namedProgram is resolveProgramUID with the rejection for a name that is
// unknown or means several programs.
func (b *Bridge) namedProgram(d *Device, name string) (int, error) {
	uid, err := b.resolveProgramUID(d, name)
	switch {
	case err == nil:
		return uid, nil
	case errors.Is(err, i18n.ErrAmbiguousMember):
		return 0, refuse("bridge.ambiguous_program", fmt.Errorf("%w: program %s: %w", ErrUnroutable, name, err),
			slog.String("program", name), slog.String("err", err.Error()))
	default:
		return 0, refuse("bridge.unknown_program", fmt.Errorf("%w: program %s", ErrFeatureNotFound, name), slog.String("program", name))
	}
}

// resolveProgramUID maps a program reference to a uid: the full feature name,
// the short name or a (possibly localized) label such as "Eco 50 °C", in the
// order of i18n.EnumMember among this appliance's programs, and last a numeric
// uid string.
func (b *Bridge) resolveProgramUID(d *Device, name string) (int, error) {
	if e, ok := d.app.EntityByName(name); ok {
		return e.UID(), nil
	}
	var uids []int
	var leaves []string
	for _, e := range d.app.Entities() {
		if e.Desc.Kind == profile.KindProgram && e.Name() != "" {
			uids, leaves = append(uids, e.UID()), append(leaves, progLeaf(e.Name()))
		}
	}
	i, err := i18n.EnumMember(name, b.cfg.Language, leaves)
	if err == nil {
		return uids[i], nil
	}
	if uid, nerr := strconv.Atoi(name); nerr == nil && errors.Is(err, i18n.ErrNoMember) {
		return uid, nil
	}
	return 0, err
}

// progLeaf is the last dotted segment of a program feature name.
func progLeaf(name string) string {
	if _, after, ok := strings.CutLast(name, "."); ok {
		return after
	}
	return name
}

// startStrategy picks the start path for a device: a hob gets the
// program posted to selectedProgram, a device with the command StartProgram
// gets that command after a selection, every other one a post to activeProgram.
func (b *Bridge) startStrategy(d *Device) homeconnect.ProgramStartStrategy {
	if strings.EqualFold(d.app.Info().Type, "Hob") || strings.EqualFold(d.app.Info().Type, "Cooktop") {
		return homeconnect.StartHob
	}
	if _, ok := d.app.EntityByName("BSH.Common.Command.StartProgram"); ok {
		return homeconnect.StartCommand
	}
	return homeconnect.StartStandard
}

func isStopValue(v string) bool {
	switch strings.ToLower(v) {
	case "off", "stop", "0", "", "false":
		return true
	}
	return false
}

// isWriteWindowError reports whether err is a 541 ProcessStateNotCompliant,
// i.e. the dynamic write window is currently closed (FK-5).
func isWriteWindowError(err error) bool {
	var ce *homeconnect.CodeResponseError
	return errors.As(err, &ce) && ce.Code == 541
}
