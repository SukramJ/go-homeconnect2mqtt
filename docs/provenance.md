# Provenance: where a fact about an appliance comes from

go-homeconnect2mqtt states facts about systems it does not own: the appliances,
their local protocol, the profile and Home Assistant. They end up in code
comments, in these pages and in what a user is told. A reader has to be able to
check them.

## The rule

1. **The protocol has no public specification.** What is known of it is in
   [`01-protocol.md`](01-protocol.md) and [`02-data-model.md`](02-data-model.md),
   with the sources at the head of the first. Code cites the section
   (`docs/01-protocol.md §3.3`).
2. **A statement about an appliance names the model it was seen on**, and
   whether this project saw it or a user reported it. What was seen on one
   model is not stated for all. A report in the issues of another project is
   named with that project, never by its number alone: a bare number is an
   issue of this repository.
3. **Names, types and numbers of features come from the profile** of the
   appliance. The tables in this repository only add to them.
4. **What Home Assistant accepts comes from `go-ha-catalog`**, which is
   extracted from Home Assistant Core, and from `go-hamqtt`.
5. **What is not known is not written as a fact.** "Untested" and "not
   observed" are complete statements.
6. **Nothing that identifies an appliance is in the repository**: no key, no
   serial number, no hardware address, no `haId` of a real device. Examples are
   made up.

## Where the files come from

1. The second line of a file's head names the project's authors, those of
   [`AUTHORS`](../AUTHORS). A file with a portion of another project names it on
   the same line, with holder and licence:

   ```text
   // SPDX-License-Identifier: MIT
   // Copyright (C) 2026 The go-homeconnect2mqtt Authors. Portions derived from <project>, Copyright <years> <holder>, <licence>.
   ```

   A portion is about five statements, members or table rows in the source's
   order that neither a protocol nor a required behaviour fixes; in doubt it is
   one. Portions are taken only from a project whose licence permits it. A page
   has no head; it says so in a sentence.
2. A file, or a connected part of it, that follows a source file function by
   function says so in a comment of its own:
   `// Structure: parallel to <path> (<project>) — <reason>.`
3. Comments and pages are in this project's own words. Another project is
   described, not judged. A comment or a page says what holds and why, without
   the number of a working paper.

`script/headercheck` holds this with the tests: the heads, the notices in
[NOTICE.md](../NOTICE.md), the labels, and the lists beside it (`works.tsv`,
`unheaded.tsv`, `decided.tsv`, `labelled.tsv`). It holds what a file says, not
whether it says enough: a portion without a word of it is found by comparing
with the sources, which is a read.
