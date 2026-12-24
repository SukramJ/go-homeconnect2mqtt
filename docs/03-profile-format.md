# The profile and the setup of an appliance

An appliance answers only who has its key, and it says of its features only
their numbers. Key and names are in the **profile**, which is downloaded once
from the manufacturer's cloud. Everything after that is local.

The archive's format is known from the profiles this project was used with and
from the MIT-licensed integration
[`homeconnect_local_hass`](https://github.com/chris-mc1/homeconnect_local_hass),
which reads the same archive.

---

## 1. Getting it

The
[Home Connect Profile Downloader](https://github.com/bruestel/homeconnect-profile-downloader)
signs in to a Home Connect account and stores a ZIP file with the profiles of
the appliances registered there. The target format to choose is **openHAB**.
[`connecting-devices.md`](connecting-devices.md) walks through it.

---

## 2. What the archive contains

Each appliance has three files: a JSON file, the index, and the two XML files
of [`02-data-model.md`](02-data-model.md). The index names the XML files, so
`hc-util` takes every `*.json` of the archive and follows its references. File
names have no meaning beyond that.

An archive is refused when a file in it unpacks to more than 16 MiB, or all of
them to more than 64 MiB.

---

## 3. The index

| Field | Content |
|---|---|
| `haId` | the identifier of the appliance: the device part of every MQTT topic, and the name of the file `hc-util` writes. Letters, digits, `.`, `_` and `-` are accepted |
| `connectionType` | `AES` or `TLS` (`01-protocol.md` §1) |
| `key` | the pre-shared key; `psk64` in `devices.yaml` |
| `iv` | the initialization vector, with `AES`; `iv64` in `devices.yaml` |
| `deviceDescriptionFileName`, `featureMappingFileName` | the two XML files |
| `brand`, `type`, `vib`, `model` | what the appliance is; `vib` is the model code |

**Host name.** Appliances announce themselves by mDNS. An `AES` appliance is
found under its `haId`, a `TLS` appliance under `<brand>-<type>-<haId>`.
`hc-util parse` prints that name as a comment.

---

## 4. Discovery on the network

Appliances announce the mDNS service `_homeconnect._tcp`, with `id`, `brand`,
`type` and `vib` in the TXT record. This project does not search for it: the
address is configured as `host` in `devices.yaml`. The key `manual_host` is
accepted there and has no effect.

---

## 5. Setting up

1. `hc-util parse` reads the archive, writes the features of each appliance to
   `<haId>.json` and prints the entries for `devices.yaml`, keys included. The
   add-on does this step itself for the archives in its share.
2. The operator adds `host` to each entry.
3. `hc-util connection-test` opens a session with each appliance and closes it
   again.

---

## 6. What stays secret

With the key, anybody in the network can operate the appliance; serial number
and hardware addresses identify it. The log and the diagnostic reports
therefore mask

`psk`, `iv`, `key` in all their spellings, `serialNumber`, `mac`, `shipSki` and
`deviceID`.

`profile.RedactAttr` does it for every log line, by the name of the attribute.
The `haId` is part of the topics and not a secret.

---

## 7. Errors of a profile

| Text | Meaning |
|---|---|
| `invalid_profile_file` | the archive or an index cannot be read, a referenced file is missing, or no `haId` is usable |
| `profile_file_parser_error` | one of the XML files is no XML |
| `appliance_not_in_profile_file` | reserved; nothing returns it |
