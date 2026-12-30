// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package config

import (
	"fmt"
	"net/netip"
	"strings"
)

// TrustedProxies is WEB_TRUSTED_PROXIES as prefixes. [Validate] has refused
// what does not parse.
func (c *Config) TrustedProxies() []netip.Prefix { return parsePrefixes(c.WebTrustedProxies) }

// AllowedPeers is WEB_ALLOWED_PEERS as prefixes. [Validate] has refused what
// does not parse.
func (c *Config) AllowedPeers() []netip.Prefix { return parsePrefixes(c.WebAllowedPeers) }

func parsePrefixes(entries []string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range entries {
		if p, err := parsePrefix(s); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// parsePrefix reads an address or a CIDR prefix; a bare address is a prefix
// of that one address.
func parsePrefix(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("neither an address nor a prefix: %q", s)
	}
	return p, nil
}

// webAccessIssues checks the keys that say who may open the page.
func webAccessIssues(c *Config) []string {
	var issues []string
	for _, h := range c.WebAllowedHosts {
		if _, err := netip.ParseAddr(h); err != nil && strings.ContainsAny(h, ":/@* \t") {
			issues = append(issues, fmt.Sprintf("WEB_ALLOWED_HOSTS takes names without scheme, port or wildcard, got %q", h))
		}
	}
	for _, l := range []struct {
		key     string
		entries []string
	}{{"WEB_TRUSTED_PROXIES", c.WebTrustedProxies}, {"WEB_ALLOWED_PEERS", c.WebAllowedPeers}} {
		for _, s := range l.entries {
			if _, err := parsePrefix(s); err != nil {
				issues = append(issues, fmt.Sprintf("%s takes addresses and CIDR prefixes such as 192.0.2.10 or 192.0.2.0/24, got %q", l.key, s))
			}
		}
	}
	return issues
}
