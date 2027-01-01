// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	mqtt "sukramj.dev/go-mqtt"

	"sukramj.dev/go-hamqtt/discovery"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/haplane"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/hass"
)

// What the bridge does about a broker that is away or refuses something, and
// about appliances that left the configuration.

// The first pause before a refused subscription is made again and before what
// the broker refused is sent again. Both double up to retryMax.
var (
	subscribeFirst = newTunable(time.Second)
	repairFirst    = newTunable(2 * time.Second)
)

const (
	retryMax = 30 * time.Second
	// leftoversMax is the longest pause between two looks for what earlier runs
	// left: nothing depends on them, and a broker's rules may forbid them.
	leftoversMax = 15 * time.Minute
	// clearsAfterStop is how long the clears of a sweep go on after the stop.
	clearsAfterStop = 2 * time.Second
)

// brokerAway reports that the broker is known not to be connected.
func (b *Bridge) brokerAway() bool { return b.mqttUp != nil && !b.mqttUp() }

// publishLevel is the level a failed publish is logged at. While the broker is
// away every one fails, and the connection itself is logged by its owner.
func (b *Bridge) publishLevel() slog.Level {
	if b.brokerAway() {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}

// guard keeps a panic in a helper goroutine from ending the process.
func (b *Bridge) guard(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			b.logger.Error("bridge.panic", slog.String("in", what), slog.Any("panic", r))
		}
	}()
	fn()
}

// awaitBroker waits until the broker is connected, and returns false when ctx
// ends before.
func (b *Bridge) awaitBroker(ctx context.Context) bool {
	for b.brokerAway() {
		select {
		case <-ctx.Done():
			return false
		case <-b.connected:
		case <-time.After(time.Second): // for a connection nobody announced
		}
	}
	return ctx.Err() == nil
}

// settle does what belongs to the first connection of the process: the
// subscriptions, the one-shot refresh, and then what earlier runs left behind.
// The documents of the appliances wait for the refresh.
func (b *Bridge) settle(ctx context.Context) {
	if !b.awaitBroker(ctx) {
		return
	}
	b.subscribe()
	b.refreshDiscoveryOnce(ctx)
	b.startOne.Do(func() { close(b.started) })
	if b.heldBack.Swap(false) {
		go b.guard("discovery", func() { b.republishDiscovery(ctx) })
	}
	level := slog.LevelWarn
	for pause := repairFirst.Get(); ; pause = min(2*pause, leftoversMax) {
		err := errors.Join(b.sweepOnce(ctx), b.retireRemoved(ctx))
		if err == nil || ctx.Err() != nil {
			return
		}
		b.logger.Log(ctx, min(level, b.publishLevel()), "bridge.leftovers", slog.String("err", err.Error()),
			slog.String("note", "looked for again"))
		level = slog.LevelDebug // a broker that does not let us look says so once
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if !b.awaitBroker(ctx) {
			return
		}
	}
}

// subscribe makes the subscriptions that do not stand yet and reports whether
// all do. What the broker has acknowledged once, the client makes again on every
// connection.
func (b *Bridge) subscribe() bool {
	b.subMu.Lock()
	defer b.subMu.Unlock()
	if b.commands == nil || b.life == nil || b.life.Err() != nil {
		return false
	}
	var failed error
	if !b.commandsUp {
		err := b.commands.Start(b.life)
		b.commandsUp = err == nil
		failed = err
	}
	if !b.birthUp {
		err := b.subscribeBirth(b.life)
		b.birthUp = err == nil
		failed = errors.Join(failed, err)
	}
	if failed != nil {
		b.logger.Log(b.life, b.publishLevel(), "bridge.subscribe", slog.String("err", failed.Error()),
			slog.String("consequence", "commands or the restart of Home Assistant go unnoticed until it succeeds; it is tried again"))
	}
	return failed == nil
}

// keepSubscribed tries until every subscription stands.
func (b *Bridge) keepSubscribed(ctx context.Context) {
	for pause := subscribeFirst.Get(); ; pause = min(2*pause, retryMax) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if !b.brokerAway() && b.subscribe() {
			return
		}
	}
}

// noteFailed says that something did not reach the broker. While the broker is
// away nobody has to: the next connection sends everything.
func (b *Bridge) noteFailed() {
	if b.brokerAway() {
		return
	}
	select {
	case b.failed <- struct{}{}:
	default: // it is known already
	}
}

// keepPublished sends again what failed on a connection that stays, as an open
// circuit breaker or a slow broker makes it: the appliances report changes only,
// so nothing else would. The pauses grow while it keeps failing.
func (b *Bridge) keepPublished(ctx context.Context) {
	pause := repairFirst.Get()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.failed:
		}
		if time.Since(last) > 2*retryMax {
			pause = repairFirst.Get()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause, last = min(2*pause, retryMax), time.Now()
		select {
		case <-b.failed:
		default:
		}
		if !b.brokerAway() {
			b.guard("repair", func() { b.repair(ctx) })
		}
	}
}

// repair offers the publish plane everything it should hold; what the broker has
// is not sent again.
func (b *Bridge) repair(ctx context.Context) {
	if b.infoOwed.Swap(false) {
		b.announceInfo(ctx)
	}
	if b.birthOwed.Swap(false) {
		b.resendDiscovery(ctx)
	}
	b.pushLevel() //nolint:contextcheck // as in PublishOnline
	for _, d := range b.devices {
		b.reassertLink(d) //nolint:contextcheck // as in PublishOnline
		b.requeueValues(d)
		if d.documentOwed.Swap(false) {
			b.publishDiscovery(ctx, d)
		}
	}
}

// documentFailed is called when d's document did not go out. One the broker or
// Home Assistant would refuse every time is not tried again.
func (b *Bridge) documentFailed(d *Device, err error) {
	if !errors.Is(err, hass.ErrNotSent) || errors.Is(err, haplane.ErrDocumentTooLarge) || errors.Is(err, mqtt.ErrPacketTooLarge) {
		return
	}
	d.documentOwed.Store(true)
	b.noteFailed()
}

// announceInfo publishes `<name>/info`.
func (b *Bridge) announceInfo(ctx context.Context) {
	if b.instance == nil {
		return
	}
	if err := b.instance.AnnounceInfo(ctx); err != nil {
		b.logger.Log(ctx, b.publishLevel(), "bridge.info_failed", slog.String("err", err.Error()))
		b.infoOwed.Store(true)
		b.noteFailed()
	}
}

// pushLevel publishes `<name>/connected` at the level the appliances warrant.
// One caller sends at a time and sends the latest, so that many appliances that
// change at once do not wait for a slow broker one after the other.
func (b *Bridge) pushLevel() {
	b.levelOwed.Store(true)
	for b.levelOwed.Load() {
		if !b.levelMu.TryLock() {
			return // who holds it looks again
		}
		if b.levelOwed.Swap(false) {
			b.sendLevel()
		}
		b.levelMu.Unlock()
	}
}

func (b *Bridge) sendLevel() {
	level := discovery.ConnectedBroker
	b.linkMu.Lock()
	for _, up := range b.linked {
		if up {
			level = discovery.ConnectedOperational
			break
		}
	}
	b.linkMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()
	if err := b.plane.SetConnected(ctx, level); err != nil {
		b.logger.Log(ctx, b.publishLevel(), "bridge.connected_failed", slog.Int("level", level), slog.String("err", err.Error()))
		b.noteFailed()
	}
}

// resendDiscovery answers a Home Assistant that has just started: every document
// goes out again, whether or not the broker holds it, because Home Assistant may
// have taken one only in part.
func (b *Bridge) resendDiscovery(ctx context.Context) {
	if b.hass == nil || b.discoveryStopped.Load() {
		return
	}
	select {
	case <-b.started:
	case <-ctx.Done():
		return
	}
	b.republishMu.Lock()
	defer b.republishMu.Unlock()
	if b.discoveryStopped.Load() {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, bundlePublishTimeout)
	defer cancel()
	n, err := b.plane.Runtime().Republish(rctx)
	if err != nil {
		b.logger.Log(ctx, b.publishLevel(), "bridge.birth_replay", slog.Int("sent", n), slog.String("err", err.Error()))
		b.birthOwed.Store(true)
		b.noteFailed()
		return
	}
	b.logger.Info("bridge.birth_replay", slog.Int("sent", n))
}

// retireRemoved says `online` false for every appliance under this instance's
// own name that the broker holds as online and that this process does not serve:
// one that was taken out of the configuration, or one whose entry cannot be
// used, after a run that did not end orderly. Nobody else would ever correct it.
// Its values, its document and its history stay.
func (b *Bridge) retireRemoved(ctx context.Context) error {
	served := map[string]bool{}
	for _, d := range b.devices {
		served[d.topics.Online()] = true
	}
	stale := make(chan string, 64)
	err := b.plane.SnapshotRetained(ctx, []string{b.layout.OnlineFilter()}, legacySweepWindow.Get(), func(topic string, payload []byte) bool {
		var status struct {
			Val bool `json:"val"`
		}
		if !served[topic] && json.Unmarshal(payload, &status) == nil && status.Val {
			select {
			case stale <- topic:
			default: // the next start finds the rest
			}
		}
		return false
	})
	close(stale)
	for topic := range stale {
		pctx, cancel := context.WithTimeout(ctx, publishTimeout)
		perr := b.plane.PublishStatus(pctx, topic, false)
		cancel()
		if perr != nil {
			err = errors.Join(err, perr)
			continue
		}
		b.logger.Info("bridge.appliance_gone", slog.String("topic", topic),
			slog.String("note", "the configuration does not serve it; its values and its document stay on the broker"))
	}
	return err
}

// clearFormer retracts the documents d had under former names, once the one of
// its present name is out. Their components name d's haId under this instance's
// own name, so both would show and control the same appliance.
func (b *Bridge) clearFormer(ctx context.Context, d *Device) {
	for _, topic := range b.prior.takeFormer(d.haID) {
		rctx, cancel := context.WithTimeout(ctx, publishTimeout)
		err := b.plane.Retract(rctx, topic)
		cancel()
		if err != nil {
			b.logger.Log(ctx, b.publishLevel(), "bridge.former_document", slog.String("topic", topic), slog.String("err", err.Error()))
			b.prior.keepFormer(d.haID, topic)
			d.documentOwed.Store(true)
			b.noteFailed()
			continue
		}
		b.logger.Info("bridge.former_document_cleared", slog.String("device", d.name),
			slog.String("haid", d.haID), slog.String("topic", topic),
			slog.String("note", "the appliance has a new name; Home Assistant removes the entities of the former one"))
	}
}
