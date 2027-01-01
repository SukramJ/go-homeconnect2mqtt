// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

// Command homeconnect2mqtt is the daemon entry point: it bridges local
// Home Connect appliances to MQTT. This file owns flag parsing, logging
// setup, dependency wiring and process lifecycle.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/SukramJ/go-bridgeui"
	"github.com/SukramJ/go-bridgeui/diagreport"
	"golang.org/x/sync/errgroup"

	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"

	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/bridge"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/config"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/diag"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/haplane"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/hass"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/layout"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/mapping"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/state"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/version"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/web"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("homeconnect2mqtt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		configPath  = fs.String("config", "", "path to config.yaml (auto-located when empty)")
		devicesPath = fs.String("devices", "devices.yaml", "path to the device inventory file")
		mappingPath = fs.String("mapping", "mapping.yaml", "path to the optional enrichment catalogue")
		showVersion = fs.Bool("version", false, "print version and exit")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		_, _ = fmt.Fprintln(stderr, version.String())
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, *configPath, *devicesPath, *mappingPath, stderr); err != nil {
		if errors.Is(err, context.Canceled) {
			return 0 // graceful shutdown
		}
		_, _ = fmt.Fprintln(stderr, "fatal:", err)
		return 1
	}
	return 0
}

// mqttStarter is the subset of [*mqtt.Lifecycle] startMQTT drives.
type mqttStarter interface {
	Start(ctx context.Context) error
}

// startMQTT retries the first broker connect with bounded backoff: a broker
// that is still booting next to this daemon, as after a power cut, is not a
// configuration error. Lifecycle.Start makes one attempt and reconnects only
// after a first success. A broker URL nothing can dial is returned at once.
//
// firstFailure sees the first failed attempt.
func startMQTT(ctx context.Context, lc mqttStarter, backoff, maxBackoff time.Duration, logger *slog.Logger, firstFailure func(error)) error {
	for first := true; ; first = false {
		err := lc.Start(ctx)
		if err == nil || errors.Is(err, mqtt.ErrBadBrokerURL) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if first {
			firstFailure(err)
		}
		logger.Warn("mqtt_start_retry",
			slog.String("err", err.Error()),
			slog.Duration("retry_in", backoff))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, maxBackoff)
	}
}

// stopLimit is what the whole end of the daemon may take, counted from the
// signal: docker kills after ten seconds. The command router and the web server
// use up to five of them; stopRest is what is left for the rest in any case.
const (
	stopLimit = 9 * time.Second
	stopRest  = 3 * time.Second
)

// serve wires the daemon and runs it until ctx ends, the maintenance restart
// ends it or a component fails.
//
// The appliances and the web page start first and the broker connects beside
// them, so a missing broker is something the page can say.
func serve(ctx context.Context, configPath, devicesPath, mappingPath string, stderr io.Writer) (err error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// A LevelVar rather than a level, because the level is no longer fixed
	// for the life of the process: `<name>/maintenance/set/loglevel`
	// (mqtt-smarthome 2.0 §7) moves it at runtime. It governs the console
	// only: the capture keeps every debug record for the diagnostic
	// reports, whatever the level.
	var level slog.LevelVar
	// RedactAttr enforces the redaction contract at the handler: attrs
	// keyed like secrets (psk/iv/serialNumber/mac/shipSki/deviceID,
	// docs/03-profile-format.md §6) are masked before they reach the log.
	// The capture's redactor does the same for the reports, and also
	// scrubs every known secret value from every text.
	redactor := diagreport.NewRedactor()
	redactor.AddSecretKey(diag.SecretKeys...)
	console := slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: &level, ReplaceAttr: profile.RedactAttr})
	capture := diagreport.NewCapture(console, diagreport.CaptureOptions{Redactor: redactor})
	logger := slog.New(capture)
	// Route slog.Default() through the same guard: library fallbacks (e.g.
	// a nil SessionConfig.Logger) must not bypass redaction.
	slog.SetDefault(logger)
	logger.Info("starting", slog.String("version", version.Version))

	var cfgRef atomic.Pointer[config.Config]
	var connTypes atomic.Pointer[[]string]
	// heads carries each kept report's head to `<name>/maintenance/report`
	// once the broker is up, without holding up the operation.
	heads := diagreport.NewHeads()
	heads.Logger = logger
	reportOpts := diagreport.Options{
		Dir:         diag.Dir(os.Getenv),
		Bridge:      diag.Bridge(),
		Capture:     capture,
		Catalog:     diag.Catalog(),
		Classifiers: []diagreport.Classifier{diag.Classify, bridge.Classify},
		Describe:    diag.Describe,
		Environment: diag.Environment(cfgRef.Load, func() []string {
			if p := connTypes.Load(); p != nil {
				return *p
			}
			return nil
		}),
		OnReport: heads.Offer,
		Logger:   logger,
	}
	reports, err := diagreport.Open(reportOpts)
	if err != nil {
		return err // Open returns no error; this is for a go-bridgeui that would
	}
	startup := reports.Begin(diagreport.KindStartup, diagreport.Begin{Trigger: "start", Global: true})
	defer func() { startup.Finish(err) }()
	diag.IdentifyHost(startup)

	step := startup.Step(diag.StepConfig)
	cfg, err := loadConfig(configPath)
	if ve, ok := errors.AsType[*config.ValidationError](err); ok && ve.Config != nil {
		// The report of a refused configuration quotes it.
		redactor.AddSecret(diag.Secrets(ve.Config)...)
		diag.IdentifyConfig(startup, ve.Config)
	}
	step.End(err)
	if err != nil {
		return err
	}
	cfgRef.Store(cfg)
	redactor.AddSecret(diag.Secrets(cfg)...)
	diag.IdentifyConfig(startup, cfg)
	if cfg.Debug {
		level.Set(slog.LevelDebug)
	}
	for _, key := range cfg.Removed {
		logger.Warn("config.key_removed", slog.String("option", key),
			slog.String("note", config.RemovedKeyNote(key)+"; the key is ignored"))
	}
	inst, err := layout.New(cfg.MQTTTopic)
	if err != nil {
		return fmt.Errorf("config: MQTT_TOPIC: %w", err)
	}

	step = startup.Step(diag.StepDevices)
	specs, unusable, err := loadDeviceSpecs(devicesPath, func(dc *profile.DeviceConfig) {
		redactor.AddSecret(dc.PSK64, dc.IV64)
		diag.IdentifyDevice(startup, dc)
	}, logger)
	step.End(err)
	if err != nil {
		return err
	}
	types := make([]string, 0, len(specs))
	for i := range specs {
		startup.Identify("device", specs[i].Description.HaID)
		types = append(types, string(specs[i].Config.ConnectionType))
	}
	connTypes.Store(&types)
	startup.Env("devices", strconv.Itoa(len(specs)))

	// The daemon's own `connected` topic and the whole Home Assistant
	// publish plane.
	//
	// The ordering here is a knot and the placeholder transport is what
	// unties it: the Last Will is part of CONNECT, so the MQTT client
	// needs publisher.Runtime.Will BEFORE it exists — while the runtime
	// needs a transport wrapping that very client. The plane is therefore
	// built over haplane.Transport and the real adapter wired into it
	// below, before the lifecycle starts.
	//
	// The status topic is <MQTT_TOPIC>/connected (mqtt-smarthome 2.0
	// §3.1): 0 by the Last Will and on a graceful stop, 1 while no
	// appliance is reachable, 2 while one is. It moved there from
	// <MQTT_TOPIC>/status in 0.15.0, and the migration sweep clears the old
	// one. It is bridge-level and not under a device because this daemon
	// mirrors several appliances over one broker connection.
	//
	// Both StatusTopic and Layout are stated, and that IS the assertion:
	// publisher.New fills an empty StatusTopic from the layout and refuses
	// one that disagrees with it. Every discovery payload declares this
	// same string as its bridge-level availability source, so the two
	// sides cannot drift — under `availability_mode: all` a typo would
	// grey out the whole fleet with nothing on the wire naming the cause.
	haLink := &haplane.Transport{}
	// The broker's Maximum Packet Size is read through a holder filled in
	// below, for the same ordering reason haLink exists: the plane must be
	// built before the client, because the client's Last Will comes off the
	// plane. An atomic rather than a plain variable because the hook is
	// called from every device worker's publish path while this goroutine
	// is still wiring; it answers "not known" until the client exists,
	// which is the same answer as a link that has not connected.
	var clientRef atomic.Pointer[mqtt.TCPClient]
	brokerMax, measure := clientHooks(&clientRef)
	plane := haplane.New(haLink, haPlaneConfig(cfg, inst, brokerMax, measure, logger))
	will, err := plane.Will()
	if err != nil {
		return fmt.Errorf("mqtt: last will: %w", err)
	}

	clientCfg, err := mqttClientConfig(cfg, will, logger)
	if err != nil {
		return err
	}
	client := mqtt.NewTCPClient(clientCfg)
	clientRef.Store(client)
	lc := mqtt.NewLifecycle(mqtt.LifecycleConfig{
		InitialBackoff: cfg.ReconnectInitialDuration(),
		MaxBackoff:     cfg.ReconnectMaxDuration(),
		Jitter:         cfg.ReconnectJitterDuration(),
		Logger:         logger,
	}, client)
	breaker := mqtt.NewBreaker(client, breakerConfig(logger))
	resetBreakerOnConnect(lc, breaker)
	haLink.Wire(haPlaneTransport(plane, breaker, client))

	// The MQTT surface handed to the bridge, same split.
	session := mqtt.SplitClient(breaker, client)

	var disc *hass.Discovery
	if cfg.HASSEnable {
		disc = hass.New(plane, cfg.HASSBaseTopic, cfg.MQTTTopic, cfg.Language, cfg.HASSDiscovery == "curated", logger)
		mstep := startup.Step(diag.StepMapping)
		cat, merr := mapping.Load(mappingPath)
		mstep.End(merr) // tolerated: discovery runs without the enrichment
		if merr != nil {
			logger.Warn("mapping.load", slog.String("err", merr.Error()))
		} else {
			disc.SetEnricher(cat)
			logger.Info("mapping.loaded", slog.Int("features", cat.Len()))
		}
	}

	var store *state.Store
	if cfg.WebEnable {
		store = state.New()
	}

	// `<name>/info` and the maintenance topics. The restart is the same
	// graceful shutdown SIGTERM starts — stop cancels ctx, the deferred
	// shutdown publishes `connected` 0, and run exits 0 — and it is only
	// honoured where a supervisor restarts the process afterwards.
	// `maintenance/set/report` cuts a device report; the profile reader is
	// the bridge's, set below before the router starts.
	deviceReports := &bridgeui.DeviceReports{Store: reports, Logger: logger}
	instance := publisher.NewInstance(haLink,
		instanceConfig(cfg, inst, len(specs), &level, stop, reportCommand(ctx, deviceReports), logger))

	br, err := bridge.New(bridge.Deps{ //nolint:contextcheck // a publish of a state has its own time limit
		Config: cfg, MQTT: session, Logger: logger,
		Devices: specs, HASS: disc, State: store, Plane: plane,
		Instance: instance, Reports: reports, MQTTConnected: client.IsConnected,
	})
	if err != nil {
		return err
	}
	unusable = append(unusable, br.Unusable()...)
	for _, u := range unusable {
		logger.Error("homeconnect2mqtt.appliance_unusable", slog.String("device", u.Name), slog.String("err", u.Err.Error()),
			slog.String("consequence", "the bridge runs without this appliance; repair its entry and restart the bridge"))
		startup.Finding(diagreport.Finding{Check: diag.CheckAppliance, Result: diagreport.FindingFail, Detail: u.Err.Error()})
	}
	deviceReports.Onboarding = br.Onboarding()

	// Registered before Start so the very first connect takes it too, and
	// on EVERY (re)connect rather than only at boot: the broker publishes
	// the will on the drop, so a reconnected daemon that does not
	// re-announce stays offline in Home Assistant while happily publishing
	// state nobody displays. PublishOnline also rebuilds the discovery
	// runtime and opens the state plane's dedup gate, both of which
	// describe a broker connection rather than this process.
	lc.OnConnect(br.PublishOnline)
	g, gctx := errgroup.WithContext(ctx)
	var ended atomic.Int64 // when gctx was done
	context.AfterFunc(gctx, func() { ended.Store(time.Now().UnixNano()) })
	if cfg.WebEnable {
		webSrv := web.New(web.Config{
			Bind: cfg.WebBind, User: cfg.WebUser, Password: cfg.WebPassword, App: cfg,
			AllowedHosts: cfg.WebAllowedHosts, TrustedProxies: cfg.TrustedProxies(), AllowedPeers: cfg.AllowedPeers(),
			Reports: reports, Onboarding: br.Onboarding(), Unusable: unusable,
		},
			store, br,
			web.VersionInfo{Version: version.Version, Commit: version.Commit, BuildDate: version.BuildDate},
			client.IsConnected, logger)
		g.Go(func() error { return webSrv.Run(gctx) })
	}
	g.Go(func() error { return br.Run(gctx) })
	// The first failure ends the start report, the retries go on: a broker
	// that never answers leaves a report that says why.
	step = startup.Step(diag.StepMQTT)
	g.Go(func() error {
		err := startMQTT(gctx, lc, time.Second, 30*time.Second, logger, func(err error) {
			step.End(err)
			startup.Finish(err)
		})
		step.End(err)
		if err != nil {
			return fmt.Errorf("mqtt: %w", err)
		}
		startup.Finish(nil)
		if instance.Maintenance() {
			go func() {
				_ = heads.Run(gctx, func(ctx context.Context, body []byte) error {
					return instance.PublishMaintenance(ctx, body, "report")
				})
			}()
		}
		return nil
	})
	err = g.Wait()

	left := stopLimit
	if at := ended.Load(); at != 0 {
		left = max(stopLimit-time.Since(time.Unix(0, at)), stopRest)
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), left)
	defer cancel()
	if client.IsConnected() {
		// Past an open breaker, which would keep back just this message.
		breaker.Reset()
		shutdownHAPlane(stopCtx, br, plane, logger)
	}
	_ = lc.Stop(stopCtx)
	waitFor(stopCtx, deviceReports.Wait)
	return err
}

// waitFor runs wait, but no longer than ctx lasts.
func waitFor(ctx context.Context, wait func()) {
	done := make(chan struct{})
	go func() {
		wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// haTransport is the transport the Home Assistant plane publishes and
// subscribes through.
//
// A function rather than a literal inside serve() for the same reason
// mqttClientConfig is one: serve needs a broker and cannot be driven by a
// test, so a policy spelled inline there is a policy nothing checks. This
// one carries two, and both are deliberate:
//
//   - Publish through the breaker, subscribe around it. Subscriptions are
//     startup-path calls with their own SUBACK-bounded wait and must not
//     be rejected during a publish-side broker brownout.
//   - The two availability markers on statusTopic bypass the breaker, as
//     they always have. See haplane.BypassFor for why that asymmetry is
//     load-bearing rather than an oversight.
//
// haPlaneTransport wires the plane's transport, deriving the bypass topic
// from the PLANE rather than rendering it a second time.
//
// It takes the plane rather than the topic for the reason go-mtec2mqtt's
// review gave for the same shape: a function handed the finished string can
// only ever be tested against the string the test hands it, so the
// derivation — the part that can be wrong — is not covered. serve() cannot
// be driven, so the derivation has to live somewhere that can be.
//
// publisher.New has already reconciled haplane.Config.StatusTopic against
// the layout and refused them if they disagreed, so the plane's answer is
// the one string that cannot drift from the one the Last Will writes and
// every discovery payload names. Spelling the `connected` topic here a
// second time is how the two come apart — and when they do, the
// availability markers silently rejoin the circuit breaker, a drop opens
// it, the reconnect's first act is refused with ErrCircuitOpen, and every
// entity sits unavailable under `availability_mode: all`. That
// has happened once (#44).
func haPlaneTransport(plane *haplane.Plane, breaker mqtt.Publisher, client mqtt.Client) publisher.Transport {
	return haTransport(plane.StatusTopic(), breaker, client)
}

func haTransport(statusTopic string, breaker mqtt.Publisher, client mqtt.Client) publisher.Transport {
	return haplane.BypassFor(statusTopic,
		hagomqtt.Split(breaker, client),
		hagomqtt.Transport(client))
}

// discoveryStopper is the one thing [shutdownHAPlane] needs from the
// bridge. An interface rather than *bridge.Bridge so the ordering below can
// be driven without a Home Connect appliance and a broker.
type discoveryStopper interface{ StopDiscovery() }

// shutdownHAPlane takes the Home Assistant plane down in the order the
// order matters in.
//
// Stop discovery FIRST. The retained `connected` 0 marker is the only
// availability signal a graceful shutdown produces at all — a clean
// DISCONNECT suppresses the Last Will — and a discovery publish landing
// after it writes "online"-era retained configs to a broker this daemon has
// already told Home Assistant it left. Two things here publish
// asynchronously and outlive the call that started them: the Home Assistant
// birth handler, which reacts to a message that can arrive at any moment,
// and the (re)connect republish.
//
// publisher.Runtime.Close is NOT what closes that window, and the comment
// that used to stand at the call site said it was. Close drains the
// runtime's birth-replay worker, and that worker exists only once
// publisher.Runtime.WatchBirth has been called — this daemon watches the
// birth topic itself (internal/bridge's subscribeBirth), so it is never
// created and the call is inert. It is kept because the runtime is the
// library's to finish with, and because the day WatchBirth is adopted the
// drain must already be in the right place.
//
// It is a function rather than three lines inside serve()'s defer for the
// reason every other policy here is one: serve() needs a broker and an
// appliance and cannot be driven, so an ordering spelled there is an
// ordering nothing checks.
func shutdownHAPlane(ctx context.Context, br discoveryStopper, plane *haplane.Plane, logger *slog.Logger) {
	br.StopDiscovery()
	plane.Close()
	if err := plane.AnnounceOffline(ctx); err != nil {
		logger.Warn("homeconnect2mqtt.offline_failed", slog.String("err", err.Error()))
	}
}

// breakerConfig is the circuit breaker between the bridge and the broker:
// during a degraded-broker phase (TCP link up, acks missing) publishes fail
// fast with mqtt.ErrCircuitOpen instead of each stalling on the ack
// timeout, and bounded half-open probes test recovery. Defaults: 5
// consecutive broker-side failures open the circuit, recovery is probed
// after 30s. The lifecycle's reconnect loop stays in charge of the link
// itself. A function rather than a literal inside serve() for the reason
// haPlaneConfig is one: serve() cannot be driven by a test.
//
// SlowPublish is what lets it see a degraded broker at all: a state
// publish runs under a 5 s deadline (internal/bridge publishTimeout),
// below the client's 20 s AckTimeout, so against a broker that stops
// acknowledging it ends with context.DeadlineExceeded, never with
// mqtt.ErrAckTimeout — and a deadline is neutral unless SlowPublish is set.
// See breakerSlowPublish.
func breakerConfig(logger *slog.Logger) mqtt.BreakerConfig {
	return mqtt.BreakerConfig{
		SlowPublish: breakerSlowPublish,
		OnStateChange: func(from, to mqtt.BreakerState) {
			logger.Warn("homeconnect2mqtt.mqtt_breaker_state",
				slog.String("from", from.String()),
				slog.String("to", to.String()))
		},
	}
}

// clientHooks are the plane's two broker hooks, read through ref, which
// serve() fills once the client exists (the plane is built first, because
// the client's Last Will comes off it): the broker's advertised Maximum
// Packet Size and the size of the PUBLISH the client would send.
func clientHooks(ref *atomic.Pointer[mqtt.TCPClient]) (
	brokerMax func() (uint32, bool),
	measure func(topic string, payload []byte, qos byte) (int, error),
) {
	return func() (uint32, bool) { return brokerMaxPacketSize(ref.Load()) },
		func(topic string, payload []byte, qos byte) (int, error) {
			return publishSize(ref.Load(), topic, payload, qos)
		}
}

// breakerSlowPublish is mqtt.BreakerConfig.SlowPublish: a publish that
// ends on its caller's deadline after running at least this long counts
// toward opening the circuit. It sits below the bridge's 5 s publish
// deadline, so a state publish that waited out its whole deadline counts,
// and far above a healthy broker's acknowledgement time, so a merely slow
// broker does not open the circuit.
const breakerSlowPublish = 4 * time.Second

// haPlaneConfig builds the Home Assistant publish plane's configuration.
//
// A function rather than a literal inside serve() for the reason
// mqttClientConfig and haTransport are functions: serve needs a broker and
// an appliance and cannot be driven by a test, so a value spelled there is
// a value nothing checks. That is not a style preference — go-mtec2mqtt's
// equivalent step spelled publisher.Config.LegacyEntityTopics once in
// main.go and once in its test fixture, and dropping it from the
// composition root was caught by nothing at all, because the fixture went
// on stating the right thing while the daemon published into a tree it had
// retracted nothing from (go-mtec2mqtt#53).
//
// Every field this daemon depends on is therefore stated HERE, once, and
// asserted off this function. Note what is deliberately NOT stated:
// publisher.Config.LegacyEntityTopics stays nil, which means the
// five-segment publisher.LegacyTopicWithNodeID form alone — the form this
// bridge publishes, 687 of 687 on the test appliance.
// Naming any form REPLACES that default rather than extending it, so the
// well-meant addition of a second shape would silently stop retracting the
// first. TestThePlaneStatesTheDefaultLegacyTopicForm reads that back off
// this value.
func haPlaneConfig(
	cfg *config.Config,
	inst layout.Instance,
	brokerMax func() (uint32, bool),
	publishSize func(topic string, payload []byte, qos byte) (int, error),
	logger *slog.Logger,
) haplane.Config {
	return haplane.Config{
		Prefix:              cfg.HASSBaseTopic,
		StatusTopic:         inst.Connected(),
		Layout:              hass.NewLayout(inst),
		QoS:                 haplane.QoS(cfg.QoSLevel()),
		SetFilter:           inst.SetFilter(),
		BrokerMaxPacketSize: brokerMax,
		PublishSize:         publishSize,
		BirthTopic:          cfg.HASSBirthTopic,
		Logger:              logger,
	}
}

// projectName is `info.name`: the Go project, deliberately not
// `homeconnect2mqtt`, which is hobbyquaker's npm package — a management
// tool would offer its npm releases as updates for this daemon
// (openccu-loom ADR 0083).
const projectName = "go-homeconnect2mqtt"

// supervisedEnv is the operator's explicit answer to "does something
// restart this process after a clean exit": 1/true or 0/false. Unset
// leaves it to detection (Kubernetes, a container marker).
const supervisedEnv = config.EnvPrefix + "SUPERVISED"

// instanceConfig builds `<name>/info` and the maintenance topics' policy.
// A function rather than a literal inside serve() for the reason every
// other policy here is one: serve() cannot be driven by a test.
func instanceConfig(
	cfg *config.Config,
	inst layout.Instance,
	appliances int,
	level *slog.LevelVar,
	shutdown func(),
	report publisher.MaintenanceHandler,
	logger *slog.Logger,
) publisher.InstanceConfig {
	return publisher.InstanceConfig{
		Layout:  hass.NewLayout(inst),
		Name:    projectName,
		Version: version.Version,
		Extra: map[string]any{
			"commit":     version.Commit,
			"build_date": version.BuildDate,
			"appliances": appliances,
			"language":   cfg.Language,
		},
		MaintenanceDisabled: !cfg.MaintenanceEnabled(),
		SetLogLevel:         publisher.LevelVarSetter(level),
		Supervised:          publisher.DetectSupervised(supervisedEnv),
		Shutdown:            shutdown,
		StatsInterval:       publisher.StatsInterval(cfg.StatsIntervalSeconds()),
		Commands:            map[string]publisher.MaintenanceHandler{"report": report},
		Logger:              logger,
	}
}

// reportCommand is `<name>/maintenance/set/report`: the payload names an
// appliance as its topics do, and its device report is cut in the
// background under the daemon's ctx — the handler's own ends when it
// returns — one at a time.
func reportCommand(ctx context.Context, reports *bridgeui.DeviceReports) publisher.MaintenanceHandler {
	return func(_ context.Context, v publisher.SetValue) { reports.Request(ctx, v.Text) }
}

// brokerMaxPacketSize reports the largest packet the BROKER said it would
// accept, and whether that answer is known.
//
// It reads mqtt.ConnectResult.MaximumPacketSize, the MQTT 5.0 Maximum
// Packet Size property (0x27) off the CONNACK. It is emphatically not
// mqtt.TCPConfig.MaximumPacketSize, which is the largest packet this CLIENT
// accepts INBOUND and defaults to 1 MiB regardless of what the broker will
// take; confusing the two is how a device document gets published against a
// limit nobody measured.
//
// Unknown is reported as unknown. A nil client, a connection that has not
// completed, an MQTT 3.1.1 link with no property block to carry the value,
// and a broker that deliberately set no limit all come back as "not known"
// or zero — and haplane.Plane publishes in every one of those cases. An
// unknown limit read as a small one would refuse the migration outright on
// every v3.1.1 broker.
func brokerMaxPacketSize(client *mqtt.TCPClient) (uint32, bool) {
	if client == nil {
		return 0, false
	}
	res, ok := client.ConnectResult()
	if !ok {
		return 0, false
	}
	return res.MaximumPacketSize, true
}

// publishSize is the size of the PUBLISH client would send for topic,
// payload and the wire QoS: mqtt.TCPClient.PublishSize, the client's own
// encoder on the client's protocol version, so the preflight measures what
// the broker's Maximum Packet Size is compared against. Before the client
// exists it measures as haplane does without a hook (an MQTT 5.0 encoding,
// the larger one); the preflight only runs once a connected client has
// named a limit, so that branch is a fallback, not a path.
func publishSize(client *mqtt.TCPClient, topic string, payload []byte, qos byte) (int, error) {
	if client == nil {
		n, err := haplane.PacketSize(topic, payload, qos)
		return int(n), err //nolint:gosec // a packet size fits an int
	}
	return client.PublishSize(topic, payload, mqtt.QoS(qos))
}

// mqttClientConfig builds the broker client configuration, including the
// Last Will. It is a function rather than a literal inside run() so the
// will — the one publish this daemon never makes itself — can be asserted
// off the value the transport is handed, rather than off the constants
// that went into it.
//
// Every field of the will is COPIED from publisher.Will and none is
// spelled again here. That is what makes the two halves agree by
// construction: the broker writes the same topic, the same payload and
// the same guarantee the runtime's own AnnounceOnline/AnnounceOffline
// use, and the same topic every discovery payload declares as its
// bridge-level availability source. A literal at this call site is
// exactly how a will nobody reads gets configured — which is the defect
// go-hamqtt's publisher package exists to stop reproducing, and which
// this daemon had before 0.15.0.
//
// It also builds the TLS configuration, at start rather than at the first
// dial, so an unreadable or unusable MQTT_TLS_CA stops the daemon with an
// error naming the file instead of surfacing as a reconnect loop.
func mqttClientConfig(cfg *config.Config, will publisher.Will, logger *slog.Logger) (mqtt.TCPConfig, error) {
	tlsCfg, err := mqttTLSConfig(cfg, logger)
	if err != nil {
		return mqtt.TCPConfig{}, err
	}
	return mqtt.TCPConfig{
		BrokerURL:  cfg.MQTTServer,
		TLSConfig:  tlsCfg,
		ClientID:   config.ClientID,
		Username:   cfg.MQTTLogin,
		Password:   cfg.MQTTPassword,
		CleanStart: true,
		Will: &mqtt.Will{
			Topic:   will.Topic,
			Payload: will.Payload,
			QoS:     mqtt.QoS(will.QoS),
			Retain:  will.Retain,
		},
		Logger: logger,
	}, nil
}

// mqttTLSConfig is the broker TLS configuration, or nil on a plaintext
// MQTT_SERVER. The scheme of MQTT_SERVER is what selects TLS; MQTT_TLS_CA
// and MQTT_TLS_INSECURE only refine it, so on a tcp:// server they have no
// effect. That is logged rather than refused: the connection is no less
// secure than the operator's URL asked for, and an add-on user switching
// between the Home Assistant MQTT service (whose ssl flag picks the scheme)
// and a plaintext broker should not have to clear the CA option first. The
// broker's hostname is the name the certificate is verified for.
func mqttTLSConfig(cfg *config.Config, logger *slog.Logger) (*tls.Config, error) {
	if !cfg.MQTTUsesTLS() {
		if cfg.MQTTTLSCA != "" || cfg.MQTTTLSInsecure {
			logger.Warn("config.mqtt_tls_ignored",
				slog.String("note", "MQTT_TLS_CA / MQTT_TLS_INSECURE have no effect while MQTT_SERVER is not ssl://, tls:// or mqtts://"))
		}
		return nil, nil
	}
	u, err := url.Parse(cfg.MQTTServer)
	if err != nil {
		return nil, fmt.Errorf("config: MQTT_SERVER: %w", err)
	}
	tlsCfg, err := mqtt.NewClientTLSConfigWithCA(u.Hostname(), cfg.MQTTTLSCA, cfg.MQTTTLSInsecure)
	if err != nil {
		return nil, fmt.Errorf("config: MQTT_TLS_CA: %w", err)
	}
	if cfg.MQTTTLSInsecure {
		logger.Warn("config.mqtt_tls_insecure",
			slog.String("note", "MQTT_TLS_INSECURE is on: the broker certificate is NOT verified, anyone on the path can impersonate the broker"))
	}
	return tlsCfg, nil
}

func loadConfig(configPath string) (*config.Config, error) {
	if configPath == "" {
		if located, ok := config.Locate(config.OSEnv{}); ok {
			configPath = located
		} else {
			return nil, errors.New("no config file found (pass --config)")
		}
	}
	cfg, err := config.LoadFile(configPath, config.OSEnv{})
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return cfg, nil
}

// loadDeviceSpecs reads the appliances, and those that cannot be used with the
// reason. It fails for a file nobody can read, for entries that clash and when no
// entry can be used. note gets every entry before anything else is done with it,
// those of a refused file included.
func loadDeviceSpecs(devicesPath string, note func(*profile.DeviceConfig), logger *slog.Logger) ([]bridge.DeviceSpec, []bridge.Unusable, error) {
	devices, err := profile.LoadDevices(devicesPath)
	for i := range devices {
		note(&devices[i])
	}
	if err != nil {
		return nil, nil, err
	}
	specs := make([]bridge.DeviceSpec, 0, len(devices))
	var unusable []bridge.Unusable
	var errs []error
	for i := range devices {
		desc, err := loadDescription(&devices[i], logger)
		if err != nil {
			unusable = append(unusable, bridge.Unusable{Name: devices[i].Name, Err: err})
			errs = append(errs, err)
			continue
		}
		specs = append(specs, bridge.DeviceSpec{Config: devices[i], Description: desc})
	}
	if len(specs) == 0 {
		return nil, nil, errors.Join(errs...)
	}
	return specs, unusable, nil
}

// loadDescription checks an entry and reads its appliance's description.
func loadDescription(dc *profile.DeviceConfig, logger *slog.Logger) (*profile.Description, error) {
	if err := dc.Validate(); err != nil {
		return nil, err
	}
	if dc.Description == "" {
		return nil, fmt.Errorf("device %q has no description path", dc.Name)
	}
	desc, err := profile.LoadDescriptionJSON(dc.Description, logger)
	if err != nil {
		return nil, fmt.Errorf("device %q: %w", dc.Name, err)
	}
	return desc, nil
}

// resetBreakerOnConnect closes the publish circuit breaker on every
// successful (re)connect, as go-mqtt v1.9.0's Breaker documentation
// recommends ("Call Breaker.Reset from Lifecycle.OnConnect to close it after
// a reconnect"): a connection drop fails every QoS 1/2 publish in flight
// with ErrConnectionLost at once, each counts, and with FailureThreshold or
// more in flight the circuit is open when the link is back — so the
// publishes of the reconnect would fail fast with ErrCircuitOpen until a
// recovery probe happened to succeed. Registered before every other
// OnConnect callback (they run in registration order), so the
// announcements of the reconnect already go through a closed circuit.
func resetBreakerOnConnect(lc *mqtt.Lifecycle, b *mqtt.Breaker) {
	lc.OnConnect(func(context.Context) { b.Reset() })
}
