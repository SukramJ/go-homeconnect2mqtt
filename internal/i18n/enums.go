// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

// Package i18n localizes Home Connect enum member values for Home Assistant
// dropdowns. Because an MQTT-discovery entity cannot use HA's native enum
// translations (those ship with a native integration), the localized label is
// baked into the discovery `options` and templates and into the reverse
// command mapping. The published state stays the member name.
//
// The German catalogue is catalog_gen.go. Lookups are
// normalized (lower-cased, non-alphanumerics stripped) so a member name matches
// regardless of its casing/separators; an uncatalogued value falls back to the
// original (English) name, keeping options and state consistent.
package i18n

import (
	"errors"
	"strings"
)

// norm reduces an enum member name / label to its lookup key: lower-cased with
// every non-alphanumeric rune removed (so "Double_Shot", "DoubleShot" and
// "double shot" all collapse to "doubleshot").
func norm(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isNumeric reports whether s is a bare number ("60", "90", "001"). Such values
// are power levels / indices / durations and must never be "translated": a flat
// catalogue cannot tell a hob power level "60" from a program leaf "60".
func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// EnumLabel returns the localized label for an enum member name, or the name
// unchanged when the language is not localized, the value is numeric, or it is
// uncatalogued.
func EnumLabel(name, lang string) string {
	if lang == "de" && !isNumeric(name) {
		if de, ok := enumDEGen[norm(name)]; ok {
			return de
		}
	}
	return name
}

// Reasons a value is no member of an enumeration, or not one only.
var (
	ErrNoMember        = errors.New("the value is no member of the enumeration")
	ErrAmbiguousMember = errors.New("the value fits more than one member of the enumeration")
)

// EnumOptions returns the labels of members, in their order, for a list to
// choose from: a label that several members share has the member's name behind
// it, so that each can be told apart and chosen.
func EnumOptions(members []string, lang string) []string {
	count := make(map[string]int, len(members))
	out := make([]string, len(members))
	for i, m := range members {
		out[i] = EnumLabel(m, lang)
		count[out[i]]++
	}
	for i, m := range members {
		if count[out[i]] > 1 && out[i] != m {
			out[i] += " (" + m + ")"
		}
	}
	return out
}

// EnumMember finds the member a value of the write path means and returns its
// index in members, the names one enumeration has. The first of these that
// fits decides, and when it fits more than one member the value is refused:
//
//  1. the member's name,
//  2. the name in another case,
//  3. the label in lang, alone or as EnumOptions has it,
//  4. the label in another case,
//  5. name or label without regard to separators, "+" read as "plus".
//
// A bare number is only compared with names, see isNumeric.
func EnumMember(value, lang string, members []string) (int, error) {
	options := EnumOptions(members, lang)
	key := looseKey(value)
	fits := []func(i int) bool{
		func(i int) bool { return members[i] == value },
		func(i int) bool { return strings.EqualFold(members[i], value) },
	}
	if !isNumeric(value) && key != "" {
		fits = append(fits,
			func(i int) bool { return EnumLabel(members[i], lang) == value || options[i] == value },
			func(i int) bool {
				return strings.EqualFold(EnumLabel(members[i], lang), value) || strings.EqualFold(options[i], value)
			},
			func(i int) bool {
				return looseKey(members[i]) == key || looseKey(EnumLabel(members[i], lang)) == key
			},
		)
	}
	for _, fit := range fits {
		found := -1
		for i := range members {
			if !fit(i) {
				continue
			}
			if found >= 0 {
				return -1, ErrAmbiguousMember
			}
			found = i
		}
		if found >= 0 {
			return found, nil
		}
	}
	return -1, ErrNoMember
}

// looseKey is norm for a value somebody typed: "Normal +" is not "Normal".
func looseKey(s string) string { return norm(strings.ReplaceAll(s, "+", "plus")) }
