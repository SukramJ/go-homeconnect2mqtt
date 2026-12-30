// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package i18n

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestEnumLabel(t *testing.T) {
	cases := []struct{ name, lang, want string }{
		{"Run", "de", "Läuft"},
		{"Closed", "de", "Geschlossen"},
		{"Off", "de", "Aus"},
		{"DelayedStart", "de", "Startvorwahl"},       // CamelCase, normalized
		{"Double_Shot", "de", "Double Shot"},         // separators normalized away
		{"NoSuchMemberXyz", "de", "NoSuchMemberXyz"}, // uncatalogued -> unchanged
		{"60", "de", "60"},                           // bare number -> never translated
		{"90", "de", "90"},                           // (collided with a program leaf before)
		{"Run", "en", "Run"},                         // english display -> unchanged
		{"Run", "fr", "Run"},                         // unsupported lang -> unchanged
	}
	for _, c := range cases {
		if got := EnumLabel(c.name, c.lang); got != c.want {
			t.Errorf("EnumLabel(%q,%q) = %q, want %q", c.name, c.lang, got, c.want)
		}
	}
}

// TestEnumMember pins the order: a member's own name, then a label, and what
// fits two members is refused.
func TestEnumMember(t *testing.T) {
	cases := []struct {
		value, lang string
		members     []string
		want        string
		err         error
	}{
		{"Läuft", "de", []string{"Inactive", "Run"}, "Run", nil},
		{"geschlossen", "de", []string{"Open", "Closed"}, "Closed", nil},
		{"Startvorwahl", "de", []string{"DelayedStart"}, "DelayedStart", nil},
		{"Läuft", "en", []string{"Inactive", "Run"}, "", ErrNoMember},
		{"NoSuchLabelXyz", "de", []string{"Run"}, "", ErrNoMember},
		{"", "de", []string{"Run"}, "", ErrNoMember},

		// The name of one member is the start of another one's label.
		{"Normal", "de", []string{"NormalPlus", "Normal"}, "Normal", nil},
		{"normal", "de", []string{"NormalPlus", "Normal"}, "Normal", nil},
		{"Normal +", "de", []string{"NormalPlus", "Normal"}, "NormalPlus", nil},
		{"normal+", "de", []string{"NormalPlus", "Normal"}, "NormalPlus", nil},
		{"Normal", "de", []string{"NormalPlus"}, "", ErrNoMember},

		// One label for two members.
		{"Aus", "de", []string{"Off", "UlOff"}, "", ErrAmbiguousMember},
		{"Off", "de", []string{"Off", "UlOff"}, "Off", nil},
		{"Aus (UlOff)", "de", []string{"Off", "UlOff"}, "UlOff", nil},
		{"Aus", "de", []string{"UlOff", "On"}, "UlOff", nil},

		// Names that differ in case only, and a name that is there twice.
		{"AUTO", "de", []string{"Auto", "AUTO"}, "AUTO", nil},
		{"auto", "de", []string{"Auto", "AUTO"}, "", ErrAmbiguousMember},
		{"Cotton", "en", []string{"Cotton", "Cotton"}, "", ErrAmbiguousMember},

		// A bare number is a member's name or nothing.
		{"60", "de", []string{"60", "90"}, "60", nil},
		{"1", "de", []string{"Stage1"}, "", ErrNoMember},
		{"Eco 50 °C", "de", []string{"Auto2", "Eco50"}, "Eco50", nil},
		{"Auto 2", "de", []string{"Auto2", "Eco50"}, "Auto2", nil},
	}
	for _, c := range cases {
		got := ""
		i, err := EnumMember(c.value, c.lang, c.members)
		if err == nil {
			got = c.members[i]
		}
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("EnumMember(%q,%q,%q) = %q, %v, want %q, %v", c.value, c.lang, c.members, got, err, c.want, c.err)
		}
	}
}

// TestEveryMemberIsReachable: beside all other members of the catalogue, each
// one is chosen by its name and by the option Home Assistant shows for it.
func TestEveryMemberIsReachable(t *testing.T) {
	members := slices.Sorted(maps.Keys(enumDEGen))
	options := EnumOptions(members, "de")
	seen := map[string]bool{}
	for i, m := range members {
		if seen[options[i]] {
			t.Errorf("option %q is there twice", options[i])
		}
		seen[options[i]] = true
		for _, v := range []string{m, options[i]} {
			if got, err := EnumMember(v, "de", members); err != nil || got != i {
				// The option may be the name of another member; the name wins,
				// and Home Assistant's template sends names.
				if j := slices.IndexFunc(members, func(o string) bool { return strings.EqualFold(o, v) }); j >= 0 && got == j {
					continue
				}
				t.Errorf("EnumMember(%q) = %d, %v, want %d (%s)", v, got, err, i, m)
			}
		}
	}
}
