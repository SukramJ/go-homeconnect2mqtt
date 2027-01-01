// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"golang.org/x/sync/errgroup"

	"sukramj.dev/go-hamqtt/publisher"

	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/haplane"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/hass"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/layout"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/state"
)

// DeviceSpec pairs a device's runtime config with its parsed description.
type DeviceSpec struct {
	Config      profile.DeviceConfig
	Description *profile.Description
}

// Deps are the bridge's collaborators.
type Deps struct {
	Config  *config.Config
	MQTT    mqtt.Client
	Logger  *slog.Logger
	Devices []DeviceSpec
	// HASS is the optional Home Assistant discovery publisher (nil disables).
	HASS *hass.Discovery
	// State is the optional in-memory cache feeding the web UI (nil disables).
	State *state.Store
	// Plane is the go-hamqtt publish runtime: the state plane every
	// worker publishes through, and the discovery plane the orphan sweep
	// reads. Required.
	Plane *haplane.Plane
	// Instance publishes `<name>/info` and the maintenance topics
	// (mqtt-smarthome 2.0 §6, §7). Nil publishes neither.
	Instance *publisher.Instance

	// MQTTConnected reports whether the broker is connected; nil means always.
	MQTTConnected func() bool

	// Reports records the diagnostic reports of the connections and the
	// refused commands; nil records none.
	Reports *diagreport.Store
}

// Bridge owns the per-device workers and the shared MQTT publish settings.
type Bridge struct {
	cfg     *config.Config
	mqtt    mqtt.Client
	logger  *slog.Logger
	qos     mqtt.QoS
	devices []*Device
	hass    *hass.Discovery
	state   *state.Store
	plane   *haplane.Plane
	layout  layout.Instance

	// instance is `<name>/info` and the maintenance topics; nil disables
	// both.
	instance *publisher.Instance
	reports  *diagreport.Store

	// linked is each appliance's link state, keyed by haId, from which
	// `<name>/connected` is derived. See [Bridge.setDeviceConnected].
	linkMu sync.Mutex
	linked map[string]bool

	// commands is the inbound half: one route per device, handlers run on
	// router workers rather than on the transport's read loop. subMu guards it,
	// life (Run's context) and which subscriptions the broker has acknowledged.
	subMu               sync.Mutex
	commands            *publisher.CommandRouter
	life                context.Context //nolint:containedctx // the lifetime of the subscriptions, which two callers make
	commandsUp, birthUp bool

	// mqttUp reports whether the broker is connected; nil means always.
	mqttUp func() bool
	// connected wakes [Bridge.awaitBroker], failed [Bridge.keepPublished].
	connected, failed chan struct{}
	// levelMu is held by the one that publishes the level, levelOwed says that
	// it has changed or was refused, infoOwed that `<name>/info` was refused,
	// birthOwed that the answer to a birth message was.
	levelMu                        sync.Mutex
	levelOwed, infoOwed, birthOwed atomic.Bool

	// unusable are the entries the bridge runs without.
	unusable []Unusable

	// Command write-window retry budget (FK-5).
	cmdRetries    int
	cmdRetryDelay time.Duration

	// Per-device discovery orphan-cleanup gate (skips a re-entrant reconcile).
	reconcileMu sync.Mutex
	reconciling map[string]bool

	// started is closed by Run once the one-shot HASS_DISCOVERY_REFRESH
	// migration has finished. The (re)connect republish waits on it, so the
	// first connect's republish cannot race the flag that exists to clear
	// what it is about to write.
	started  chan struct{}
	startOne sync.Once
	// running is set while Run is active: from then on a document waits for
	// started, and heldBack remembers that one did.
	running, heldBack atomic.Bool

	// discoveryStopped closes the shutdown window. See [Bridge.StopDiscovery].
	discoveryStopped atomic.Bool

	// republishMu serialises the (re)connect republish passes and
	// republishPending coalesces them. A flapping link fires OnConnect
	// repeatedly, and two CONCURRENT passes over the same fleet buy
	// nothing but a second snapshot window per appliance.
	//
	// Coalescing rather than skipping, and the difference is load-bearing:
	// a pass running when the link drops has already published some
	// appliances' documents against the runtime of the connection that
	// died, and a later pass that simply gave up because one was in flight
	// would leave exactly those appliances unpublished on the new
	// connection. The flag is set BEFORE the lock is taken, so whoever
	// holds the lock takes the flag and a request made while a pass is
	// running is always honoured by another pass.
	republishMu      sync.Mutex
	republishPending atomic.Bool
	// republishPasses counts the passes that actually ran, so the
	// coalescing can be pinned by what it does rather than by the snapshot
	// windows it saves: those also come from the per-connection supersede
	// check and the orphan sweep, whose gating is timing-dependent.
	republishPasses atomic.Int64

	// prior is what the retained device documents declared before this
	// connection published anything — the memory a removal needs, and the
	// only thing this daemon has that can tell a component it REMOVED from
	// one it never had. See [priorDocuments] here and
	// internal/hass/tombstone.go for what is done with it.
	prior priorDocuments
}

// Unusable is an appliance entry the bridge runs without, and why.
type Unusable struct {
	Name string
	Err  error
}

// New builds the bridge and all device workers. An entry that is unusable by
// itself is left out ([Bridge.Unusable]); two that clash are refused, and so is
// a configuration without a usable one.
func New(deps Deps) (*Bridge, error) {
	if deps.Config == nil {
		return nil, fmt.Errorf("bridge: nil config")
	}
	if deps.MQTT == nil {
		return nil, fmt.Errorf("bridge: nil mqtt client")
	}
	if deps.Plane == nil {
		return nil, fmt.Errorf("bridge: nil publish plane")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	inst, err := layout.New(deps.Config.MQTTTopic)
	if err != nil {
		return nil, fmt.Errorf("bridge: MQTT_TOPIC: %w", err)
	}
	b := &Bridge{
		cfg:           deps.Config,
		mqtt:          deps.MQTT,
		logger:        logger,
		qos:           mqtt.QoS(deps.Config.QoSLevel()), //nolint:gosec // MQTT_QOS is validated to 0..1
		hass:          deps.HASS,
		state:         deps.State,
		plane:         deps.Plane,
		layout:        inst,
		instance:      deps.Instance,
		reports:       deps.Reports,
		linked:        map[string]bool{},
		cmdRetries:    3,
		cmdRetryDelay: time.Second,
		reconciling:   map[string]bool{},
		started:       make(chan struct{}),
		mqttUp:        deps.MQTTConnected,
		connected:     make(chan struct{}, 1),
		failed:        make(chan struct{}, 1),
	}
	byHaID := map[string]string{}
	for i := range deps.Devices {
		dev, err := buildDevice(b, deps.Devices[i])
		if err != nil {
			b.unusable = append(b.unusable, Unusable{Name: deps.Devices[i].Config.Name, Err: err})
			continue
		}
		// One appliance, one topic tree and one command route: two entries
		// resolving to the same segment — an haid given twice, or two
		// description files of the same name — would publish over each
		// other, and the router would refuse the second route anyway.
		if first, dup := byHaID[dev.haID]; dup {
			return nil, fmt.Errorf("bridge: devices %q and %q both resolve to the topic segment (haid) %q; "+
				"set a distinct `haid:` for each in devices.yaml", first, dev.name, dev.haID)
		}
		byHaID[dev.haID] = dev.name
		b.devices = append(b.devices, dev)
		if b.state != nil {
			info := dev.app.Info()
			b.state.RegisterDevice(dev.name, dev.haID, info.Brand, info.Type, dev.vib, map[string]any{
				"brand": info.Brand, "type": info.Type, "model": info.Model, "version": info.Version,
			})
		}
	}
	if len(b.devices) == 0 {
		errs := []error{errors.New("bridge: no usable device configured")}
		for _, u := range b.unusable {
			errs = append(errs, u.Err)
		}
		return nil, errors.Join(errs...)
	}
	return b, nil
}

// Devices returns the configured device workers.
func (b *Bridge) Devices() []*Device { return b.devices }

// Unusable returns the entries the bridge runs without.
func (b *Bridge) Unusable() []Unusable { return b.unusable }

// Run starts one isolated worker per device and blocks until the context
// is cancelled. Each worker reconnects independently; a single device
// failure never stops the others (FK-1). The broker may be away: what needs it
// waits for it ([Bridge.settle]).
func (b *Bridge) Run(ctx context.Context) error {
	b.running.Store(true)
	router, err := b.commandRouter(ctx)
	if err != nil {
		return err
	}
	b.subMu.Lock()
	b.commands, b.life = router, ctx
	b.subMu.Unlock()
	// Stopped before the daemon's `connected` 0 marker goes out: a command
	// accepted after this daemon has announced itself gone would be
	// executed by nobody and acknowledged by nothing. Stop drains, so it
	// blocks on whatever a handler is doing.
	defer b.stopCommands() //nolint:contextcheck // the drain is deliberately bounded independently of ctx: Run's ctx is cancelled by the time this fires, and a handler mid-write still has to finish
	g, gctx := errgroup.WithContext(ctx)
	for what, loop := range map[string]func(context.Context){
		"settle": b.settle, "subscriptions": b.keepSubscribed, "publishes": b.keepPublished,
	} {
		g.Go(func() error {
			b.guard(what, func() { loop(gctx) })
			return nil
		})
	}
	if b.instance != nil {
		g.Go(func() error {
			if err := b.instance.RunStats(gctx); err != nil && !errors.Is(err, publisher.ErrStatsOff) && !errors.Is(err, context.Canceled) {
				b.logger.Warn("bridge.stats", slog.String("err", err.Error()))
			}
			return nil
		})
	}
	for _, d := range b.devices {
		// One drain goroutine per device: entity-state publishes are
		// decoupled from the appliance receive loop and one device's
		// stuck publish never blocks another (docs/05-resilience.md).
		// safePublish gives it the same panic blast-radius guarantee as
		// the device worker.
		g.Go(func() error {
			d.pub.run(gctx, b.safePublish)
			return nil
		})
		g.Go(func() error {
			return d.run(gctx, b)
		})
	}
	b.logger.Info("bridge.started", slog.Int("devices", len(b.devices)))
	err = g.Wait()
	b.logger.Info("bridge.stopped")
	return err
}

// PublishOnline is the (re)connect hook: it rebuilds the Home Assistant
// plane for the new broker connection, announces `<name>/connected` at the
// level the appliances warrant and `<name>/info`, replays the status items
// and then re-asserts what changed while the broker was away — each
// appliance's link items and its current feature values.
//
// All of it belongs to the connection rather than to the process. The
// discovery runtime's superseded/declared/announced maps and the state
// plane's dedup cache are statements about a BROKER, and a reconnect may
// be to one that applied none of them — see haplane.Plane.Reconnect.
func (b *Bridge) PublishOnline(ctx context.Context) {
	b.plane.Reconnect()
	if err := b.plane.AnnounceOnline(ctx); err != nil {
		b.logger.Log(ctx, b.publishLevel(), "bridge.online_failed", slog.String("err", err.Error()))
		b.noteFailed()
	}
	b.announceInfo(ctx)
	select {
	case b.connected <- struct{}{}:
	default:
	}
	// Off the hook's goroutine: mqtt.Lifecycle runs OnConnect callbacks
	// inline on the reconnect loop, and a callback that blocks stalls every
	// later reconnect attempt. The status replay is one publish per item,
	// and the discovery republish is a snapshot window and a ~460 KB
	// document per appliance.
	go b.guard("reconnect", func() {
		b.subscribe() //nolint:contextcheck // the subscriptions live as long as Run, not as this connection
		b.republishStatus(ctx)
		// After the replay, never before it: the replay re-sends what the
		// broker last accepted, which for a value that changed during the
		// outage is the value before it. See [Bridge.reassertLink].
		for _, d := range b.devices {
			b.reassertLink(d) //nolint:contextcheck // each publish is bounded by publishTimeout on purpose, like onState's
			b.requeueValues(d)
		}
		b.republishDiscovery(ctx)
	})
}

// republishStatus re-sends every status item on the new connection, with
// its original `ts` (mqtt-smarthome 2.0 §3.2: "again after every broker
// reconnect, so the broker's retained state is complete").
func (b *Bridge) republishStatus(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, bundlePublishTimeout)
	defer cancel()
	if n, err := b.plane.RepublishStatus(rctx); err != nil {
		b.logger.Log(ctx, b.publishLevel(), "bridge.status_replay", slog.Int("sent", n), slog.String("err", err.Error()))
		b.noteFailed()
	}
}

// republishDiscovery re-publishes every appliance's device document.
//
// The (re)connect hook above, [Bridge.settle] for what was held back until the
// one-shot refresh and, for the announcement a broker retained, the Home
// Assistant birth handler (see [Bridge.subscribeBirth]) all call it, rather
// than each looping over the devices itself. [Bridge.resendDiscovery], the
// answer to a Home Assistant that has just started, waits for the same gate. That is not tidiness. The gate below — waiting for
// `started`, so the one-shot HASS_DISCOVERY_REFRESH migration cannot be
// raced — is an invariant of the DAEMON, not of one caller, and the birth
// handler used to walk past it: Home Assistant's status topic is retained,
// so the broker replays `online` inline on the SUBSCRIBE that Run performs
// before the refresh runs. The mutex additionally serialises the two
// callers against each other, so one pass's document write can no longer
// land between the other's retraction and the runtime bookkeeping behind
// it.
//
// This is also the other half of the dedup-gate question, and it is the half
// that is easy to answer wrongly by doing nothing. Plane.Reconnect throws
// the discovery runtime away, so the gate that would suppress a repeat
// publish is OPEN on the new connection — but an open gate that nothing
// walks through publishes exactly as little as a closed one. Nothing else
// re-drives discovery on a reconnect: onState publishes when an APPLIANCE
// connects, which a broker reconnect does not disturb, and the Home
// Assistant birth handler fires when HOME ASSISTANT restarts, which it also
// does not. So a broker that came back without its retained store — a
// restart without persistence, a failover to a fresh node — kept every
// appliance's entities missing until the daemon itself was restarted. With one document per appliance instead
// of 687 topics it costs the whole fleet at once rather than piecemeal.
//
// publisher.Runtime.Republish is deliberately NOT the mechanism here, as it is
// for a Home Assistant that starts ([Bridge.resendDiscovery]). It re-sends
// the bytes the runtime cached, which is the wrong half: the runtime here is
// brand new and has cached nothing, and more importantly a cached replay
// would skip the supersede step that retracts the per-entity configs — the
// step whose completeness on THIS connection is the entire point of
// rebuilding the runtime. Re-running the publish re-runs both.
func (b *Bridge) republishDiscovery(ctx context.Context) {
	if b.hass == nil || b.discoveryStopped.Load() {
		return
	}
	select {
	case <-b.started:
	case <-ctx.Done():
		return
	}
	b.republishPending.Store(true)
	b.republishMu.Lock()
	defer b.republishMu.Unlock()
	if !b.republishPending.CompareAndSwap(true, false) {
		return // a pass that started after this request was made has done the work
	}
	b.republishPasses.Add(1)
	for _, d := range b.devices {
		if ctx.Err() != nil {
			return
		}
		b.publishDiscovery(ctx, d)
	}
}

// StopDiscovery stops this daemon writing discovery, permanently.
//
// Call it before the final retained `connected` 0 marker. That marker is the
// only availability signal a graceful shutdown produces at all — a clean
// DISCONNECT suppresses the Last Will — and two things here START a
// discovery pass that outlives the call that started it: the Home
// Assistant birth handler, which reacts to a message that can arrive at any
// moment, and the (re)connect hook. Both run [Bridge.republishDiscovery],
// which reads the flag this sets before it waits on anything, so a pass
// requested during shutdown returns instead of parking on a gate that may
// never open. Either landing after the offline
// marker writes "online"-era configs to a broker this daemon has already
// told Home Assistant it left, and a retained config is not a transient
// mistake.
//
// publisher.Runtime.Close does NOT cover this, and the comment that said it
// did was describing a drain this daemon does not have: the runtime's
// birth-replay worker exists only once publisher.Runtime.WatchBirth has been
// called, and this daemon watches Home Assistant's birth topic itself (see
// subscribeBirth). Close is kept because the runtime is the library's to
// finish with, not because it closes this window.
func (b *Bridge) StopDiscovery() { b.discoveryStopped.Store(true) }

// stopCommands drains the command router.
//
// The timeout is its own, deliberately not derived from Run's context:
// that context is already cancelled when this runs, and a Stop on a
// cancelled context would abandon a handler mid-write rather than let it
// finish. Stop blocks on whatever a handler is currently doing, which is
// the point — a command accepted and then dropped is a button press that
// did nothing, with no error anywhere to explain it.
func (b *Bridge) stopCommands() {
	b.subMu.Lock()
	router := b.commands
	b.commands = nil // nothing starts it from here on
	b.subMu.Unlock()
	if router == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandDrainTimeout)
	defer cancel()
	if err := router.Stop(ctx); err != nil {
		b.logger.Warn("bridge.command_stop", slog.String("err", err.Error()))
	}
}
