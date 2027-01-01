# The local Home Connect protocol

What a Home Connect appliance speaks on the LAN, as far as this project uses
it. `internal/homeconnect` is written from this page, and its comments cite the
sections.

There is no public specification. The facts here come from

- the Python library
  [`homeconnect_websocket`](https://github.com/chris-mc1/homeconnect_websocket)
  1.5.3, read for what it puts on the wire and expects back, and its notes on
  the services;
- reports in its issues and in those of the integration built on it
  ([`05-resilience.md`](05-resilience.md) lists them);
- this project's own runs against a dishwasher, a hob and a washer, and the
  measurements a user made on a hood (issue #93).

Where a statement rests on one model or on a report alone, it says so. What an
appliance does beyond that is not known here.

---

## 1. Transport

The appliance is the WebSocket server, at the path `/homeconnect`. It speaks
one of two variants, and the profile (`connectionType`,
[`03-profile-format.md`](03-profile-format.md)) says which:

| `connectionType` | Address | Protection of a message |
|---|---|---|
| `AES` | `ws://<host>:80/homeconnect` | every message is encrypted and authenticated by the protocol (§3) |
| `TLS` | `wss://<host>:443/homeconnect` | TLS 1.2 with a pre-shared key (§4), the message itself is plain text |

The upgrade request needs no additional header, no origin and no subprotocol:
who has the key is authorized.

An IPv6 address stands in brackets in the URL. `applianceURL` accepts it with
and without them, and writes the zone of a link-local address
percent-encoded (`%25`).

**Liveness.** An appliance that vanishes does not close the connection. The
session sends a WebSocket ping every `HEARTBEAT` seconds (20 by default) and
gives up the connection when a ping is not answered within the same time.

---

## 2. Keys

The profile gives a pre-shared key (`key`, 32 bytes) and, for `AES`, an
initialization vector (`iv`, 16 bytes). Both are URL-safe Base64 without
padding.

TLS uses the pre-shared key as it is. AES derives two keys from it, each with
one HMAC-SHA256 whose message is a three-letter ASCII label:

| Key | Label | Used for |
|---|---|---|
| cipher key | `ENC` | AES-256 in CBC mode |
| MAC key | `MAC` | the check value of each message |

The vector is used as it is: it starts the cipher, and it is the first part of
the input of every check value.

---

## 3. A message in AES mode

### 3.1 The frame

A message is one binary WebSocket frame: the ciphertext and, behind it, a check
value of 16 bytes. The ciphertext is a multiple of 16 bytes, so the shortest
frame has 32.

The check value is the first half of an HMAC-SHA256 under the MAC key over four
parts, in this order:

1. the vector,
2. one byte for the sender: `E` (0x45) from us, `C` (0x43) from the appliance,
3. the check value of the message before in the same direction, 16 zero bytes
   for the first,
4. the ciphertext.

Each direction has a state of its own that lasts as long as the connection:
that previous check value, and the CBC chain, which is not restarted for a
message but continues with the last block of the one before.

### 3.2 Sending

The text is padded, encrypted, and then gets its check value. The padding is
the protocol's own, not PKCS #7: a zero byte, random bytes, and as the last
byte the number of padding bytes. There are at least two, so a text that leaves
room for one byte only gets a whole block more:

| Length of the text | Padding |
|---|---|
| 0 | 16 |
| 1 | 15 |
| 15 | 17 |
| 16 | 16 |

### 3.3 Receiving

`AESCrypto.Decrypt` first refuses a frame that is too short or no multiple of
16 bytes, then compares the check value, in constant time, and decrypts only
when it is right. The last byte of the clear text says how much of it is
padding; a number that is zero or larger than the text is an error.

### 3.4 When the chain breaks

Both states only fit as long as every frame of the connection has passed
through them in order. After one that was lost, was not binary or failed a
check, no later one can be verified, and the protocol has no message to start
over. The issues of `homeconnect_websocket` have a report of thousands of
failed checks within some thirteen hours (no. 62).

So this project

- treats the first such error as the end of the connection and reconnects,
- encrypts and writes under one lock, so frames leave in the order the chain
  advanced,
- starts both chains anew for each connection.

After a failed check or read the connection is closed at once, without a closing
handshake. Any other end, a failed ping included, tries to send a close frame
and is over within five seconds; when the session has just cancelled its read,
the connection may already be closed and no frame is sent (`wsLink`).

### 3.5 What the check value covers

Within one connection a right check value says that the frame is from a holder
of the key, is unchanged, and is the next one in its direction. Two things are
outside of it, by the design of the protocol:

- **The connection.** Both chains start from the same values each time, and
  nothing in the check value names the connection. The frames of an earlier
  connection, in their order, therefore pass the check in a later one too. The
  `sID` and the first `msgID` come from the appliance (§6.1), and the answer to
  `/ci/authentication` has nothing this project knows how to check against the
  `nonce`.
- **Liveness.** The ping of §1 is a WebSocket frame and has no check value. Its
  answer says that something at the address speaks WebSocket, not that the
  appliance's messages arrive without delay.

So for an `AES` appliance `connected` means that the frames are genuine, not
that they are recent. The bridge cannot add what is missing from its side alone.
Two things would have to be known of the appliances first, and are not known
here: whether each connection's first message differs from those before (if one
does not, a repeated message is normal and cannot be refused), and whether an
appliance answers a request that is repeated regularly in an open session (its
answer would have a check value, unlike that to a ping). Keep `AES` appliances
and the bridge in a network whose devices you trust. The TLS variant (§4) does
not have this property: its handshake derives new keys for each connection.

---

## 4. TLS with a pre-shared key

TLS 1.2 is the highest version, the cipher suites are those with a pre-shared
key, the client gives no identity, and the appliance has no certificate to
check. One of this project's appliances chose
`ECDHE-PSK-CHACHA20-POLY1305`. Messages are text frames.

Go's `crypto/tls` has no such suites for TLS 1.2. The transport is therefore in
a build of its own (build tag `tlspsk`, cgo with OpenSSL); in the other build a
TLS appliance is reported as offline with `ErrTLSPSKUnsupported`. The Docker
images and the add-on have it.

---

## 5. A message

JSON without white space:

```json
{"sID":17,"msgID":204,"resource":"/ro/values","version":1,"action":"NOTIFY","data":[{"uid":4133,"value":3}]}
```

- `resource` is the address: a service of two letters and a name in it.
- `action` is `GET` or `POST` for a request, `RESPONSE` for the answer to one,
  and `NOTIFY` for a message without an answer. `DELETE` exists for the running
  program (§7).
- `msgID` ties an answer to its request; the answer repeats it. `sID` is the
  number of the session.
- `version` is the version of the service the message is written for.
- `data` is the content, a list also when it has one element.
- `code` is in an answer that refuses the request (§9), instead of `data`.

`DecodeMessage` is lenient, because firmwares differ: a number may arrive as a
string, `data` as a single object, and a list may have a stray quote behind it
(`]"`), which is read away when the text is otherwise no JSON.

---

## 6. Opening a session

### 6.1 The appliance begins

The first message comes from the appliance: a `POST` to `/ei/initialValues`. It
sets the `sID` of the session, and its element `edMsgID` is the `msgID` of our
first request. Each request after it counts one up.

### 6.2 The exchange

| | We send | When | An error in the answer |
|---|---|---|---|
| 1 | the `RESPONSE` to `/ei/initialValues`: who we are | always | — |
| 2 | `GET /ci/services`, in version 1 | always | ends the attempt |
| 3 | `GET /ci/authentication` with a `nonce`: 32 random bytes in URL-safe Base64 | `ci` below version 3 | ends the attempt |
| 4 | `GET /ci/info` | `ci` below version 3 | is logged |
| 5 | `GET /iz/info` | the service `iz` exists | is logged |
| 6 | `NOTIFY /ei/deviceReady` | `/ei/initialValues` came in version 2 | — |
| 7 | `GET /ni/info` | the service `ni` exists | is logged |

Step 1 names three things: `deviceType`, which is the word `Application`, or
the number 2 when the appliance's message came in version 1; `deviceName`,
which is free; and `deviceID`, which is free as well. They have to stand in
this order. A firmware was seen that reads them by position and answers every
later request with 403 when the order differs (issue #64), so the payload is
written from a struct and not from a map.

Step 2 returns the services with their versions, which steps 3 to 7 and §6.4
use.

### 6.3 The first values

After the exchange the session asks for `/ro/allDescriptionChanges` and
`/ro/allMandatoryValues`; the answers have the form of an update (§7) and are
applied in the order of arrival, like one. Some
appliances answer one of them with 500 (reports: `05-resilience.md` FK-2). A
code from 500 up leaves the connection open, and the request is made again
after 5 seconds, then with a growing pause of at most 5 minutes, up to ten times.
Until one is answered the values arrive only as they change.

### 6.4 What a request gets by itself

`resolveDefaults` fills what the caller left empty: the `version` the
appliance gave for the service of the resource, 1 for a service it did not
name; the `sID`; the next `msgID`.

### 6.5 Answers

A request waits `SEND_TIMEOUT` seconds (20 by default) for the `RESPONSE` with
its `msgID`. After two requests in a row without an answer the connection is replaced,
although the appliance still answers the pings (§1). Everything that answers no open request goes to the handler for
updates.

---

## 7. Values, commands and programs

The service `ro` carries the operation. A feature is named by its `uid`; the
profile gives the name and the type ([`02-data-model.md`](02-data-model.md)).

**Updates** come as `NOTIFY` to `/ro/values` and `/ro/descriptionChange`. An
element has the `uid` and any of `value`, `access`, `available`, `execution`,
`min`, `max` and `stepSize`; what is missing did not change. An unknown `uid`
is ignored.

**Writing** a setting, an option or a command is a `POST` to `/ro/values` with
`uid` and `value`. The answer without a `code` means that the appliance took
the request; the value itself is confirmed by the update that follows.

**Programs** have two resources, and both take the `uid` of the program and a
list of options, each with `uid` and `value`:

| Request | Effect |
|---|---|
| `POST /ro/selectedProgram` | chooses the program |
| `POST /ro/activeProgram` | starts it |
| `DELETE /ro/activeProgram` | ends the running one; reported for hoods, not tried here |

Which of them an appliance accepts for a start differs
(`05-resilience.md` FK-4), and it accepts one only while the feature
`BSH.Common.Root.ActiveProgram` is writable (FK-5).

---

## 8. Resources

The resources this project uses are in §6 and §7. An appliance's hardware is
described by `/ci/info` or `/iz/info`. An answer looks like this (the values
are made up):

```json
{"brand":"MUSTER","vib":"T800X1","eNumber":"T800X1/01","deviceInfo":"TOASTER",
 "serialNumber":"000000000000000001","mac":"02-00-00-00-00-01",
 "swVersion":"1.0.0","hwVersion":"1.0"}
```

`serialNumber`, `mac`, `deviceID` and `shipSki` identify the appliance and are
never logged or published (`03-profile-format.md` §6). `/ni/info` describes the
network connection; its answer has the name of the Wi-Fi and the addresses.

`ci` has further resources for the time zone, the network and the paired
devices. This project does not ask for them.

---

## 9. Response codes

A `code` in an answer refuses the request. There are three groups; the names
are those of the diagnostic reports and of the log.

**HTTP status codes**, with the meaning they have there: 200 and 202, 400, 403
to 405, 413, 414, 429, 500 to 504, and 507 for a lack of memory.

**Six refusals in three forms.** The number of the first column is for an
access of any kind; the next is the same refusal of a write, the one after it
of a read.

| From | Refusal |
|---|---|
| 512 | the `uid` is unknown |
| 515 | the feature is busy |
| 518 | no access |
| 521 | no access, for the list the feature is in |
| 524 | the feature is not available |
| 527 | not available, for the list the feature is in |

**Single refusals:**

| About | Codes |
|---|---|
| the request | 530 not executed, 531 value out of range, 532 the value is no valid `uid`, 533 incomplete, 534 inconsistent, 535 the command is violated, 536 wrong format |
| what is allowed at the appliance | 537 remote control is off, 538 remote start is off, 539 somebody operates it by hand |
| its state | 540 the state of the appliance does not permit it, 541 that of the program does not |
| a connection it needs | 542 to the manufacturer's servers, 543 to the energy management, 544 to the local Wi-Fi |

541 is the usual answer to a write at the wrong moment (`05-resilience.md`
FK-5).

---

## 10. Connection states and reconnecting

`Manager` publishes one of six states:

| State | Meaning |
|---|---|
| `connecting` | an attempt runs, from the dial to the first values; for how long at most is below |
| `connected` | the session is open |
| `reconnecting` | an open connection was lost |
| `offline` | the attempt failed; the next one follows |
| `closing`, `closed` | the daemon ends |

Each step of an attempt has a limit: the dial with the upgrade gets
`HANDSHAKE_TIMEOUT` (60 seconds by default), the wait for the appliance's first
message (§6.1) the same again, and each request `SEND_TIMEOUT` (20 seconds). The
attempt as a whole ends after the sum of them, two times `HANDSHAKE_TIMEOUT` and
seven times `SEND_TIMEOUT` (`ConnectLimit`), 260 seconds by default. So an
address that accepts a connection and then stays silent is `offline` after one
minute, and is tried again like any other.

The wait after a failed attempt starts at `RECONNECT_INITIAL` and doubles up to
`RECONNECT_MAX`, each with a random part of up to `RECONNECT_JITTER` in both
directions. It starts again at the first value only after a connection that
stood for a minute. An appliance that is switched off is a normal state: attempts go
on, and their log line appears at most once an hour.

Nothing survives from one connection to the next: the socket, both chains of
§3, the `sID`, the `msgID`, the versions of the services and the open requests
are new, and the first values are asked for again.
