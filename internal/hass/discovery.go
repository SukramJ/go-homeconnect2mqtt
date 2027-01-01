// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package hass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"sukramj.dev/go-hamqtt/discovery"
	"sukramj.dev/go-hamqtt/publisher"
	hatopic "sukramj.dev/go-hamqtt/topic"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/i18n"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/layout"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// ConfigWriter is the narrow slice of publisher.Runtime this package
// publishes retained discovery configs through.
//
// It is an interface declared here rather than the concrete type for two
// reasons. It keeps internal/hass — which renders — from importing the
// package that publishes, so the daemon can hold one runtime and hand the
// same one to the renderer, the state plane and the Last Will. And it
// takes no QoS and no retain flag, because neither is this package's to
// decide any more: a retained discovery config at the operator's MQTT_QOS
// is the runtime's policy, stated once in internal/haplane, rather than
// an argument every call site could get wrong.
//
// The bool reports whether the payload actually reached the broker. The
// runtime deduplicates against what it has already published, so a
// re-publish of an unchanged config writes nothing — on this bridge that
// is 687 retained writes per appliance per (re)connect that now cost one
// comparison each.
type ConfigWriter interface {
	Publish(ctx context.Context, topic string, payload []byte) (bool, error)

	// PublishBundle writes one appliance's retained device document,
	// retracting the per-entity configs it supersedes first and refusing
	// the whole migration if the broker would not accept a packet that
	// size. Both halves are haplane.Plane's; see there for why the refusal
	// has to happen before the retraction rather than after it.
	PublishBundle(ctx context.Context, b *discovery.Bundle) (bool, error)
}

// Enricher supplies operator-configured per-feature overrides (implemented by
// mapping.Catalog). Every lookup reports ok=false when nothing is configured,
// leaving the discovery heuristic in place.
type Enricher interface {
	LocalizedName(feature, lang string) (string, bool)
	DeviceClass(feature string) (string, bool)
	Unit(feature string) (string, bool)
	StateClass(feature string) (string, bool)
	EntityCategory(feature string) (string, bool)
	EnabledByDefault(feature string) (val, ok bool)
	Excluded(feature string) bool
}

// Discovery publishes Home Assistant MQTT discovery config payloads.
type Discovery struct {
	mqtt      ConfigWriter
	baseTopic string // discovery prefix, e.g. "homeassistant"
	rootTopic string // instance name (MQTT_TOPIC), e.g. "homeconnect"
	inst      layout.Instance
	lang      string // display language for friendly names ("de"/"en")
	curated   bool   // publish only the enabled-by-default (primary) set
	logger    *slog.Logger
	enrich    Enricher

	// curatedWarned keeps the curated-omission warning to one line per
	// appliance per process: the condition is a configuration, and the
	// document is re-published on every broker (re)connect and every Home
	// Assistant restart. See Discovery.warnCuratedOmissions.
	curatedMu     sync.Mutex
	curatedWarned map[string]bool
}

// SetEnricher installs an optional enrichment source.
func (d *Discovery) SetEnricher(e Enricher) { d.enrich = e }

// New builds a Discovery publisher. lang selects the friendly-name language;
// curated restricts discovery to the enabled-by-default (primary) entities.
func New(pub ConfigWriter, baseTopic, rootTopic, lang string, curated bool, logger *slog.Logger) *Discovery {
	if logger == nil {
		logger = slog.Default()
	}
	// The name is validated by internal/config long before this; a name
	// that still fails here renders no topic at all, which every payload
	// would show, and is said once rather than silently.
	inst, err := layout.New(rootTopic)
	if err != nil {
		logger.Error("hass.layout", slog.String("err", err.Error()))
	}
	return &Discovery{
		mqtt:      pub,
		baseTopic: strings.TrimRight(baseTopic, "/"),
		rootTopic: strings.TrimRight(rootTopic, "/"),
		inst:      inst,
		lang:      lang,
		curated:   curated,
		logger:    logger,
	}
}

// entityTopics are the topics a per-entity payload names.
//
// The per-entity builders below (PublishDevice, payloadFor, basePayload)
// publish nothing in production; they are the ORACLE
// the device document is proved against, and the pins in testdata/ are
// their output. They render the layout every release before 0.15.0
// published — layout.LegacyDevice and layout.LegacyBridge — and that is
// deliberate rather than stale: what they prove is that 0.15.0 moved the
// topic-bearing keys of every component and nothing else, and the
// identities in particular not at all.
// TestHamqttReproducesEveryPinnedPayloadOutsideTheConvention is where that
// comparison runs.
type entityTopics struct {
	state        string
	command      string
	availability string
	// bridge is the daemon's own status topic — the one the Last Will
	// writes, and the one every payload declares alongside the device
	// topic.
	bridge string
}

type deviceBlock struct {
	idPrefix string
	block    map[string]any
}

func (d *Discovery) topicsFor(device string, e *homeconnect.Entity) entityTopics {
	dt := layout.NewLegacyDevice(d.rootTopic, device)
	return entityTopics{
		state:        dt.State(e.Name(), e.UID()),
		command:      dt.Command(e.Name(), e.UID()),
		availability: dt.Availability(),
		bridge:       layout.LegacyBridge(d.rootTopic),
	}
}

func (d *Discovery) deviceBlockFor(device string, info profile.DeviceInfo) deviceBlock {
	id := "homeconnect_" + sanitize(device)
	model := info.Model
	if model == "" {
		model = info.Type
	}
	return deviceBlock{
		idPrefix: id,
		block: map[string]any{
			"identifiers":  []string{id},
			"manufacturer": info.Brand,
			"model":        model,
			"name":         device,
		},
	}
}

// applyEnrichment localizes the friendly name and applies catalogue overrides
// on top of the heuristic payload.
//
// A device_class override is applied only when the platform the entity landed
// on declares it. mapping.yaml has the classes of Home Assistant's `home_connect`
// integration, where thirteen of its features are BINARY sensors; whenever an appliance models one of them as anything but a
// read-only boolean this bridge classifies it as a `sensor`, and `sensor`
// declares none of `door`, `plug`, `connectivity`, `light` or
// `battery_charging`. Home Assistant then discards the entity whole, during
// schema validation, with nothing on the wire and nothing in a log to say so.
//
// The refusal leaves the HEURISTIC class in place rather than clearing the
// key, which is the same contract an absent catalogue entry has: an override
// that cannot be published is an override that did not apply. That is also
// what keeps an enum sensor's `options`, since the heuristic class it falls
// back to is `enum` and sanitizeForPlatform keys the options branch on it.
//
// sanitizeForPlatform still runs afterwards and still filters the same pair.
// This is not a replacement for it — the heuristic can produce a class the
// platform refuses too — it is the point at which the daemon can still say
// WHICH override it dropped and why.
func (d *Discovery) applyEnrichment(e *homeconnect.Entity, payload map[string]any, platform string) {
	if d.enrich == nil || e.Name() == "" {
		return
	}
	f := e.Name()
	if name, ok := d.enrich.LocalizedName(f, d.lang); ok {
		payload["name"] = name
	}
	if dc, ok := d.enrich.DeviceClass(f); ok {
		if deviceClassAllowed(platform, dc) {
			payload["device_class"] = dc
		} else {
			d.logRefusedDeviceClass(f, platform, dc)
		}
	}
	if unit, ok := d.enrich.Unit(f); ok {
		payload["unit_of_measurement"] = unit
	}
	if sc, ok := d.enrich.StateClass(f); ok {
		payload["state_class"] = sc
	}
	if ec, ok := d.enrich.EntityCategory(f); ok {
		if entityCategoryAllowed(platform, ec) {
			payload["entity_category"] = ec
		} else {
			d.logRefusedEntityCategory(f, platform, ec)
		}
	}
	if val, ok := d.enrich.EnabledByDefault(f); ok {
		if val {
			delete(payload, "enabled_by_default")
		} else {
			payload["enabled_by_default"] = false
		}
	}
}

// logRefusedDeviceClass names an operator override the target platform cannot
// carry. Home Assistant says nothing when it drops such an entity, which is
// the reason such classes stayed unnoticed in the shipped catalogue; this is
// the one place the daemon knows both halves of the pair.
func (d *Discovery) logRefusedDeviceClass(feature, platform, dc string) {
	d.logger.Warn("hass.device_class_refused",
		slog.String("feature", feature),
		slog.String("platform", platform),
		slog.String("device_class", dc),
		slog.String("action", "override dropped, heuristic class kept"))
}

// logRefusedEntityCategory names an operator entity_category the target
// platform cannot carry — `config` on a sensor or binary_sensor, or a value
// that is not a category at all. Home Assistant refuses the entity with one
// line in its own log naming an entity id the user has never seen; this is
// the place that knows which catalogue line caused it.
func (d *Discovery) logRefusedEntityCategory(feature, platform, ec string) {
	d.logger.Warn("hass.entity_category_refused",
		slog.String("feature", feature),
		slog.String("platform", platform),
		slog.String("entity_category", ec),
		slog.String("action", "override dropped, heuristic category kept"))
}

// localizeOptions translates a select's enum options to the configured display
// language so HA dropdown labels match the (also localized) published state,
// and orders them in that language. Uncatalogued values pass through
// unchanged, keeping options and state aligned.
func (d *Discovery) localizeOptions(payload map[string]any, platform string) {
	opts, ok := payload["options"].([]string)
	if !ok {
		return
	}
	loc := d.optionLabels(opts, platform)
	// Sort AFTER translating, not before. enumOptions sorts the raw
	// enumeration member names, which are English, so a German dropdown
	// used to come out ordered by its English originals: OperationState
	// read ["Auto", "Aus", "Ein"], i.e. Auto/Off/On. The user sees
	// only the left column.
	sortLocalized(loc)
	payload["options"] = loc
}

// optionLabels are the labels of codes in the display language. In a select
// they are distinct, because the label chosen there is mapped back to one code;
// a sensor only shows them.
func (d *Discovery) optionLabels(codes []string, platform string) []string {
	if platform == platformSelect {
		return i18n.EnumOptions(codes, d.lang)
	}
	out := make([]string, len(codes))
	for i, c := range codes {
		out[i] = i18n.EnumLabel(c, d.lang)
	}
	return out
}

func (d *Discovery) configTopic(platform, device string, e *homeconnect.Entity) string {
	return d.baseTopic + "/" + platform + "/" + sanitize(device) + "/" + featureKey(e) + "/config"
}

// disabledByDefault reports whether the built payload ends up disabled.
func disabledByDefault(payload map[string]any) bool {
	v, ok := payload["enabled_by_default"]
	if !ok {
		return false
	}
	b, _ := v.(bool)
	return !b
}

// PublishDevice emits a discovery config for every exposable entity of a
// device. Errors are logged, never fatal (publish what you can). It returns
// the set of config topics it published, so the caller can clear orphaned ones.
func (d *Discovery) PublishDevice(ctx context.Context, device string, info profile.DeviceInfo, entities []*homeconnect.Entity) map[string]bool {
	dev := d.deviceBlockFor(device, info)
	published := map[string]bool{}
	for _, e := range entities {
		if d.enrich != nil && e.Name() != "" && d.enrich.Excluded(e.Name()) {
			continue
		}
		platform, ok := classify(e)
		if !ok {
			continue
		}
		payload := payloadFor(e, platform, device, d.topicsFor(device, e), dev)
		d.applyEnrichment(e, payload, platform)
		d.localizeOptions(payload, platform)
		if platform == platformSensor && !numericValue(e) {
			dc, _ := payload["device_class"].(string)
			dc = textSensorClass(dc, e.Desc.IsEnum())
			delete(payload, "unit_of_measurement")
			delete(payload, "state_class")
			if dc == "" {
				delete(payload, "device_class")
			} else {
				payload["device_class"] = dc
			}
		}
		sanitizeForPlatform(payload, platform)
		// Curated mode: only publish the enabled-by-default (primary) entities.
		if d.curated && disabledByDefault(payload) {
			continue
		}
		b, err := json.Marshal(payload)
		if err != nil {
			d.logger.Warn("hass.marshal", slog.String("feature", e.Name()), slog.String("err", err.Error()))
			continue
		}
		topic := d.configTopic(platform, device, e)
		published[topic] = true
		if _, err := d.mqtt.Publish(ctx, topic, b); err != nil {
			d.logger.Warn("hass.publish", slog.String("topic", topic), slog.String("err", err.Error()))
		}
	}
	d.publishProgramControls(ctx, device, entities, dev, published)
	return published
}

// publishProgramControls emits synthetic Start/Stop buttons for appliances that
// run programs. The user chooses a program with the selected-program select
// and then presses Start, which starts it on the path that fits the appliance
// (docs/05-resilience.md FK-4); Stop aborts it.
//
// The payload shares basePayload and sanitizeForPlatform with the
// feature-derived entities. Three things stay deliberately different,
// and none of them is drift:
//
//   - payload_press is Home Assistant's own "PRESS", not the "true" a
//     command feature writes: handleProgramControl recognises the topic
//     and never writes a value.
//   - No entity_category and no enabled_by_default, i.e. enabled and
//     prominent. These two ARE the primary program controls — the same
//     status isPrimary already gives the active/selected-program entities
//     they operate — so the curated set keeps them, as it must: a curated
//     install that could stage a program but not start it is not a
//     smaller feature set, it is a broken one.
//   - No enrichment and no exclusion. Both are keyed on a feature name and
//     these back no feature, so there is nothing for the operator
//     catalogue to match. Excluding them is not currently expressible;
//     that is a gap in the catalogue's vocabulary, not a divergence
//     between the two builders, and it is left as it is.
func (d *Discovery) publishProgramControls(ctx context.Context, device string, entities []*homeconnect.Entity, dev deviceBlock, published map[string]bool) {
	hasProgram := false
	for _, e := range entities {
		if e.Desc.Kind == profile.KindActiveProgram || e.Desc.Kind == profile.KindSelectedProgram {
			hasProgram = true
			break
		}
	}
	if !hasProgram {
		return
	}
	dt := layout.NewLegacyDevice(d.rootTopic, device)
	controls := []struct{ key, nameEN, nameDE string }{
		{layout.ControlStartProgram, "Start program", "Programm starten"},
		{layout.ControlStopProgram, "Stop program", "Programm stoppen"},
	}
	t := entityTopics{
		command:      "", // no feature behind it; the control topic is its own
		availability: dt.Availability(),
		bridge:       layout.LegacyBridge(d.rootTopic),
	}
	for _, c := range controls {
		name := c.nameEN
		if d.lang == "de" {
			name = c.nameDE
		}
		// The same five common keys as every feature-derived entity, from
		// the same function, so a key added to one path cannot be silently
		// missing from the other.
		payload := basePayload(platformButton, device, c.key, name, t, dev)
		payload["command_topic"] = dt.ControlCommand(c.key)
		payload["payload_press"] = controlPressPayload
		// Run the same last-pass platform filter the derived entities get.
		// It is a no-op on these two today; that is the point — it stays a
		// no-op by construction rather than by nobody having added a key.
		sanitizeForPlatform(payload, platformButton)
		b, err := json.Marshal(payload)
		if err != nil {
			d.logger.Warn("hass.marshal", slog.String("feature", c.key), slog.String("err", err.Error()))
			continue
		}
		topic := d.baseTopic + "/button/" + sanitize(device) + "/" + c.key + "/config"
		published[topic] = true
		if _, err := d.mqtt.Publish(ctx, topic, b); err != nil {
			d.logger.Warn("hass.publish", slog.String("topic", topic), slog.String("err", err.Error()))
		}
	}
}

// BundleTopic is where this appliance's device document is retained:
// <HASS_BASE_TOPIC>/device/<slugify(device name)>/config.
//
// Exported because three readers outside the publish path need the exact
// string and a second derivation of it is how they drift. The
// HASS_DISCOVERY_REFRESH migration clears it; the operator documentation
// for a DOWNGRADE names it in a `mosquitto_pub -r -n` the user runs by
// hand; and a test compares both against the node id the renderer actually
// produces. go-mtec2mqtt documented the topic in five places and got it
// wrong in three, because the node id is the SLUG of the device name and
// not the name — here "Geschirrspüler" is addressed as `geschirrspuler`,
// which is neither the raw name nor merely its lower case.
func (d *Discovery) BundleTopic(device string) string {
	return publisher.BundleConfigTopic(d.baseTopic, d.BundleNodeID(device))
}

// BundleNodeID is the device document's node id — the third topic segment,
// and the key a parsed publisher.ConfigTopic reports for it.
//
// Exported so the tombstone read-back can look its own document up in what
// the snapshot window delivered without composing the topic a second time.
// It is slugify(<device name>), the same string
// [Discovery.hamqttContext]'s NodeID renders, which is neither the raw
// appliance name nor merely its lower case: "Geschirrspüler" is addressed
// as "geschirrspuler". TestTheBundleNodeIDIsTheOneTheTopicCarries is what
// keeps the two from drifting.
func (d *Discovery) BundleNodeID(device string) string { return sanitize(device) }

// BundleFilter is the MQTT filter that matches every device document under
// this daemon's discovery prefix, and nothing else.
//
// It is deliberately narrower than the orphan sweep's window
// (`<prefix>/+/+/config` and `<prefix>/+/+/+/config` since go-hamqtt
// v0.42.0). The tombstone read-back runs immediately before the one publish
// that cannot be undone, so what it costs on the wire is what the migration
// costs: this filter replays one retained message per appliance, where the
// sweep's window replays all 687 per-entity configs and the ~473 KB
// document as well. It
// is also what keeps the read-back's window distinguishable from the
// sweep's in a SUBSCRIBE list, which is where the sweep is pinned as having
// not run.
func (d *Discovery) BundleFilter() string { return d.baseTopic + "/device/+/config" }

// BundleNodeIDOf reads the node id back out of a device document topic,
// reporting false for anything that is not one under this prefix.
//
// It is publisher.ParseConfigTopic rather than a split on "/", because the
// question "is this a device document" is the library's to answer and
// getting it wrong here means reading a per-entity config as a document.
func (d *Discovery) BundleNodeIDOf(topic string) (string, bool) {
	t, ok := publisher.ParseConfigTopic(d.baseTopic, topic)
	if !ok || !t.Bundle || t.NodeID == "" {
		return "", false
	}
	return t.NodeID, true
}

// PublishDeviceBundle renders one appliance's device document and publishes
// it, retracting the per-entity configs it supersedes first.
//
// It returns the config topic it addressed and the error that stopped it,
// if any. The topic is returned even on a failure, because the caller has
// to be able to name what it did NOT publish.
//
// # Why every refusal here is a refusal to write anything at all
//
// The document and the retraction of the 687 per-entity configs it replaces
// are one migration, and Home Assistant forces their order: a retained
// per-entity config and a document carrying the same `unique_id` cannot
// coexist, and whichever arrives second is refused with a single
// `WARNING [mqtt.entity] Received a conflicting MQTT discovery message` and
// no entities. publisher.Runtime.PublishBundle therefore retracts first and
// publishes second, which means every failure mode between the two leaves
// the appliance with NO discovery config rather than with its old one.
//
// So each of the four gates below fails before the retraction:
//
//   - A render error. Nothing to publish, and a half-rendered document is
//     not a smaller fleet, it is a wrong one.
//   - An empty component set. A document with no components supersedes
//     nothing and declares nothing, so publishing it would retract nothing
//     and leave 687 orphans; but the state it describes — an appliance that
//     classified to zero entities — is a fault somewhere upstream, and
//     writing it to the broker turns that fault into a fleet-wide deletion
//     the moment the sweep runs.
//   - A BLOCKING discovery.Validate. A finding that names a component
//     withholds THAT component (omitted, never tombstoned) and publishes
//     the rest; only a finding about the document itself — the kind Home
//     Assistant refuses a whole document for — withholds the document. See
//     [Discovery.validateBundle]. An advisory ValidationError is logged and
//     published, because advisory means Home Assistant accepts it.
//   - A packet the broker will not take. That refusal lives in
//     haplane.Plane.PublishBundle, before the retraction, and is reported
//     here as haplane.ErrDocumentTooLarge.
//
// # prior, and what it adds
//
// prior is the component set the PREVIOUS document declared, read back from
// the broker once per connection — see [Discovery.BundleComponents] and
// internal/bridge's Bridge.priorComponentsFor. Every key it holds that this
// render does not produce is written into the document as a TOMBSTONE:
// `{"platform":"…"}`, the entry Home Assistant reads as a removal. A
// component this daemon stops publishing is therefore removed rather than
// stranded — which is what `HASS_DISCOVERY: curated` needed and did not
// have.
//
// A nil prior is exactly the old behaviour, and every failure direction of
// the read-back degrades to it. See the file comment in tombstone.go.
//
// The second return is the LIVE component set that was published: what the
// caller remembers as the previous state of the document it just wrote. It
// is nil on every refusal, because a document that was not written did not
// become anybody's previous document.
//
// The third is the per-entity config topics of every component that was
// WITHHELD from the published document (see [Discovery.publishBundle]): the
// caller's orphan sweep must leave them alone, because clearing a retained
// per-entity config deletes its entity exactly as a tombstone would.
func (d *Discovery) PublishDeviceBundle(
	ctx context.Context,
	device, haID string,
	info profile.DeviceInfo,
	entities []*homeconnect.Entity,
	prior map[string]discovery.Component,
) (topic string, live map[string]discovery.Component, withheld []string, err error) {
	b, err := d.BundleFor(device, haID, info, entities)
	if err != nil {
		d.logger.Error("hass.bundle_render", slog.String("device", device), slog.String("err", err.Error()))
		return "", nil, nil, err
	}
	if gone := ApplyTombstones(b, prior); len(gone) > 0 {
		d.logger.Info("hass.components_removed",
			slog.String("device", device), slog.Int("removed", len(gone)),
			slog.String("consequence",
				"no longer published; the document carries a platform-only entry for each, "+
					"which is how Home Assistant is told to delete the entity"))
	}
	topic, withheld, err = d.publishBundle(ctx, device, b)
	if err != nil {
		return topic, nil, nil, err
	}
	return topic, LiveComponents(b), withheld, nil
}

// ErrNotSent marks a document that passed every check here and that the publish
// plane or the broker did not take.
var ErrNotSent = errors.New("hass: device document not sent")

// publishBundle is PublishDeviceBundle's gates and its write, separated
// from the render so a test can drive them with a document of its own.
//
// Without that separation the blocking-validation gate is unreachable from
// a test: a document this daemon renders is never blocking (that is what
// #43 fixed), so the only way to assert that a blocking one is withheld is
// to hand one in.
//
// The empty-document gate counts LIVE components rather than entries, and
// that distinction arrived with tombstones. A tombstone IS an entry, so an
// appliance that classified to zero entities against a prior document of
// 687 renders a document of 687 entries and none of them declares anything
// — which walked straight past a `len(b.Components) == 0` test and
// published a fleet-wide deletion as if it were a migration.
// TestADocumentOfNothingButTombstonesIsWithheld is the pin.
//
// The second return is the per-entity config topics of the components
// validateBundle withheld, for the caller's orphan sweep to leave alone.
func (d *Discovery) publishBundle(ctx context.Context, device string, b *discovery.Bundle) (topic string, withheld []string, err error) {
	topic = publisher.BundleConfigTopic(d.baseTopic, b.NodeID)
	if len(LiveComponents(b)) == 0 {
		err := fmt.Errorf("hass: device document for %q has no components", device)
		d.logger.Error("hass.bundle_empty",
			slog.String("device", device), slog.String("topic", topic),
			slog.Int("entries", len(b.Components)),
			slog.String("consequence", "withheld; the per-entity configs are left in place"))
		return topic, nil, err
	}
	withheld, err = d.validateBundle(device, topic, b)
	if err != nil {
		return topic, nil, err
	}
	live := len(LiveComponents(b))
	sent, err := d.mqtt.PublishBundle(ctx, b)
	if err != nil {
		d.logger.Error("hass.bundle_publish",
			slog.String("device", device), slog.String("topic", topic),
			slog.Int("components", live), slog.Int("tombstones", len(b.Components)-live),
			slog.String("err", err.Error()))
		return topic, nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	d.logger.Info("hass.bundle_published",
		slog.String("device", device), slog.String("topic", topic),
		slog.Int("components", live), slog.Int("tombstones", len(b.Components)-live),
		slog.Int("withheld", len(withheld)),
		slog.Bool("written", sent))
	return topic, withheld, nil
}

// validateBundle runs discovery.Validate and decides what a finding costs.
//
// # What Home Assistant refuses whole, and what it refuses per entity
//
// Home Assistant (line numbers of 2026.10.0) validates a device document as
// a whole against DEVICE_DISCOVERY_SCHEMA (components/mqtt/discovery.py:304-313): the device
// block, the origin, the availability keys, and for each component only its
// `platform` (one of SUPPORTED_COMPONENTS) and, unless it is a removal, its
// `unique_id` (components/mqtt/schemas.py:199-227). A failure there drops
// the document. Everything else — keys, device class, unit and state class,
// entity category, a number's bounds — is validated per component by the
// platform's own schema when the component is set up, and a failure costs
// THAT entity only (components/mqtt/entity.py:324-347).
//
// So the whole-document loss 0.15.0 suffered — three real appliances
// without a single entity over one catalogue line — was this daemon's own
// gate, which until 0.15.1 withheld the document for any blocking finding.
// Home Assistant would have dropped one entity.
//
// # Containment
//
// Every blocking finding discovery.Validate attributes to a component (its
// issue begins with the component's key) is contained: that component is
// taken out of the document, an ERROR names it with its findings, and the
// rest is validated again and published. That includes the two findings
// Home Assistant WOULD refuse the document for — a missing or unsupported
// platform, a missing unique_id — because omitting the one component cures
// the document. Only a finding that names no component (the node id, the
// origin, the device block, an empty document), or a document still refused
// after the removal, withholds the whole document.
//
// The removed component is OMITTED, never tombstoned, and that is the whole
// safety argument. Home Assistant reads a platform-only entry as "delete
// this entity" and its registry entry with it. An absent key costs no more: up to
// 2026.12 nothing at all, so the entity it already has stays, stale; from
// 2027.1 on it is the same removal. The entity id, name and area then return
// with the unique id, as soon as a document has the component again. The tombstones
// of this document were applied before this runs, against the component
// set that still held the key, so none was written for it; the live set
// the caller records as the next prior state does not hold it, so the next
// document tombstones nothing for it either. Its per-entity config topic is
// returned, so the orphan sweep — which would delete the entity just as a
// tombstone does — leaves a retained per-entity config for it in place.
func (d *Discovery) validateBundle(device, topic string, b *discovery.Bundle) ([]string, error) {
	err := discovery.Validate(b)
	if err == nil {
		return nil, nil
	}
	var ve *discovery.ValidationError
	if !errors.As(err, &ve) {
		d.logger.Error("hass.bundle_invalid",
			slog.String("device", device), slog.String("topic", topic), slog.String("err", err.Error()))
		return nil, err
	}
	var withheld []string
	if ve.Blocking() {
		bad, ok := invalidComponents(b, ve)
		if ok {
			withheld = d.withholdComponents(device, topic, b, bad)
			err = discovery.Validate(b)
			ve = nil
			if err != nil && !errors.As(err, &ve) {
				d.logger.Error("hass.bundle_invalid",
					slog.String("device", device), slog.String("topic", topic), slog.String("err", err.Error()))
				return nil, err
			}
			if len(LiveComponents(b)) == 0 {
				err = fmt.Errorf("hass: every component of the device document for %q was refused", device)
				ve = &discovery.ValidationError{NodeID: b.NodeID, Issues: []string{err.Error()}}
			}
		}
	}
	if ve != nil && ve.Blocking() {
		d.logger.Error("hass.bundle_invalid",
			slog.String("device", device), slog.String("topic", topic),
			slog.Int("components", len(b.Components)),
			slog.String("err", err.Error()),
			slog.String("consequence",
				"withheld; the finding is about the document itself, which Home Assistant refuses as a whole, "+
					"so the per-entity configs or the previous document stay in place"))
		return nil, err
	}
	if ve != nil {
		d.logger.Warn("hass.bundle_advisory",
			slog.String("device", device), slog.String("topic", topic), slog.String("err", err.Error()))
	}
	return withheld, nil
}

// invalidComponents attributes every blocking finding to the component it
// names. discovery.Validate (go-hamqtt v0.36.0) prefixes every finding of a
// component with the component's key — availability without a topic, an
// unencodable component, a missing or non-MQTT platform, a missing or
// duplicate unique_id, an unknown or missing key, a device class the
// platform does not declare, and the sensor relations (state class against
// device class, options against enum, unit and state class) — and a finding
// about the document itself (node id, origin, device, no components) with
// nothing of the kind. ok is false when any finding names no component,
// because then removing components cannot make the document valid, and when
// there is nothing to remove.
//
// A component is attributed whatever it is: a live one, one without a
// platform or a unique_id, or a removal entry. What omitting it costs is
// at [Discovery.validateBundle].
func invalidComponents(b *discovery.Bundle, ve *discovery.ValidationError) (map[string][]string, bool) {
	out := map[string][]string{}
	for _, issue := range ve.Issues {
		key, _, found := strings.Cut(issue, ": ")
		if _, exists := b.Components[key]; !found || !exists {
			return nil, false
		}
		out[key] = append(out[key], issue)
	}
	return out, len(out) > 0
}

// withholdComponents takes the given components out of b — omitted, never
// tombstoned; see [Discovery.validateBundle] — and returns the per-entity
// config topics the orphan sweep must leave alone, sorted: one per withheld
// component that declared a unique_id on a platform this daemon publishes.
// A removal entry has no entity to keep, and a component on any other
// platform never had a per-entity config of ours.
func (d *Discovery) withholdComponents(device, topic string, b *discovery.Bundle, bad map[string][]string) []string {
	keys := make([]string, 0, len(bad))
	for key := range bad {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		comp := b.Components[key]
		d.logger.Error("hass.component_withheld",
			slog.String("device", device), slog.String("topic", topic),
			slog.String("component", key), slog.String("platform", string(comp.Platform)),
			slog.String("err", strings.Join(bad[key], "; ")),
			slog.String("consequence",
				"left out of the device document so the appliance's other entities are published; "+
					"not removed: Home Assistant keeps the entity it already has, unchanged and no longer updated, "+
					"until a release renders it validly"))
		if comp.UniqueID != "" && publishedPlatforms[string(comp.Platform)] {
			out = append(out, publisher.EntityConfigTopic(d.baseTopic, string(comp.Platform), b.NodeID, key))
		}
		delete(b.Components, key)
	}
	return out
}

// publishedPlatforms is the set of Home Assistant platforms this daemon
// emits. Home Assistant declares 32; six of them are reachable from
// classify, and a retained config on any of the other 26 belongs to
// somebody else however its topic is shaped.
var publishedPlatforms = map[string]bool{
	platformSensor:       true,
	platformBinarySensor: true,
	platformSwitch:       true,
	platformSelect:       true,
	platformNumber:       true,
	platformButton:       true,
}

// OwnsConfigTopic builds the ownership predicate publisher.SweepRequest
// takes: does this retained discovery config TOPIC fall inside the
// namespace this daemon publishes for devices?
//
// It is a namespace test and nothing more, because a topic is all the
// broker offers the sweep — the payload reaches the caller through
// publisher.SweepRequest.Inspect, and [Discovery.IsOwnConfig] is the
// second, stronger test that runs there. Both are needed and neither is
// redundant: this one keeps a foreign integration's configs out of the
// window's judgement at all, and that one keeps a SIBLING INSTANCE of
// this same daemon out of it — two instances with different
// MQTT_TOPIC roots publish identical config topics for an appliance they
// both call "Geschirrspüler", so no predicate that sees only the topic
// can tell them apart. The state topic inside the payload can.
//
// Four narrowings, each one refusing a class this daemon does not publish:
//
//   - The device-document form (<prefix>/device/<node>/config). This
//     daemon publishes exactly that form, and still refuses it here. The
//     document is the SINGLE retained topic holding
//     every entity of an appliance, so admitting it to a pass whose job is
//     to delete what nothing claims trades a leak for a fleet-wide
//     deletion — and the payload half could not narrow it again, because
//     [Discovery.IsOwnConfig] reads a top-level `unique_id` and topics
//     that a document does not have at its top level.
//     TestTheSweepNeverOffersTheDocumentItJustPublished is the pin.
//
//     What that costs is stated rather than hidden: a document whose node
//     id is no longer configured — an appliance renamed or removed in
//     devices.yaml — is never retracted by this daemon. It LEAKS, it does
//     not delete, and it is cleared by hand with the one retained-empty
//     publish the changelog, README and DOCS already document for the
//     rollback path. The same is true of that appliance's per-entity
//     configs and always has been, for the same reason: the last
//     narrowing below scopes every judgement to the node ids this process
//     is configured for.
//
//   - Any form without a node id. publisher.ParseConfigTopic accepts the
//     four-segment (<prefix>/<platform>/<object>/config) and three-segment
//     forms as well, which is what both sibling bridges and Tasmota
//     publish into a shared discovery tree. This daemon's fleet is
//     five-segment — measured, 687 of 687 — so a topic with no node id is
//     never ours.
//
//   - A platform this daemon never emits.
//
//   - A node id that is not one of the device names this process is
//     configured for. devices is the caller's scope, and it is
//     deliberately a parameter rather than the whole fleet: a per-device
//     reconcile that judged the whole fleet would call a second
//     appliance's configs orphans during the window in which only the
//     first has published, and retract them.
func (d *Discovery) OwnsConfigTopic(devices ...string) func(publisher.ConfigTopic) bool {
	nodes := make(map[string]bool, len(devices))
	for _, dev := range devices {
		if node := sanitize(dev); node != "" {
			nodes[node] = true
		}
	}
	return func(t publisher.ConfigTopic) bool {
		if t.Bundle || t.Platform == "" || t.NodeID == "" || t.ObjectID == "" {
			return false
		}
		if !publishedPlatforms[t.Platform] {
			return false
		}
		return nodes[t.NodeID]
	}
}

// ConfigTopicFor rebuilds the retained config topic a parsed ConfigTopic
// came from, so the sweep's Inspect callback can hand the caller a topic
// to retract rather than re-deriving one.
func (d *Discovery) ConfigTopicFor(t publisher.ConfigTopic) string {
	return publisher.EntityConfigTopic(d.baseTopic, t.Platform, t.NodeID, t.ObjectID)
}

// IsOwnConfig reports whether a retained Home Assistant discovery config
// payload was published by THIS instance of this daemon.
//
// It is the second half of the ownership rule, and on the hard case it is
// the only half. Two instances with different MQTT_TOPIC roots, the same
// HASS_BASE_TOPIC and an appliance name in common publish byte-identical
// config topics, node ids, platforms and `unique_id`s — MQTT_TOPIC appears
// in none of the four identity strings — so nothing in the TOPIC can
// tell them apart and nothing in the identity plane can either. The only
// place the two differ is the set of MQTT topics the payload points at,
// every one of which sits under the publishing instance's own root.
//
// # Why a prefix is not an identity, and what a nested sibling did with it
//
// This used to read: `unique_id` has our prefix, at least one topic is
// named, and every topic named begins with `<root>/`. That is a topic
// PREFIX test, and a prefix is not an identity. MQTT_TOPIC is only
// required to be non-empty, so a second instance may legally be rooted
// UNDER the first — `homeconnect` and `homeconnect/kitchen` is a more
// natural way to keep one broker tidy than inventing two disjoint names —
// and every topic the inner instance names then begins with the outer
// instance's root. Driven over the shipped catalogue, the outer instance
// accepted 687 of 687 of the inner one's components and tombstoned the
// 510 of them that are LIVE: Home Assistant deletes those entities from
// its registry, the inner instance republishes them, and the outer one
// deletes them again on its next connection. That is go-daikin2mqtt #80's
// permanent ping-pong, reached through the predicate that was supposed to
// make it unreachable here.
//
// The break is asymmetric, which is what made it easy to miss: only the
// strict topic-level ANCESTOR eats the descendant's components. The inner
// instance declines the outer's correctly, because `homeconnect/…` does
// not begin with `homeconnect/kitchen/`. Disjoint roots were and remain
// safe — `homeconnect2`, `hc`, `homeconnectx`, `home` all decline 0 of
// 687.
//
// # The rule
//
// Attribution is an EXACT match against a topic that only this instance
// renders, not a prefix that every instance nested under it also satisfies.
// There are four such topics, two per layout, because a payload of either
// layout can be on the broker: every config and document a release before
// 0.15.0 published names the old ones, and every document 0.15.0 publishes
// names the new ones. The orphan sweep and the tombstone read-back must
// recognise both, or the first would stop clearing this instance's own
// stale configs and the second would stop removing what it dropped.
//
// The two of 0.15.0 (openccu-loom ADR 0083):
//
//   - `<root>/connected` — the instance's `connected` topic, the Last Will
//     and the first availability source of every component. The instance
//     name is one topic level, so no other instance renders it.
//   - `<root>/status/<haId>/online` with `<haId>` a SINGLE level — the
//     appliance's `online` item, the second availability source.
//
// The two of every earlier release:
//
//   - `<root>/status` — [layout.LegacyBridge], the daemon's own status topic,
//     carried by every payload as the first of its two
//     availability sources. `homeconnect/kitchen/status` is a different
//     string from `homeconnect/status`, so no nesting can produce it.
//   - `<root>/<device>/availability` with `<device>` a SINGLE topic level
//     — the device availability topic, which is what an old payload
//     carries in the flat `availability_topic` key instead of the list.
//     An instance rooted at `<root>/<s>` renders `<root>/<s>/status` and
//     `<root>/<s>/<device>/availability`; neither can equal
//     `<root>/<one level>/availability`, because `<s>/<device>` is never
//     a single level. The anchor is kept for a reason that is not
//     hypothetical: every installation upgrading from 0.12.0 has a
//     retained tree of flat-availability payloads, and without it the
//     orphan sweep would stop recognising its OWN stale configs and
//     strand them forever.
//
// The prefix test stays, as the second half rather than the whole: every
// topic a payload names must still be under this root, so a payload that
// mixes roots is not ours whatever else it says. Both halves are needed —
// the anchor proves WHOSE, the prefix proves that nothing else in the
// payload points somewhere we never publish.
//
// And both directions of "at least one anchor" are deliberate:
//
//   - A payload that names no topic at all, or names only topics that
//     could belong to an instance nested under us, cannot be PROVEN ours,
//     and ownership that cannot be proven is not claimed. No config this
//     daemon has ever published is in that position: every one carries
//     either the availability list (since both levels are declared) or the flat availability
//     topic (before it).
//   - Being strict leaves a stale entity behind at worst. Being loose
//     deletes a live instance's fleet — which is what the prefix rule did.
func (d *Discovery) IsOwnConfig(payload []byte) bool {
	var cfg retainedConfig
	if json.Unmarshal(payload, &cfg) != nil {
		return false
	}
	if !strings.HasPrefix(cfg.UniqueID, "homeconnect_") {
		return false
	}
	root := d.rootTopic + "/"
	anchored := false
	for _, topic := range cfg.topics() {
		if topic == "" {
			continue
		}
		if !strings.HasPrefix(topic, root) {
			return false
		}
		if d.isIdentityAnchor(topic) {
			anchored = true
		}
	}
	return anchored
}

// isIdentityAnchor reports whether topic is one this instance renders and
// no instance nested under it can. See [Discovery.IsOwnConfig] for why
// attribution needs an exact match rather than a prefix, and why there are
// two anchors rather than one.
func (d *Discovery) isIdentityAnchor(topic string) bool {
	if topic == layout.LegacyBridge(d.rootTopic) || topic == d.inst.Connected() {
		return true
	}
	rel, ok := strings.CutPrefix(topic, d.rootTopic+"/")
	if !ok {
		return false
	}
	if _, ok := d.onlineOf(topic); ok {
		return true
	}
	device, ok := strings.CutSuffix(rel, "/availability")
	if !ok {
		return false
	}
	return singleLevel(device)
}

// onlineOf is the haId of an appliance's `online` item under this instance's
// name.
func (d *Discovery) onlineOf(topic string) (haID string, ok bool) {
	rel, ok := strings.CutPrefix(topic, d.rootTopic+"/"+hatopic.FunctionStatus+"/")
	if !ok {
		return "", false
	}
	haID, ok = strings.CutSuffix(rel, "/online")
	return haID, ok && singleLevel(haID)
}

func singleLevel(s string) bool { return s != "" && !strings.Contains(s, "/") }

// retainedConfig is the part of a retained per-entity discovery config
// [Discovery.IsOwnConfig] reads: the identity string, and every MQTT topic
// the payload points at.
//
// The four topic-bearing keys are not interchangeable and none is
// redundant. `state_topic` covers 667 of this appliance's 687 configs;
// `command_topic` is what a BUTTON has instead, and buttons are the 20 that
// used to fall through to the bare namespace prefix; `availability` is the
// two-source list every config has carried since both levels are declared; `availability_topic`
// is the flat key those payloads had before it, which is exactly the shape
// of the stale configs a sweep exists to clear.
type retainedConfig struct {
	UniqueID          string `json:"unique_id"`
	StateTopic        string `json:"state_topic"`
	CommandTopic      string `json:"command_topic"`
	AvailabilityTopic string `json:"availability_topic"`
	Availability      []struct {
		Topic string `json:"topic"`
	} `json:"availability"`
}

func (c retainedConfig) topics() []string {
	out := make([]string, 0, 3+len(c.Availability))
	out = append(out, c.StateTopic, c.CommandTopic, c.AvailabilityTopic)
	for _, a := range c.Availability {
		out = append(out, a.Topic)
	}
	return out
}
