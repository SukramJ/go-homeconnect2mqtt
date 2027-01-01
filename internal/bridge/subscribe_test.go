// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"errors"
)

// subscribeCommands makes the bridge's subscriptions as [Bridge.Run] does once
// the broker is connected, for a test that drives the rest itself.
func (b *Bridge) subscribeCommands(ctx context.Context) error {
	router, err := b.commandRouter(ctx)
	if err != nil {
		return err
	}
	b.subMu.Lock()
	b.commands, b.life = router, ctx
	b.subMu.Unlock()
	if !b.subscribe() {
		return errors.New("a subscription was refused")
	}
	return nil
}
