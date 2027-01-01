// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// quickRepairs shortens the pauses of this file's subject.
func quickRepairs(t *testing.T) {
	t.Helper()
	shortWindow(t)
	for _, p := range []*tunable{repairFirst, subscribeFirst, legacySweepWindow} {
		prev := p.Get()
		p.Set(10 * time.Millisecond)
		t.Cleanup(func() { p.Set(prev) })
	}
}

// runBridge runs b with workers that do nothing, so that the test alone moves
// the appliances.
func runBridge(t *testing.T, b *Bridge) {
	t.Helper()
	for _, d := range b.devices {
		d.runFn = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Run: %v", err)
		}
		drainReconciles(t, b)
	})
}

// written counts the publishes of a payload to topic.
func (s *subRecorder) written(topic string) int {
	n := 0
	for _, p := range s.publishedTopics() {
		if p == topic {
			n++
		}
	}
	return n
}

func (s *subRecorder) handler(filter string) mqtt.MessageHandler {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handlers[filter]
}

// A Home Assistant that (re)starts gets the documents again, the ones it has
// already included: it may have taken one in part.
// Bite: answer the birth message with republishDiscovery alone.
func TestABirthMessageSendsTheDocumentsAgain(t *testing.T) {
	quickRepairs(t)
	b, dev, rec := birthRaceBridge(t)
	runBridge(t, b)
	b.PublishOnline(t.Context())
	doc := bundleTopicFor(b, dev.name)
	waitUntil(t, "the first document", func() bool { return rec.written(doc) == 1 })
	birth := b.plane.BirthTopic()
	waitUntil(t, "the birth subscription", func() bool { return rec.handler(birth) != nil })
	rec.handler(birth)(&mqtt.Message{Topic: birth, Payload: []byte("offline")})
	rec.handler(birth)(&mqtt.Message{Topic: birth, Payload: []byte("online")})
	waitUntil(t, "the document again", func() bool { return rec.written(doc) == 2 })
}

// The answer to a birth message that the broker refused goes out on the same
// connection. Bite: only log the failed replay.
func TestARefusedBirthReplayIsMadeUp(t *testing.T) {
	quickRepairs(t)
	b, dev, rec := birthRaceBridge(t)
	runBridge(t, b)
	b.PublishOnline(t.Context())
	doc, birth := bundleTopicFor(b, dev.name), b.plane.BirthTopic()
	waitUntil(t, "the first document", func() bool { return rec.written(doc) == 1 })
	waitUntil(t, "the birth subscription", func() bool { return rec.handler(birth) != nil })
	rec.setFail(doc)
	rec.handler(birth)(&mqtt.Message{Topic: birth, Payload: []byte("offline")})
	rec.handler(birth)(&mqtt.Message{Topic: birth, Payload: []byte("online")})
	time.Sleep(50 * time.Millisecond)
	rec.setFail("")
	waitUntil(t, "the document again", func() bool { return rec.written(doc) == 2 })
}

// A broker that refuses the first subscriptions does not end the bridge; they
// are made again without a reconnect. Bite: return the error from Run.
func TestARefusedSubscriptionIsMadeAgain(t *testing.T) {
	quickRepairs(t)
	b, dev, rec := birthRaceBridge(t)
	rec.refuse = 3
	runBridge(t, b)
	waitUntil(t, "the commands and the birth topic to be subscribed", func() bool {
		return rec.handler(dev.topics.CommandFilter()) != nil && rec.handler(b.plane.BirthTopic()) != nil
	})
}

// What a broker refused on a connection that stays is sent again without a
// change of the appliance: the level, `online`, a value and the document.
// Bite: only log a failed publish.
func TestWhatTheBrokerRefusedIsSentAgain(t *testing.T) {
	for name, of := range map[string]func(*Bridge, *Device) string{
		"level":  func(b *Bridge, _ *Device) string { return b.plane.StatusTopic() },
		"online": func(_ *Bridge, d *Device) string { return d.topics.Online() },
		"value": func(_ *Bridge, d *Device) string {
			e, _ := d.app.Entity(0x0220)
			return d.topics.state(e)
		},
		"document": func(b *Bridge, d *Device) string { return bundleTopicFor(b, d.name) },
	} {
		t.Run(name, func(t *testing.T) {
			quickRepairs(t)
			b, dev, rec := birthRaceBridge(t)
			topic := of(b, dev)
			rec.setFail(topic)
			runBridge(t, b)
			<-b.started
			b.onState(dev, homeconnect.StateConnected)
			dev.app.ApplyValues([]map[string]any{{"uid": 0x0220, "value": 3}})
			time.Sleep(50 * time.Millisecond)
			if _, ok := rec.lastPayload(topic); ok {
				t.Fatalf("%s was not refused", topic)
			}
			rec.setFail("")
			waitUntil(t, topic+" to be sent again", func() bool { _, ok := rec.lastPayload(topic); return ok })
			if got, _ := rec.lastPayload(topic); name == "level" && string(got) != "2" {
				t.Errorf("connected = %s, want 2", got)
			}
		})
	}
}

// An appliance that got a new name has one document: the one of the old name
// goes, whatever its topic is. A document of another instance, of another
// appliance and one that cannot be told stay. Bite: read only configured names.
func TestTheDocumentOfAFormerNameGoes(t *testing.T) {
	quickRepairs(t)
	b, dev, rec := birthRaceBridge(t)
	document := func(root, haID string) string {
		base := root + "/status/" + haID
		return `{"components":{"a":{"platform":"sensor","unique_id":"homeconnect_old_a","state_topic":"` + base + `/a",` +
			`"availability":[{"topic":"` + root + `/connected"},{"topic":"` + base + `/online"}]}}}`
	}
	topic := func(node string) string { return pinPrefix + "/device/" + node + "/config" }
	seedRetained(rec, map[string]string{
		topic("old"):     document(pinRoot, dev.haID),
		topic("sibling"): document(pinRoot+"2", dev.haID),
		topic("other"):   document(pinRoot, "SOMEONE-ELSE"),
		topic("foreign"): `{"components":{"a":{"platform":"sensor","unique_id":"x"}}}`,
	})
	runBridge(t, b)
	b.PublishOnline(t.Context())
	waitUntil(t, "the document", func() bool { return rec.written(bundleTopicFor(b, dev.name)) > 0 })
	waitUntil(t, "the former document to be cleared", func() bool { return slices.Contains(retractedTopics(rec), topic("old")) })
	drainReconciles(t, b)
	for _, node := range []string{"sibling", "other", "foreign"} {
		if slices.Contains(retractedTopics(rec), topic(node)) {
			t.Errorf("the document %s was cleared", topic(node))
		}
	}
}

// An appliance that was taken out of the configuration after a power cut is
// still `online` on the broker: it is said to be gone. Its values stay, and so
// does everything that is not under the own name. Bite: leave it alone.
func TestARemovedApplianceIsNotOnline(t *testing.T) {
	quickRepairs(t)
	b, dev, rec := birthRaceBridge(t)
	const yes = `{"val":true,"ts":1,"lc":1}`
	gone, away := pinRoot+"/status/GONE/online", pinRoot+"/status/AWAY/online"
	seedRetained(rec, map[string]string{
		gone: yes, away: `{"val":false,"ts":1,"lc":1}`, dev.topics.Online(): yes,
		pinRoot + "/status/GONE/x": yes, pinRoot + "2/status/GONE/online": yes,
	})
	runBridge(t, b)
	waitUntil(t, "online false", func() bool { return lastVal(rec, gone) == false })
	for _, topic := range []string{away, dev.topics.Online(), pinRoot + "/status/GONE/x", pinRoot + "2/status/GONE/online"} {
		if got, ok := rec.lastPayload(topic); ok {
			t.Errorf("%s was written: %q", topic, got)
		}
	}
}

// One entry that cannot be used costs its appliance, not the others.
// Bite: return the first error from New.
func TestAnUnusableEntryCostsItsApplianceOnly(t *testing.T) {
	rec := &subRecorder{}
	spec := func(name, host, psk string) DeviceSpec {
		return DeviceSpec{
			Config: profile.DeviceConfig{
				Name: name, HaID: haIDFor(name), Host: host,
				ConnectionType: profile.ConnectionAES, PSK64: psk, IV64: b64(16),
			},
			Description: smallDescription(t),
		}
	}
	b, err := New(Deps{Config: testCfg(), MQTT: rec, Plane: planeFor(t, rec, 1), Devices: []DeviceSpec{
		spec("good", "h", b64(32)), spec("no host", "", b64(32)), spec("bad key", "h", "!"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Devices()) != 1 || b.Devices()[0].Name() != "good" {
		t.Errorf("%d devices, want the good one", len(b.Devices()))
	}
	names := make([]string, 0, 2)
	for _, u := range b.Unusable() {
		names = append(names, u.Name)
		if !strings.Contains(u.Err.Error(), u.Name) {
			t.Errorf("the error does not name %s: %v", u.Name, u.Err)
		}
	}
	if !slices.Equal(names, []string{"no host", "bad key"}) {
		t.Errorf("unusable: %v", names)
	}
}

// Without a broker the bridge runs, reaches its appliances and publishes
// nothing; with the first connection everything is there.
// Bite: subscribe before the connection.
func TestTheBrokerMayComeLater(t *testing.T) {
	quickRepairs(t)
	b, dev, rec := birthRaceBridge(t)
	up := false
	b.mqttUp = func() bool { rec.mu.Lock(); defer rec.mu.Unlock(); return up }
	runBridge(t, b)
	b.onState(dev, homeconnect.StateConnected)
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	filters, retained := len(rec.filters), len(rec.retained)
	up = true
	rec.mu.Unlock()
	if filters != 0 || retained != 0 {
		t.Errorf("%d subscriptions without a broker", filters)
	}
	b.PublishOnline(t.Context())
	waitUntil(t, "the document, online and the level", func() bool {
		level, _ := rec.lastPayload(b.plane.StatusTopic())
		return rec.written(bundleTopicFor(b, dev.name)) > 0 && lastVal(rec, dev.topics.Online()) == true && string(level) == "2"
	})
	waitUntil(t, "the commands", func() bool { return rec.handler(dev.topics.CommandFilter()) != nil })
}
