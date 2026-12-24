# The data model of an appliance

How `internal/profile` and `internal/homeconnect` turn the profile of an
appliance into features with a type and a value. The sources of the facts are
those of [`01-protocol.md`](01-protocol.md), and the profiles of the
appliances this project ran against. The example in
[`07-reference-sources.md`](07-reference-sources.md) has one element of each
kind.

---

## 1. Two files, one number

A profile describes an appliance in two XML files:

- **DeviceDescription** has the structure: which features exist, of which kind
  and type, and what may be done with them;
- **FeatureMapping** has the names: of the features, of the members of
  enumerations and of errors.

What joins them is the `uid`, a hexadecimal number. The appliance itself uses
only the `uid` (as a decimal number) in its messages, so without the profile a
value has neither a name nor a type.

---

## 2. DeviceDescription

The root `<device>` has a `<description>` with brand, type, model, version and
revision, and then the features. The element of a feature says its kind:

| Element | Container, which may contain itself | Kind |
|---|---|---|
| `status` | `statusList` | a state the appliance reports |
| `setting` | `settingList` | a setting that lasts |
| `option` | `optionList` | an option of a program |
| `program` | `programGroup` | a program, with the options it takes |
| `event` | `eventList` | something that happened, such as a finished program |
| `command` | `commandList` | an action |
| `selectedProgram`, `activeProgram` | none, once each | the chosen and the running program |
| `protectionPort` | none, once | no entity in Home Assistant; a value it reports goes to its status topic |

`enumerationTypeList` declares the enumerations with the numbers of their
members. One with `subsetOf` is a selection from another one.

What the parser reads from the attributes:

- **Numbers in hexadecimal:** `uid`, `refUID` (an option of a program points
  with it to the option itself), `refCID` (the type, §4), `refDID` (how the
  appliance stores the value; kept, not used), `enumerationType` and `enid`.
- **Words, in any case, kept in lower case:** `access` (`read`, `readwrite`,
  `writeonly`, `readstatic`, `none`), `execution` of a program (`selectonly`,
  `startonly`, `selectandstart`, `none`), `level` and `handling` of an event.
- **Flags:** `available`, true when it is missing; `liveUpdate` and `default`
  of a program's option, false when missing.
- **Decimal numbers:** `min`, `max`, `stepSize`; each is known or not.
- **Text:** `initValue` and `default` of a feature; kept, not used.

An element with an unusable `uid` is skipped with a log line, and the rest of
the appliance is parsed. Descriptions differ from model to model, and one odd
element must not cost the others.

---

## 3. FeatureMapping

Three lists, each read into a map: features by `refUID`, errors by `refEID`,
and the members of the enumeration `refENID` by `refValue`. The identifiers
are hexadecimal, the value of a member is decimal. An entry whose number cannot
be read is left out.

---

## 4. Types

The `refCID` says two things about a value. `internal/profile/types.go` has
both in one table, `refTypes`.

### 4.1 How the value is written: `ProtocolType`

| `ProtocolType` | On the wire | `refCID` |
|---|---|---|
| `Boolean` | `true`, `false` | 1 |
| `Integer` | a number without a fraction | 2, 3, 16, 18–21, 24, 31, 32, 37, 38, 47, 58, 59 |
| `Float` | a number | 4, 7, 8, 17, 33–36, 39, 41, 43–46, 51–57, 64, 65 |
| `String` | text | 5, 6, 10, 22, 23, 30, 48, 50, 61, and every number not named here |
| `Object` | JSON | 25–27, 40, 42, 49, 62, 63, and all lists: 129–194 |

### 4.2 What the value means: `ContentType`

Discovery derives a unit and a device class from nine of them:

| Meaning | `refCID` | In Home Assistant |
|---|---|---|
| temperature | 7, 8 | `temperature`, °C and °F |
| time span | 16 | `duration`, s |
| power, energy | 35, 36 | `power`, W; `energy`, Wh |
| weight | 19 | `weight`, g |
| signal strength | 18 | `signal_strength`, dBm |
| share, speed of rotation | 17, 31 | only a unit: %, rpm |

The device API ([`08-web-api.md`](08-web-api.md)) reports the meaning of every
feature by a word, `content_type`. `refTypes` has the words, grouped by what
they mean; a number without a word gives an empty text.

An enumeration (`refCID` 3) is an integer whose names are in the enumeration
the feature points to.

---

## 5. From the files to the features

`ParseDescription` works in this order, because each step needs the one
before:

1. read the names of the FeatureMapping;
2. add the enumerations declared as a subset, with the names of the one they
   are taken from;
3. walk the lists of the DeviceDescription and make an `Entry` of each
   element: its kind, its name by the `uid`, its two types by the `refCID`,
   its enumeration;
4. give the chosen and the running program an enumeration of all programs, so
   that their value, a `uid`, has a name.

`hc-util parse` stores the result as JSON, and the daemon loads that.

---

## 6. A feature at run time

`Entity` is an `Entry` with the state the appliance reports. `Appliance` finds
it by `uid` for a message and by name for a topic.

### 6.1 State

An entity has the last reported value, the value of the last write the
appliance accepted, and its own copy of `access`, `available`, the limits and
`execution`, because all of these change while the appliance runs.

### 6.2 What is shown

`Value` is the name of the member for an enumeration. A number the enumeration
does not have is shown as the number. Any other value is shown as it is.

### 6.3 An update

`update` applies the parts an update has (`01-protocol.md` §7) and leaves the
rest. The words among them are put in lower case, as the parser does.

### 6.4 A write

A write needs an `access` of `readwrite` or `writeonly`, and `available`.
`resolveWriteValue` then makes the value for the wire: the number of a named
member, or the number itself when a number was given; a value cast to the type
for everything else. A `Float` whose step is 1 is written without a fraction
when it has none, since an appliance was reported that refuses `4.0` and takes
`4`.

### 6.5 Casting

| Type | From the wire |
|---|---|
| `Boolean` | `true` and `false`, also as text; a number, also as text, is true when it is not zero |
| `Integer`, `Float` | a number, also as text, and a flag as 1 or 0; what is no number stays as it is |
| `String` | the text, or the value written as text |
| `Object` | as it came |

---

## 7. Deviations to expect

Reports of appliances that differ from their description, and what the code
does:

| Seen | Handled by |
|---|---|
| a word in capitals (`SELECTANDSTART`) | lower case in the parser and in updates |
| a number without a member in the enumeration | shown as the number |
| an update for a `uid` that is not in the profile | ignored, with a debug line |
| the running program is one the profile does not have | shown as its `uid`; discovery publishes no value for it |
| features outside `BSH.Common` | no name is required or assumed; every feature is published |

The decoder of messages also accepts `sID`, `msgID` and `version` as text
(`01-protocol.md` §5).

---

## 8. Names

A name is a path with dots: a domain (`BSH.Common` for what all appliances
share, `Dishcare.Dishwasher`, `Cooking.Hob`, `LaundryCare.Washer`,
`Refrigeration` and others), a kind (`Status`, `Setting`, `Option`, `Event`,
`Command`, `Program`, `Root`), and the rest, which may have parts of its own.
The topic of a feature is this path with slashes
([`04-device-mapping.md`](04-device-mapping.md) §6.1).
