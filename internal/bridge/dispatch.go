// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-homeconnect2mqtt/internal/homeconnect"
	"github.com/SukramJ/go-homeconnect2mqtt/internal/profile"
)

// Dispatch errors, mapped to the web error taxonomy (docs/08 §5).
var (
	ErrDeviceNotFound  = errors.New("device_not_found")
	ErrFeatureNotFound = errors.New("feature_not_found")
	ErrNotWritable     = errors.New("not_writable")
)

// deviceByName returns a configured device worker by its name.
func (b *Bridge) deviceByName(name string) (*Device, bool) {
	for _, d := range b.devices {
		if d.name == name {
			return d, true
		}
	}
	return nil, false
}

// Dispatch gives a feature a value for the web API, on the same path as a
// `set` over MQTT, and returns a typed error, which the HTTP layer maps to a
// status (docs/08 §5): [ErrUnroutable] for a value the feature does not take.
func (b *Bridge) Dispatch(ctx context.Context, device, feature string, value any) error {
	d, ok := b.deviceByName(device)
	if !ok {
		return ErrDeviceNotFound
	}
	entity, ok := d.app.EntityByName(feature)
	if !ok {
		return fmt.Errorf("%w: %s", ErrFeatureNotFound, feature)
	}
	v, err := dispatchValue(entity, value)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnroutable, err)
	}
	return b.apply(ctx, d, entity, v)
}

// dispatchValue is a decoded JSON value in the form a `set` payload has. An
// empty text is a value here, unlike an empty MQTT payload: it empties a text
// and stops a program. An object feature takes its JSON as text too, the only
// form the page can send.
func dispatchValue(e *homeconnect.Entity, value any) (publisher.SetValue, error) {
	switch v := value.(type) {
	case nil:
		return publisher.SetValue{}, errors.New("no value")
	case string:
		text := strings.TrimSpace(v)
		if e.Desc.ProtocolType == profile.ProtocolObject && text != "" {
			return publisher.ParseSet([]byte(text))
		}
		return publisher.SetValue{Text: text}, nil
	}
	body, err := json.Marshal(value)
	if err != nil {
		return publisher.SetValue{}, err
	}
	if body[0] == '{' || body[0] == '[' {
		return publisher.SetValue{Params: body}, nil
	}
	return publisher.SetValue{Text: string(body)}, nil
}

// DeviceErrorCode extracts an appliance error code from err, if present
// (docs/01 §9), so the HTTP layer can surface device_code.
func DeviceErrorCode(err error) (int, bool) {
	if ce, ok := errors.AsType[*homeconnect.CodeResponseError](err); ok {
		return ce.Code, true
	}
	return 0, false
}
