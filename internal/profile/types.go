// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

// Package profile imports a Home Connect profile (the DeviceDescription
// and FeatureMapping XML plus the per-device JSON index produced by the
// Home Connect Profile Downloader) into a tolerant device-description
// object model, per docs/02-data-model.md §4/§5.
package profile

// ProtocolType is the coarse wire type that drives value casting
// (docs/02-data-model.md §4.1). The words are part of the web API.
type ProtocolType string

// ProtocolType values.
const (
	ProtocolBoolean ProtocolType = "Boolean"
	ProtocolInteger ProtocolType = "Integer"
	ProtocolFloat   ProtocolType = "Float"
	ProtocolString  ProtocolType = "String"
	ProtocolObject  ProtocolType = "Object"
)

// refType is what a refCID says of a feature's value: how it is cast, and
// what it measures. meaning is the content type the web API reports; it is
// empty where only the cast is known.
type refType struct {
	wire    ProtocolType
	meaning string
}

// refTypes are the types by refCID, grouped by what they mean here
// (docs/02-data-model.md §4).
var refTypes = map[int]refType{
	// Shown with a unit or a device class (internal/hass deviceClassAndUnit).
	7: {ProtocolFloat, "temperatureCelsius"}, 8: {ProtocolFloat, "temperatureFahrenheit"},
	35: {ProtocolFloat, "power"}, 36: {ProtocolFloat, "energy"},
	17: {ProtocolFloat, "percent"}, 31: {ProtocolInteger, "rpm"},
	16: {ProtocolInteger, "timeSpan"}, 18: {ProtocolInteger, "dbm"}, 19: {ProtocolInteger, "weight"},

	// Plain values: a flag, a number, a text, a member of an enumeration.
	1: {ProtocolBoolean, "boolean"}, 3: {ProtocolInteger, "enumeration"},
	2: {ProtocolInteger, "integer"}, 37: {ProtocolInteger, "bigInteger"}, 4: {ProtocolFloat, "float"},
	5: {ProtocolString, "string"}, 10: {ProtocolString, "hexBinary"}, 50: {ProtocolString, "csv"},

	// Other quantities, which appear as a bare number.
	33: {ProtocolFloat, "length"}, 34: {ProtocolFloat, "area"}, 39: {ProtocolFloat, "speed"},
	41: {ProtocolFloat, "weightPound"}, 65: {ProtocolFloat, "weightOunces"},
	20: {ProtocolInteger, "liquidVolume"}, 64: {ProtocolFloat, "liquidVolumeThroughput"}, 32: {ProtocolInteger, "flowRate"},
	24: {ProtocolInteger, "waterHardness"}, 47: {ProtocolInteger, "byteLength"},

	// Amounts of a recipe.
	46: {ProtocolFloat, "piece"}, 59: {ProtocolInteger, "portion"}, 58: {wire: ProtocolInteger},
	43: {ProtocolFloat, "teaspoon"}, 44: {wire: ProtocolFloat}, 45: {wire: ProtocolFloat},
	51: {ProtocolFloat, "leaf"}, 52: {ProtocolFloat, "bunch"},
	53: {wire: ProtocolFloat}, 54: {wire: ProtocolFloat}, 55: {wire: ProtocolFloat},
	56: {wire: ProtocolFloat}, 57: {wire: ProtocolFloat},

	// Points in time, sent as text; a time zone is an object.
	6: {ProtocolString, "dateTime"}, 61: {ProtocolString, "utcDateTime"},
	22: {ProtocolString, "date"}, 23: {ProtocolString, "time"}, 49: {ProtocolObject, "timezone"},

	// References to something else.
	21: {ProtocolInteger, "uidValue"}, 38: {ProtocolInteger, "identifier"}, 48: {ProtocolString, "uuid"},

	// Structures, and a color as text.
	40: {ProtocolObject, "programInstruction"}, 62: {ProtocolObject, "programRunSummary"},
	63: {ProtocolObject, "programSessionSummary"}, 42: {ProtocolObject, "localeString"},
	25: {ProtocolObject, "point2D"}, 27: {ProtocolObject, "line2D"}, 26: {ProtocolObject, "pose2D"},
	30: {ProtocolString, "rgb"},
}

// firstList to lastList are the lists, which arrive as JSON: a scalar type
// n has its list at n+128, and a few complex types stand between them.
const (
	firstList = 129
	lastList  = 194
)

// ProtocolTypeFor returns the wire type for a refCID, defaulting to String.
func ProtocolTypeFor(refCID int) ProtocolType {
	if refCID >= firstList && refCID <= lastList {
		return ProtocolObject
	}
	if t, ok := refTypes[refCID]; ok {
		return t.wire
	}
	return ProtocolString
}

// ContentTypeFor returns the fine content type for a refCID, or "".
func ContentTypeFor(refCID int) string {
	return refTypes[refCID].meaning
}
