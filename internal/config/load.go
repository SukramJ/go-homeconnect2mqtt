// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// Env abstracts process environment access so tests can inject a
// hermetic env without touching os.Environ.
type Env interface {
	// LookupEnv mirrors os.LookupEnv.
	LookupEnv(key string) (string, bool)
	// Environ returns all KEY=VALUE pairs the daemon should consider
	// when applying HC2M_* overrides. Implementations may filter.
	Environ() []string
}

// OSEnv is the real-process implementation of [Env].
type OSEnv struct{}

// LookupEnv implements Env.
func (OSEnv) LookupEnv(key string) (string, bool) { return os.LookupEnv(key) }

// Environ implements Env.
func (OSEnv) Environ() []string { return os.Environ() }

// Load reads a config from r, applies HC2M_* overrides from env, fills
// defaults, and validates the result. Returns a fully usable Config or
// the first error encountered (parse errors short-circuit; validation
// errors are aggregated — see [ValidationError]).
func Load(r io.Reader, env Env) (*Config, error) {
	var raw map[string]any
	if err := yaml.NewDecoder(r).Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			raw = map[string]any{} // empty file is allowed; defaults kick in
		} else {
			return nil, fmt.Errorf("config: parse yaml: %w", err)
		}
	}
	if raw == nil {
		raw = map[string]any{}
	}

	if env != nil {
		applyEnvOverrides(raw, env)
	}
	removed := removedIn(raw)

	// Round-trip through yaml.v3 so the typed Config sees the merged
	// view (file + env). Marshal cannot fail on a sanitised dict.
	bs, err := yaml.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("config: re-marshal merged config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(bs, &cfg); err != nil {
		return nil, fmt.Errorf("config: decode merged config: %w", err)
	}

	cfg.Removed = removed
	applyDefaults(&cfg)
	if err := Validate(&cfg); err != nil {
		if ve, ok := errors.AsType[*ValidationError](err); ok {
			ve.Config = &cfg
		}
		return nil, err
	}
	return &cfg, nil
}

// removedIn lists the keys of raw that this release no longer reads,
// sorted. yaml.v3 ignores an unknown key, so without this an operator who
// set one would never learn that it stopped doing anything.
func removedIn(raw map[string]any) []string {
	var out []string
	for key := range raw {
		if _, ok := removedKeys[key]; ok {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

// LoadFile is a convenience wrapper around [Load] that opens path
// itself.
func LoadFile(path string, env Env) (*Config, error) {
	f, err := os.Open(path) //nolint:gosec // operator-supplied config path
	if err != nil {
		return nil, fmt.Errorf("config: open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	return Load(f, env)
}

// Locate walks the standard search order (CWD → XDG/APPDATA →
// ~/.config) and returns the first config.yaml that exists. Returns
// (path, true) on hit, ("", false) when no candidate was found.
//
// The sister bridges search in the same order.
func Locate(env Env) (string, bool) {
	if env == nil {
		env = OSEnv{}
	}
	candidates := []string{}

	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, ConfigFile))
	}

	switch runtime.GOOS {
	case "windows":
		if v, ok := env.LookupEnv("APPDATA"); ok && v != "" {
			candidates = append(candidates, filepath.Join(v, AppDirName, ConfigFile))
		}
	default:
		if v, ok := env.LookupEnv("XDG_CONFIG_HOME"); ok && v != "" {
			candidates = append(candidates, filepath.Join(v, AppDirName, ConfigFile))
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".config", AppDirName, ConfigFile))
	}

	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

// applyEnvOverrides walks every HC2M_<KEY>=value pair in env and sets
// raw[KEY] = coerced(value). The raw map is mutated in place.
//
// The keys that hold a list (WEB_ALLOWED_HOSTS, …) are split on commas, every
// entry trimmed and empty ones dropped. The keys that hold text keep the value
// as it is typed: a password 007 must not become 7. Any other value is coerced
// in this order:
//
//  1. "true"/"false" (case-insensitive) → bool
//  2. parseable as int → int
//  3. parseable as float → float64
//  4. fallback → string
func applyEnvOverrides(raw map[string]any, env Env) {
	for _, kv := range env.Environ() {
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if !strings.HasPrefix(key, EnvPrefix) {
			continue
		}
		cfgKey := key[len(EnvPrefix):]
		if cfgKey == "" {
			continue
		}
		if listKeys()[cfgKey] {
			raw[cfgKey] = normalizeList(strings.Split(val, ","))
			continue
		}
		if textKeys()[cfgKey] {
			raw[cfgKey] = val
			continue
		}
		raw[cfgKey] = coerceEnvValue(val)
	}
}

// listKeys are the YAML keys of [Config]'s list fields.
var listKeys = sync.OnceValue(func() map[string]bool { return keysOf(reflect.TypeFor[[]string]()) })

// textKeys are the YAML keys of [Config]'s string fields.
var textKeys = sync.OnceValue(func() map[string]bool { return keysOf(reflect.TypeFor[string]()) })

func keysOf(typ reflect.Type) map[string]bool {
	keys := map[string]bool{}
	for f := range reflect.TypeFor[Config]().Fields() {
		if tag := f.Tag.Get("yaml"); tag != "-" && f.Type == typ {
			keys[tag] = true
		}
	}
	return keys
}

// coerceEnvValue applies the bool → int → float → string ladder.
// Exported only via applyEnvOverrides; tested via Load.
func coerceEnvValue(s string) any {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true":
		return true
	case "false":
		return false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return int(i)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}
