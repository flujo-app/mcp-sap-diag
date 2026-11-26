# Open source SAP GUI DIAG research (2026-09-25)

## Evidence and acceptance rule

The protocol baseline is traffic between an actual SAP GUI and the live A4H
dispatcher. The headless client must then generate its own DIAG traffic and
show the intended state in A4H; consequential changes need a fresh session
readback. Native traces establish what the real frontend sent, while accepted
headless traces establish what the SAP system actually supports. We do not
infer protocol behavior from a demonstration or simulated SAP server. FOSS
projects, including `open-diag-go` and `pysap`, are parser, codec, and design
references to cross-check against those traces. ECC requires its own live
compatibility run when a system becomes available. Sensitive raw frames stay
outside the repository.

## FOSS implementation references

| Role | Project | What it provides | Limit for our MCP goal |
| --- | --- | --- | --- |
| Go codec/parser | [open-diag-go](https://github.com/oisee/open-diag-go) (MIT) | Pure Go NI/DIAG framing, compression, item and dynpro parsing, PAI construction, classic lists, and experimental Control Framework (`RFC_TR`) handling. Its `tap` and `lens` tools provide packet examples. | Its experimental authenticated client uses capture-shaped answers. Our local MCP extension has live validation for the six A4H SE38 report-read replies, but broader GUI behavior remains to be modeled. |
| Independent packet model | [OWASP pysap](https://github.com/OWASP/pysap) (GPLv2) | Independent Scapy packet model, `SAPDiagConnection`, SAP compression, proxy, and examples for login and dialog packets. Good for checking a Go parser against a second implementation. | The project explicitly lists DIAG completeness as future work. GPL code should not be copied into an MIT server without a licensing decision. |
| Packet dissection | [SecureAuth SAP Wireshark plugin](https://github.com/SecureAuthCorp/SAP-Dissection-plug-in-for-Wireshark) and [Wireshark's SAPDIAG dissector](https://gitlab.com/wireshark/wireshark/-/blob/master/epan/dissectors/packet-sapdiag.c) (GPL) | NI reassembly, DIAG headers and items, security and protocol filters, and an independent way to inspect captures. The SecureAuth plugin documents SAP LZH/LZC decompression and embedded RFC/SNC framing. | Dissection only. Upstream Wireshark's decompression work has a separate [open merge request](https://gitlab.com/wireshark/wireshark/-/merge_requests/8973), so capabilities vary by build. |
| UI behavior comparison | [sap-tui](https://github.com/oisee/sap-tui) and [sap-lsd](https://github.com/oisee/sap-lsd) (MIT) | A read-only DIAG terminal viewer and a DIAG server that drives a real SAP GUI. Useful for testing screen rendering and both ends of the wire using `open-diag-go`. | The viewer does not implement authenticated editing, and the demo server is not an SAP backend. |
| Historical interception | [SAPProx](https://github.com/sensepost/SAPProx) (GPL) | Historical interception and modification of SAP GUI DIAG traffic. | A 2011 proof of concept with Java/JNI and 32-bit binary dependencies; research reference only. |
| SNC probe | [sncscan](https://github.com/usdAG/sncscan) (GPLv3) | Probes SNC requirements on DIAG and SAP Router endpoints, including route strings. Useful when the eventual client must connect to an ECC landscape that requires SNC. | Configuration probe only; it depends on a `pysap` fork and does not implement authenticated dynpro interaction or SNC encryption. |
| Codec reference | [sapcomp](https://git.sr.ht/~xje4/sapcomp) (GPL-2.0-or-later) | TypeScript port of SAP's LZH/LZC compressor and decompressor. Its stricter decoder exposed incompatible DEFLATE features in Go's standard writer; its writer gave A4H an accepted recompressed Control Framework pool. | GPL code is kept outside this server. It does not implement DIAG or the Control Framework envelope. |
| Compatible Go writer | [klauspost/compress/flate](https://pkg.go.dev/github.com/klauspost/compress/flate#NewWriterWindow) (permissively licensed) | A configurable DEFLATE window let our SAP-LZH wrapper encode result tables that both the strict reference decoder and live A4H accepted. | The observed six-answer A4H path works; other SAP releases and arbitrary table contents still need validation. |
| Codec cross-check | [sap-blob-decompress](https://github.com/umsername/sap-blob-decompress) (MIT) | Small independent Go reader for the SAP wrapper and padding around DEFLATE. Useful for validating header and bit alignment. | Decompression only, aimed at database BLOBs; it cannot encode the Control Framework replies that A4H needs. |

The MCP client recognizes complete classic-list SBA/SFE/SLC/text quartets as
screen output and exposes positioned runs through the control inventory and
`diag_read_classic_list_lines`. A headless live A4H run of active disposable
report `Z_DIAG_MCP_250925I` returned four lines and five runs. The expected
`DIAG_MCP_CLASSIC_LIST` text appeared at row 2, column 0 in both the inventory
and a revision-bound list page; a coordinated native SAP GUI run displayed the
same title, marker, date, and separator. Its Back event used `SES` function
mode `50 03` with a blank dynpro descriptor. A4H accepted the headless Back
event, requested a compact frontend object callback, and returned to SE38
after the observed reply. Plain line click, F2, and double-click sent no DIAG
frame on this non-interactive report.

A second active disposable report, `Z_DIAG_MCP_250925L`, defines
`AT LINE-SELECTION`. Native double-click on its `DIAG_MCP_SELECT_ME` line sent
`SES 50 02` (Choose), a row/column cursor, and frontend GUI state; A4H returned
a secondary classic list with `DIAG_MCP_SELECTED`. The headless MCP inventory
offers `click` on non-box text runs only when the live list status advertises
function 2 as Choose. Its generated 123-byte selection PAI omitted native
viewport XML and geometry from the 275-byte GUI PAI; A4H accepted it and
returned the same secondary list. Back restored the primary list, then SE38
after the known compact callback. The secondary list omitted GUI status items,
so status is retained only across classic-list levels with matching session,
system, title, and dialog depth. Both native and headless captures are DPAPI
protected outside the repository. Other list functions, page navigation,
custom hotspots, and ECC behavior remain unverified. RSPARAM is an ALV grid
and does not provide evidence for classic-list interaction.

`open-diag-go` supplies reusable NI and DIAG parsing code; it is not the
behavioral baseline for this client. Its dependency on `open-rfc-go` supplies
NI transport code, while the DIAG route does not call SAP RFC functions or
require RFC gateway access. `pysap` and the dissectors provide independent
parser cross-checks. The existing [SAP GUI scripting MCP server](https://github.com/Hochfrequenz/sapgui.mcp) uses desktop COM or Web GUI automation, so it is outside this design.

The generic inventory also retains each dynpro atom's wire span and parser
status. `diag_read_control_wire` pages the exact atom bytes under the current
screen revision, allowing an unknown atom to be studied without assigning it
a widget action. The headless A4H SE09 test submitted an unsaved description,
then found the same value in a parsed control and in a bounded wire page.
Invisible fields remain redacted at both layers. This validates the fallback
read mechanism; it does not validate a new control action.
The reproducible controls smoke also entered a fresh, unsaved name in SE38,
opened Program Attributes, and read four undecoded `0x7e` dropdown atoms
through `diag_read_control_wire`. It preserved their exact bytes and reported
that option labels were unavailable, rather than inferring choices from a
raw atom body.

[SAPology](https://github.com/kloris/SAPology) contains DIAG probes, but its README says "All rights reserved" rather than granting a FOSS license, so it is excluded from the reusable-code shortlist. The MIT-licensed [sap-blob-decompress](https://github.com/umsername/sap-blob-decompress) is a useful independent decoder check, but its database-BLOB focus and read-only API cannot solve DIAG reply encoding. No reviewed upstream project supplies a complete authenticated GUI client with general Control Framework replies; the six generated replies in our A4H SE38 path are specific to that observed flow.

## Published wire model and research boundary

[Martin Gallo's DIAG protocol research](https://www.coresecurity.com/system/files/publications/2016/05/corelabs-Slides-reversing-breaking-diag-protocol.pdf), especially slides 15–23, describes the outer layers: an NI length prefix, an optional 200-byte dispatcher header, the DIAG header, optional SAP compression, and DIAG items. It distinguishes `APPL` items with a two-byte length from `APPL4` items with a four-byte length, and identifies embedded RFC traffic as DIAG application items. [The pysap protocol documentation](https://pysap.readthedocs.io/en/latest/protocols/SAPDiag.html) provides an independent packet model for those layers.

Those references do not specify the inner `RFC_TR.00` / `.01` Control Framework answer format needed here. The row framing, table metadata, nested compressed streams, value slots, and answer footer described in [our A4H wire notes](diag-a4h-wire-capture.md) come from the local native GUI capture and live A4H probes. They should be checked against other transactions and SAP releases before being treated as general protocol rules.

Rechecking the slide deck on 2026-09-26 confirmed its value for framing and
item boundaries, including the older fixed `DiagMessage` item and the
`APPL`/`APPL4` length difference. It does not describe T100 status rendering
or Control Framework result semantics. The native A4H trace below, rather
than the slides, established those two behaviors.

The captured `RFC_TR.00` calls carry `SAPLOLEA` / `OLE_FLUSH_CALL` inside the
GUI connection. [SAP's OLE documentation](https://help.sap.com/saphelp_snc70/helpdata/en/59/ae3d18488f11d189490000e829fbbd/content.htm?no_cache=true)
describes this as a function called at the frontend from the application
server. Emulating that frontend callback over DIAG does not require opening an
external RFC gateway session; the name still matters when decoding the nested
Control Framework exchange.

## Evidence from the local A4H system

The local A4H trial is reachable at `127.0.0.1:3200`. A transparent NI relay captured one native SAP GUI 7.40 session. The GUI logged in, opened SE38, and displayed standard report `RSPARAM` read-only. The safe item shapes and capture handling are in [the A4H wire notes](diag-a4h-wire-capture.md). The password-bearing payload capture is DPAPI encrypted outside this repository.

`open-diag-go` and `pysap` both completed a headless initial handshake and parsed the A4H login dynpro. The experimental `open-diag-go` terminal client then used a temporary native GUI capture as a logon/control template; it passed authentication and reached an SE38 dynpro. That proves the path is technically possible, but template replay is fragile because Control Framework OLE handles and call sequences are session-specific.

Our [direct DIAG MCP prototype](../servers/mcp-sap-diag/README.md) uses the official Go MCP SDK and the pinned MIT parser. It opens a dispatcher session, sends a generated login PAI and named dynpro actions, and redacts password fields. The one-call `diag_read_report_source_direct` tool logged into live A4H, opened SE38, selected Display, generated all six observed `RFC_TR.01` answers and the editor's `RFC_TR.04` polls, and reached a non-pending screen. It returned 195 characters for `RSPARAM` and 39,701 for `RSPFPAR`, with every capture-template path deliberately nonexistent. The `RSPARAM` source matched the independently decoded native GUI capture.

This establishes a capture-free A4H read path for two GUI 7.40/SE38 report layouts. The larger report's source was carried by a nested LZH stream interrupted by nine fixed editor-record headers. The responder models the frontend handles, properties, feature strings, theme colors, and XML outputs needed by the six calls. A Change-mode probe for standard report `RSPARAM` reached a distinct 129-verb editor setup call; the generated reply was accepted and the editor displayed the active report without saving. DIAG `UI_EVENT_SOURCE` events for Back and Save reached a further two-value Control Framework call. Its generated reply was accepted, but A4H redrew the unchanged editor. This earlier unchanged-buffer event did not transmit source. Transport or debugger screens, older ECC releases, and SNC remain open.

Entering a disposable `Z_` report name in SE38 reached a compact frontend call: compressed `PARAMS` contained three 44-byte descriptors and `VARS` contained four 337-byte values. The inputs were an existing object handle, a GUID and locale `1033`; the output slot requested an object handle. A research-only reply generates type 9 and allocates a frontend handle, using both live table headers. A4H accepted the reply and redrew the SE38 initial screen with the name entered. A native GUI trace then identified `=NEW` as the Create action. The direct client sent it and reached Program Attributes.

The same native trace selected `TRDIR-SUBC` key `1` (Executable program) with a 0x79 DYNT atom and `=DROPDOWN_ENTER_SC`; a later Save opened Object Directory Entry, and Local Object created `Z_DIAG_MCP_250925`. The native editor displayed the generated report skeleton and an unsaved `WRITE sy-datum.` line. The power outage ended that session before editor Save, so the trace does not include a source-write packet.

The direct client now generates the dropdown PAI and the Local Object session function (`SES` bytes `50 07`) from live dynpro state. It created `Z_DIAG_MCP_250925B` through the headless steps and read its 278-character generated source in a fresh DIAG session. The one-call `diag_create_local_report_direct` then created and independently read back `Z_DIAG_MCP_250925D` in local package `$TMP`. This establishes report creation and readback on A4H without a native GUI, ADT, or an external RFC session.

A subsequent coordinated native Save trace supplied the missing write flow. The editor toolbar sent `SES` function bytes `50 0b`; two `SAPLOLEA` frontend callbacks returned an object handle and a source-document URL; `SAPLCNDP` then requested `DP_GET_CLIENT_TABLE45A`. The frontend replied with an `ABAP_SOURCE` envelope and a compressed `DATABIN` table containing UTF-16LE, CR-delimited source. The direct client now generates those replies, including the final DEFLATE block and frontend table marker required by A4H's Save handler. `diag_write_report_source_direct` wrote new source twice to disposable report `Z_DIAG_MCP_250925I`; separate DIAG sessions read back each exact replacement. The method uses neither a native GUI nor captured reply templates at runtime. Its full-source replacement is verified only for the local A4H executable report path. Transports, debugging, older ECC, and SNC remain unverified.

The same generated writer saved a 7,028-character replacement in `Z_DIAG_MCP_250925J`; a fresh DIAG session returned the exact source. This exercised multiple `DATABIN` wire rows beyond the small native example.

A later short-source headless run exposed a decoder assumption rather than a
Save failure. The editor stored a 75-character, two-line report, but the fresh
DIAG reader discarded it because `utf16LEReport` required two line breaks.
Removing that length proxy and checking the UTF-16 text and report declaration
allowed a fresh read of the already saved report. The subsequent one-run
`diag-headless-source-smoke.py` created `Z_DIAG_MCP_260925R`, saved a short
source, activated it, and read the exact source from a new DIAG session. A
separate headless Execute returned a classic list with its expected marker.
The new smoke accepts `--resume` after an uncertain Save so it reads state
before deciding whether another write is needed.

A second coordinated native trace activated disposable report `Z_DIAG_MCP_250925J`. The Program > Activate menu sent `SES` bytes `41 01 09`, opening the inactive-objects list with the current report selected on the Local objects tab. Confirming that selection sent `SES` bytes `50 00`; A4H produced progress frames and a redraw-only `SAPLOLEA` callback, then displayed **Active**. Generated DIAG events following this sequence activated `Z_DIAG_MCP_250925I`; a fresh Change session showed **Active**, while `Z_DIAG_MCP_250925H` was still **Inactive**. The one-call `diag_activate_local_report_direct` then activated H and newly created K, independently verifying **Active** status and unchanged source hashes. It closes the activation session before the final frontend redraw callback, as the Save tool does. This is verified for local A4H reports only.

The first transport read uses the standard SE09 Request/Task > Display
Selection path documented in [SAP's Transport Organizer help](https://help.sap.com/docs/latest/4a368c163b08418890a406d413933ba7/5738e1754eb711d182bf0000e829fbfe.html).
The headless client builds the menu `SES` event from the live menu tree and
answers SE09's compact `SAPLOLEA` callback with an inline `PARAMS` result.
The reply needs the Go compressor's closing byte counted in `VARS`; removing
it caused `CALL_FUNCTION_LZ_EXPAND_ERROR` on A4H. The working reply advanced
to a 29,702-byte `RFC_TR.04` bulk chunk, an `RFC_TR.04` poll, an
`RFC_TR.06` context chunk, and an empty DIAG completion frame. A one-call
`diag_list_transport_requests_research` returned 57 complete ID, owner, and
description rows and marked one row incomplete where text crossed a chunk
boundary. A later joined-item scanner recovered all 58 rows from the same
protected transfer, and a fresh live list returned 55 complete rows with no
incomplete row. SE38 creation still passed an independent fresh-source readback
after this SE09 profile was isolated. This preliminary list reader has not
been validated for other selections, transport changes, ECC, or SNC.

[SAP's request-creation procedure for NetWeaver 7.40](https://help.sap.com/docs/SAP_NETWEAVER_740/4a368c163b08418890a406d413933ba7/5738e1ea4eb711d182bf0000e829fbfe.html)
describes Request/Task > Create, selecting a request type, entering a short
description, and saving. The headless client reached the live A4H Create
radio dialog, selected `KO042-REQ_CONS_K` for Workbench Request, answered the
same compact frontend call, and filled `KO013-AS4TEXT`. Sending `=SAVE`
created disposable request `A4HK900146`; a fresh read-only SE09 list found
its exact description and owner even though the original Save response timed
out. The one-call `diag_create_workbench_request_research` repeated the flow
for `A4HK900148`, verified it in a new DIAG session, and rejected a repeated
description before sending another Save. This is A4H request-header creation
only; object assignment, tasks, release, ECC, and SNC remain open.

On 2026-09-25, the same headless request tool created `A4HK900150` with a
unique smoke description. Its fresh SE09 verification found the ID and exact
description, with `list_partial: false` and no missing Save response. The
generic control smoke separately exercises SE09 menu activation, modal radio
selection, batched unsaved field edits, and modal Cancel; request creation
still invokes an observed A4H callback profile rather than a general one.

An offline comparison of four native Control Framework request/answer pairs
showed that the request already carries the result descriptor and value pool.
In the first pair, the 285-record result descriptor has 45 output slots; the
native answer blanks every input descriptor and retains all 45 output slots.
The answer value pool retains its 257-record width, clears 195 input records,
and fills 20 distinct result records. Result type and value depend on the OLE
verb, including object handles, feature flags, and frontend properties. Live
probes replaced the native answers' value pools with recompressed copies of
the *same* logical bytes, preserving each answer's RFC_TR envelope and row
layout. A patched Go DEFLATE stream was accepted for the first three calls in
the complete source-read flow. On the larger fourth call, all seven Go
compression levels that fit the native layout and three fitting zlib variants
decoded locally but timed out at A4H. The `sapcomp` LZH stream completed that
call and the MCP server again read the 195-character `RSPARAM` source. A
different Go encoder failed even for a small value-only call. The later
strict-decoder comparison identified the excessive back-reference and an
incomplete Huffman tree in two of those streams. These tests establish a
SAP-compatible compressor as a separate requirement from building the dynamic
answer and its RFC_TR envelope. No GPL codec source was copied into this
repository.

An additional resized-table probe separated padding from the encoder. A
reference-codec copy of the fourth value pool was accepted when its table
length counted two extra zero bytes beyond the five-byte trailer, but timed
out with zero or one extra byte. A Go level-6 stream still timed out with 16
extra counted zeros, and a stored-DEFLATE stream closed the connection. The
strict reference decoder then rejected that Go level-6 stream for a
23,259-byte back-reference beyond its 16,122-byte limit; it rejected Go's
Huffman-only stream for an incomplete code-length tree. A permissively
licensed Go encoder with a restricted window produced a stream that the
reference decoder accepted. A4H accepted that stream in the fourth Control
Framework value table, and the same MCP flow read the 195-character source.
The prototype now includes this compressor, with nine observed table streams
decoded by the strict reference implementation and one live A4H replacement.
The table builder still needs the two extra counted zero bytes for this
observed fourth reply. The observed A4H frontend results are now generated;
general frontend result behavior remains unresolved.

The first post-logon control answer can now be rebuilt from the live request's
table headers, counter and socket address, a generated result descriptor and
value-pool skeleton, and Go-compressed tables. Its 17 distinct handle results
are generated by walking the frontend verbs and releasing object IDs through
`FreeObject`; its three scalar result records come from an explicitly modeled
A4H GUI 7.40 frontend profile. All 20 generated result records matched the
native answer, and A4H accepted a live reply using them. Both Go tables
needed two additional counted zero bytes beyond the standard five-byte
trailer. The later source-read flow completed. Subsequent work generated the
first reply's GUI 7.40 identity XML and the remaining observed answers, so
this historical first-reply experiment no longer describes the current limit.

## Engineering sequence

### General control update (2026-09-25)

The retained DIAG inventory now groups dynpro atoms by 16-byte `SES` tokens.
Protected A4H traces showed one session token with two atom groups on the
initial screen, and three session tokens with three atom groups on a stacked
SE09 dialog. The last token's layer is actionable; earlier layers remain
readable. Generic PAI events use that last layer's token and `DYNN.01`
descriptor. Status items are read from the active layer and retained on
same-dynpro redraws that omit `MNUENTRY`; an A4H modal Cancel label remained
visible after an unsaved text edit. A coordinated native SAP GUI capture showed
that Cancel uses an `SES` function-selection mode (`50 0c`), a blank `DYNN.01`,
and the active layer's geometry and cursor, without `UI_EVENT_SOURCE`. The
headless client now emits that shape. In the SE09 trace it closed the detail
dialog and then the remaining Create dialog. Only the observed modal Cancel
function is advertised as clickable; other modal menu and function entries
remain read-only. Background Refresh and Continue buttons are not offered as
dialog actions.

`diag_submit_controls` submits multiple named visible inputs and an optional
advertised button in one PAI, with the inventory revision rechecked under the
session lock. Generic menu, function, radio, and checkbox actions now make the
same revision check immediately before writing. Pending `RFC_TR.00` and
retained `.04` / `.06` transfers are discoverable as separate wire regions;
`diag_read_wire_region` returns at most 4,096 raw bytes per revision-bound
request as hex, with a full-region SHA-256. It exposes evidence without
claiming an ALV, tree, list, or editor widget model. These pages can contain
business data, so the reproducible smoke test records only booleans and keeps
all raw bytes outside the repository. `diag_read_callback_operations` also
pages through the pending call's ordered VERBS records and PARAMS slot
references without showing VARS values or inventing widget semantics.

Malformed DYNT_ATOM lengths no longer erase the whole control inventory.
The client retains complete atoms before the parse error, reports an
`unparsed_atom_tail` with its exact byte count and the parser offset, and
disables generic mutation for that screen. Tail SHA-256 is available by
default; reading its raw bytes needs explicit `allow_unparsed: true` because
they may contain invisible values. This behavior is verified with a
malformed-wire unit fixture; A4H has not emitted a malformed group in the
headless scenarios exercised so far. A separate framed DIAG receive-path
test confirms the decoder retains the partial screen so the inventory can
expose that fallback.

The classic-list run pager provides control IDs beyond the 512-run inventory
limit. A4H accepted a Choose event selected from the pager on the existing
interactive disposable report, and a synthetic 515-run fixture verifies
the later IDs and action gate. A live list with more than 512 runs in one
screen exchange has not yet been observed.

The A4H Program Attributes dynpro exposes four raw `0x7e` dropdown atoms.
Only `TRDIR-SUBC` contains the observed `=DROPDOWN_ENTER_SC` suffix and a
one-byte selected key. The generic inventory now gates `select_key` on that
wire event instead of offering it for every `0x7e` atom. A headless DIAG
selection of key `1` on an unsaved report name returned a non-pending dynpro
where `TRDIR-SUBC` reported `state: selected` and `selected_key: "1"`.
This validates the event for that live control, but option labels and the
selection events of the other three atoms remain unknown.

The pinned `open-diag-go` `FieldIndex` maps a field name to one atom index,
so repeated names in a step loop collapse to one index. The MCP inventory
now keeps atom-indexed IDs for repeated names and withholds mutation actions;
the name-based PAI path also rejects an ambiguous target. A synthetic
two-row fixture checks this behavior. No row-specific DIAG PAI has been
validated on A4H or ECC, so table cells remain read-only at this layer.

The headless A4H smoke test opened SE09, activated an advertised Refresh
button on the main screen, clicked Request/Task > Create, selected the modal
Workbench radio, read a pending callback page, entered and read back an
unsaved request description and project in one PAI, and read a retained bulk page from Display
Selection. A fresh SE38 source read of RSPARAM also passed. It verified that
the background dynpro controls had no click or edit action while the modal
was open and that two clicks on the retained Cancel function closed both
stacked dialogs. The
callback replies that make this
flow possible are still observed A4H profiles; general frontend callback
execution, semantic list/table rows and selection, editor widgets, debugging,
and older ECC behavior are still unresolved. An upstream
[`open-diag-go` pull request](https://github.com/oisee/open-diag-go/pull/1)
adds named indexing for the observed `0x7e` dropdown atom. The library's
`pkg/diag` tests pass; its full suite currently fails in unrelated packages
that reference missing `alv.CompressLevel` and `alv.CompressExact` functions.
Executing RSPARAM directly from the SE38 initial screen produced a 50-verb
`RFC_TR.00` grid setup call in both the headless and native SAP GUI traces.
The native frontend answered with a 14,458-byte `.01` carrying ten result
slots, an `SVARS` feature profile, and `EXPORT_XML` grid state. The headless
research responder now derives its ten result slots from the live request,
allocates seven handles, and generates the observed reply envelope with a
minimal declared GUI 7.40 feature profile. A4H accepted the generated
2,189-byte `.01` reply and advanced to a 205-verb callback. The native GUI's
full feature profile led to a 262-verb next call. A separate native route
through SE38 Display produced a 311-verb ALV initialization call and displayed
the RSPARAM grid. Both native `.01` replies use result type 9 for `GetTable`,
`Force`, `formats`, and `r3TableAutoObj`, and type 8 for `SaveDataToUrl`.
The headless 205-verb callback has 64 result descriptors; all now have a result
type observed in those native replies. Its 51,884-byte decompressed
`RFC_QUEUE` consists of 28 fixed 1,853-byte rows. Each row has a 64-byte
opaque header, a big-endian four-byte sequence, and 1,785 payload bytes.
Consecutive equal headers and sequences group the rows into ten objects. The
two protected native GUI calls each have 34 rows and twelve objects with the
same framing. Every grouped object has one `SAPR3://` reference, and each URL
is linked to a `SetDataFromUrl` `#3` PARAMS/VARS value. The headless VARS pool
has one additional URL for `SaveDataToUrl`. The native `SaveDataToUrl` replies
returned the exact URL supplied in their `#3` input. `GetTable` marks its
output `_RESULT_QUEUEONLY`. Revision-bound MCP tools expose the operation,
parameter, decompressed stream, and joined queue-object bytes without
assigning widget semantics to the opaque parts.

Nested SAP-LZH streams in the queue provide a five-field catalog and grid
data. The live headless A4H packet has five 576-byte catalog records and
192-byte cell slots. Both native SAP GUI packets have five 904-byte catalog
records and 448-byte cell slots. The different widths are an observed effect
of the frontend profiles; the decoder derives them from each packet rather
than copying a fixed width from `open-diag-go`. The field names are `NAME`,
`USER_VALUE`, `DEFAULT_VALUE`, `DEFAULT_USUBS_VALUE`, and `DESCR`. Marker and
cell-index checks recover 136 complete rows, followed by one partial row with
only two cells, in all three traces. The first rows include `Autostart`,
`CPU_CORES`, and `DIR_ATRA`, matching the native GUI display. The text region
starts after a 12-byte cell header and ends before a 52-byte non-text trailer
in both observed profiles. Printable ASCII is exposed as text; undecodable
bytes remain available in the raw queue and are flagged in cell results.
The pending-callback MCP grid tools provide a **read-only preview of wire data**.
They do not claim that the headless frontend can select, edit, scroll, or save
cells. The optional Go test consumes the two
DPAPI-protected native traces through stdin and passed on both; the live
headless smoke test passed the 576/192 geometry, paged all 137 rows in order,
and found no present cell that needed the non-ASCII fallback.

In the headless 205-verb call, 62 type-9 result descriptors reference 20
distinct VARS slots; a read-only copy of frontend handle state simulated 20
handle results without changing the session. One additional type-8
`SaveDataToUrl` result returns the exact URL from that operation's `#3`
input; unlike other observed type-8 strings, the native VARS marker stays
`_RESULT`. One type-2 `SetRowHeight` result returns `0`. The repository
builders reproduced both result records byte for byte in each native GUI
reply. A fresh live headless probe built all 22 distinct logical result
slots on a copy of frontend state. This does not execute the queued objects
or alone constitute an accepted callback reply. Native
`EXPORT_XML` carries `TABLES/DATACHANGES` entries and current-cell state from
the loaded data, and the 262- and 311-verb routes use different shell IDs.
The first headless research reply copied native direct-route data-change
handles `3,4,6` and caused an A4H `MESSAGE_TYPE_X` dump in `TRACE_XML`.
The native field catalog is queue object 2, whereas the headless catalog is
object 1. Shifting those table handles with the observed object offset to
`2,3,5`, while deriving current-cell properties from the decoded grid,
advanced A4H past the 205-verb call. Its next `RFC_TR.00` has 1,698 item
bytes and one 320-byte decoded stream whose SHA-256 matches the native
direct-route next callback exactly. The accepted reply is still a research
profile: queue object lifecycle has not been generalized.

The next native `DP_GET_CLIENT_TABLE` reply returns seven scalar parameters,
a five-column `DATAASC` catalog, the request's 320-byte FORMAT data, and an
empty `PROPS` table. The generated reply matches both native catalog and
footer layouts byte for byte, and its FORMAT data decompresses to the exact
request bytes. The Go compressor's nonfinal block with two trailing zero
bytes caused an A4H `CALL_FUNCTION_LZ_EXPAND_ERROR` dump. Marking the first
block final still dumped; both native GUI streams count ten trailing zero
bytes, and adding that padding made A4H accept the generated answer. The
following 3,318-byte, 17-verb callback had the same decoded PARAMS hash and
stream sizes as native frame 28.

Native frame 29 returns two type-3 current-cell results (`1` and `0`), four
type-9 handle descriptors sharing two VARS slots, and an XML acknowledgment
for the queue-relative data-change tables. The generated row values match
the native value records byte for byte; the XML matches all 18 semantic
tokens. A4H accepted the reply and sent the native-matching 2,288-byte
registry callback. Native frame 31 gives four type-8 `GetRegValueEx` results:
two empty values and the observed Excel and Word application associations.
This declared GUI 7.40 frontend profile reproduced the native PARAMS/VARS
pool byte for byte and was accepted by A4H. The final five `SetProperty`
verbs use no results; the generated reply also matched native frame 33's
logical tables and XML and advanced live A4H to a non-pending report screen.
No Office automation or host registry access is implemented by the client.

The retained grid is now exposed by `diag_list_controls` after the accepted
callback sequence, and `diag_read_grid_rows` reads its 137 rows against the
current screen revision. The live smoke test checked the first row values
after rendering. Grid selection, cell activation, editing, and scrolling
remain unsupported until native input traces and live headless outcomes
establish their DIAG events. RSPARAM is an ALV scenario; the separate active
`Z_` report traces establish classic ABAP list interaction. All raw captures
are DPAPI protected outside the repository.

The live A4H short-source trial also exposed an editor response shape the
previous source decoder missed. Saving a 77-character, three-line source
split its 154 UTF-16LE bytes between two `DATABIN` rows of 120 and 34 bytes
inside the pending editor `RFC_TR.00`; the row boundary interrupted the text.
The decoder now validates the observed `TOTALSIZE`, 120-byte row width, row
count, and row markers before joining the bytes. A fresh headless DIAG session
read back the exact source, activation changed the report from Inactive to
Active, and `=STRT` produced the classic list above. The first Save tool call
had reported a failed readback, so it was not treated as a verified write until
this separate read and activation succeeded. This table framing is validated
on A4H only; other editor layouts remain unsupported until traced.

The reproducible `diag-headless-debug-probe.py` enabled `/h` on SE38 and
executed active disposable report `Z_DIAG_MCP_260925R`. A4H advanced to a
nine-verb `RFC_TR.00` call: three `CreateObject`, `SetDataFromUrl`,
`GetDataAsFormat`, `AssignProperty2`, two `FreeObject`, and `GetGuiVersion`.
The generic callback tools expose the operation and PARAMS tables. The
second `CreateObject` receives `SAPGUI.InfoCtrl.1`; the request contains one
validated `RFC_QUEUE` object and five result slots.

A saved native debugger trace supplies the accepted answer. Frame 24 has
that nine-verb request; frame 25 is the GUI reply; frame 26 is the next
server callback. The GUI reply gives four type-9 handles and a type-3
`GetGuiVersion` return code `0`, a 266-byte `EXPORT_XML` with `COPY/GUI/METRICS`
and `DIMENSIONS`, and DIAG header mode `1` with outer LZC compression.
`TestNativeGetGuiVersionRequestsFromStdin` compares the generated result
descriptor, all 23 VARS records, and the declared XML with the native reply.
They match. The generated uncompressed reply item matches the native item
through offset 744 when the same frontend address is used; the first
difference is in the PARAMS compression stream. The native trace remains
outside the repository, and the test logs structure rather than raw data.

The first headless attempt omitted `EXPORT_XML` and timed out. Adding the
native XML and logical results with DIAG mode `0` still timed out, including
when the handles matched the native O1..O4 values. Setting the response mode
to `1` made live A4H send the next seven-verb callback: `CreateObject`,
`formats`, `Force`, `AssignProperty2`, two `FreeObject`, and `SaveDataToUrl`.
The optional `--try-version-reply` probe reproduces this without native GUI
control or a new wire capture. This proves acceptance of this specific
research reply on A4H; stepping and variable inspection were not yet
demonstrated at this boundary. The seven-verb callback was answered next. The native
trace's outer LZC flag is recorded as an observed difference; the accepted
headless reply used uncompressed DIAG mode `1`. This is an example of why
`open-diag-go` encoder behavior alone is not SAP acceptance evidence.
For the saved seven-verb follow-up, the shared logical callback builder,
starting from the preceding reply's handle state, reproduces the native
20-record PARAMS and all 21 VARS records exactly. Its native `EXPORT_XML`
contains `DATAMANAGER/COPY/GUI/METRICS` and is 215 bytes. This is structural
evidence for the general callback result model. A live headless mode-1 reply
was accepted and advanced A4H to a 1,513-byte `DP_GET_CLIENT_TABLE45A`
request with no OLE verb table.

The shared DataProvider inventory now reports framed scalar names, value
lengths and offsets, plus table widths and row counts without guessing row
content. Revision-checked `diag_read_data_provider_scalar` and
`diag_read_data_provider_row` return bounded hex and printable text for
framed scalar values and simple table rows. The inventory advertises
`read_scalar` or `read_row` only when the corresponding bounded decoder is
available; otherwise it advertises `read_wire_region`. Live A4H returned a three-byte
`INTREP` scalar and a 78-byte `FORMAT` row; the row's SHA-256 matched the
protected native request. A stale revision was rejected. On this request
the inventory exposes `INSUBTYPE`, `INTREP`, `INTYPE`, `INURL`,
`DATAASC` (1024 x 0), `FORMAT` (80 x 1), and `PROPS` (80 x 0). The native
frame-28 request has the same layout. Its frame-29 reply contains four
1024-byte `DATAASC` rows with declared frontend version values `7400`, `1`,
`0`, and `1524627`, and echoes the request's 78-byte `FORMAT` row. The
generated reply matches the native item's length and all framing before the
compressed `DATAASC` body. `TestNativeVersionDataProviderReplyFromStdin`
also confirmed the native outer DIAG frame uses LZC compression. Live A4H
accepted the generated, uncompressed mode-1 DIAG reply but returned a
non-pending classic list. Repeating with identical logical reply items in a
generated outer SAP-LZH frame entered the Classic Debugger. The generated
LZH bytes round-trip through the pinned parser; live A4H acceptance, rather
than that local check, establishes this particular reply path. The compressed
reply is now the default. The optional `--try-data-provider-reply` probe
reproduces debugger entry without a GUI process or capture.

The saved native debugger capture was rechecked at the earlier PAI boundary
without opening SAP GUI. Frame 18 sends `/h` as `VARINFO.04`; frame 20 starts
the report with function-selection `SES 50 08`, no OK-code and no
`UI_EVENT_SOURCE`. The original headless probe used `=STRT`. Native frame 17
advertises Execute as function 8; frame 19 redraws the same 22-byte DYNN
descriptor with only byte 1 changing from 1 to 0 and omits GUI status.
Native SAP GUI retains Execute. The client now retains that status transition
and exposes the revision-bound `function:8` click, whose PAI uses the native
session-function shape. A later audit found the native `/h` PAI also carries
the declared GUI 7.40 metrics XML, a 901 x 1769 virtual window rectangle,
four ST_USER frontend fields, a DYNN changed-field flag, and an unmarked
program atom with a zero-length cursor. The generated PAI now reproduces
those shapes. Native GUI holds one frontend SES suffix through its PAI frames;
the client now generates one per connection instead of echoing the server's
suffix. Supplying the native suffix to the optional stdin audit matches all
15 `/h` and 11 Execute items except the final `ST_USER.0f` byte, which varies
across actions. The native hello's SUPPORTDATA uses values 7 where the pinned
transport library sent 8; the client declares the observed GUI 7.40 profile
and the optional audit confirms its capability fields. The native session
used German and the headless probe uses English. A bounded A4H trial with the
two native `ST_USER.0f` flag values still returned the normal three-line
classic list, so those opaque values are not used at runtime. Fresh live
headless runs accepted the revised hello, `/h`, Execute, and all three
callback replies. The compressed final reply established debugger entry.

In the saved native path, the server sends eight standalone `RFC_TR.06` frames
(7,724 bytes) after the GUI version table reply, then a 1,726-byte
`RFC_TR.00` callback. The uncompressed headless reply returned the report list
at that boundary. The reader previously discarded standalone `.06` frames; it
now retains them on the pending call as a bounded, revision-checked,
read-only `control_prelude` wire region. An optional stdin test pipes native
frames 30–38 through the same reader and verifies the region sizes. This
proves inspectability of the saved native request. The compressed headless
reply reached the debugger dynpro, although its intermediate transfer did
not reproduce the native prelude byte for byte. The current inventory showed
155 controls and read `ABDBG-CURRLINE` as `MODULE exit.`. A general
`diag_click_control` on advertised Single Step function 5 using a normal
`UI_EVENT_SOURCE` PAI redrew the same fields. A bounded session-function
`SES 50 05` trial moved to a new source line and showed 216 controls. The
client now selects this event shape for Classic Debugger GUI status
functions. The general `diag_set_control_text` entered `SY-SUBRC` in
`ABDBG-VNAME1`; the following inventory and `diag_read_control` both gave
displayed value `0` in `ABDBG-V1VALUE`. The `--try-debugger-step` headless
probe asserts a changed current line and matching readback. This demonstrates
one step and one variable read on A4H; breakpoints, arbitrary variables, and
ECC remain unverified.

On 2026-09-26, `--try-debugger-run` continued the same headless A4H session
through the advertised Run (to Cursor) function 8 after one verified step and
the `SY-SUBRC` read. The report `Z_DIAG_MCP_260925R` reached a classic list
with `DIAG_SOURCE_SMOKE_Z_DIAG_MCP_260925R`. Back from that list produced an
`RFC_TR.00` frontend call with zero verbs, two input slots, one result slot,
three 44-byte descriptors, and four 337-byte values. The earlier compact
object responder withheld its profile because it required callback count two;
this path arrived after the debugger entry replies. The responder now checks
the decoded compact object request and Back origin independently of callback
count. A fresh headless run advertised `a4h_classic_list_back_object`, answered
it through `diag_respond_pending_callback`, and returned to SE38 with the
original program field. A unit test covers the later callback count and rejects
an unattributed request. `go test ./...` and the existing classic-list Back
smoke passed. This verifies one debugger continuation to report output and
return on A4H. Other Run destinations, breakpoint effects, and ECC remain
untested. No raw capture or credential was stored in the repository.

The next headless A4H trial stayed on that socket and clicked SE38's
advertised `=SHOP` Display button. It first stopped on a 1,887-byte compact
callback with four 44-byte PARAMS descriptors and five 337-byte VARS records.
The existing decoder reported zero verbs because it only read compressed
`VERBS` streams. This request carried an **inline**, uncompressed two-row
`VERBS` table: `CreateObject` and `GetGuiFeatures`. The same inline form also
explained the earlier value-only `GetColumnWidth` callback and compact
`CreateObject` callbacks. The decoder now validates the inline table header,
53-byte rows, row markers, count, and terminator before exposing operations.

The `CreateObject`/`GetGuiFeatures` reply reused the established handle state,
type-9 object result, type-8 feature result, and GUI 7.40 feature SVARS.
Live A4H accepted it and sent the known 65-verb editor setup request. That
reply advanced to a 22,731-byte no-table callback, one byte shorter than the
fresh editor entry's 22,732-byte form. The no-table profile now requires the
completed editor setup reply, either observed length, inline `VERBS` and
`VARS` markers, and no compressed result tables. Its A4H-accepted reply led
to the known 128-verb editor document callback. The general responder
verified the pending report name, answered that callback, and exposed an
editor control whose revision-bound `diag_read_control` text matched the
pending source. The reproducible `--try-debugger-run` probe asserts this
whole debugger → list → SE38 → Display → editor path. The fresh `RSPARAM`
editor smoke and `go test ./...` also passed. Other navigation orders, GUI
versions, and ECC remain unverified.

The optional `--try-debugger-breakpoint` probe extended that same headless
session after the variable read. The inventory advertised function 16 as
`Set/Delete breakpoint`; clicking it through `diag_click_control` returned a
new revision and status prefix `S:`, while the protected `ABDBG-BREAKP`
field stayed `@5F@`. A general click on the `=BREK` dynpro button opened the
Breakpoints view with 117 controls; a revision-checked `diag_read_control`
returned its `Breakpoints` label. The visible source-line atoms had no
confirmed breakpoint marker or decoded breakpoint row. This validates the
general button transition, not breakpoint creation. The next breakpoint
test needs evidence of selected source location and a changed marker or an
actual stop; it should not treat the status prefix alone as success.
Two more headless trials varied the order and the selected line without
native GUI access. Function 16 immediately after Single Step, before editing
the variable name, still returned `S:` with `ABDBG-BREAKP` unchanged at
`@5F@`. Submitting the currently displayed `ABDBG-FLINE` value `6` through
the general input action before function 16 also left that marker unchanged.
A bounded research PAI then replaced the session-function cursor position
with the visible `ABDBG-CURRLINE` coordinates. A4H responded `S: FOCUS DATA`
and a state with only GUI status and menu controls, no readable debugger
dynpro. That does not establish a focus or breakpoint action. The cursor
override was removed from the general MCP API; a native event shape or a
stronger live effect is needed before exposing it as an action.
That response exposed only GUI status and menus, but the old inventory still
offered clicks for 75 of its 80 status/menu controls. The inventory now requires
an active dynpro descriptor, dynpro atoms, or classic-list body before offering
menu and GUI-status clicks. It keeps the entries readable and reports why
actions are withheld. A synthetic status-only case verifies the gate; the
headless A4H controls smoke still passes ordinary menu/function actions. A
separate headless attempt to reproduce a status-only response with an unknown
SE38 function reached a pending Control Framework callback instead, so that
attempt does not validate the gate on a fresh live status-only frame.

The pinned menu parser returns only the first increasing run of item numbers
for each menu. The general inventory now preserves the remaining observed
`MNUENTRY.02` entries as `menu_tree` controls, with byte offsets into the
revision-bound menu wire region. An A4H SE09 headless inventory showed that
entry bytes 2–5 repeat at bytes 8–11. For System > Services > Table
Maintenance > View Cluster Maintenance, that path is `06 04 04 02`; the
immediate parent is `06 04 04 00`. This lets the inventory expose `menu_path`
and `parent_id` only when the duplicate bytes agree and the parent has a
submenu flag. The live SE09 controls smoke inventoried 50 nested entries,
resolved all 50 parents, read an exact entry span, and offered click on 30
enabled leaves. Parents, entries without the enabled flag, ambiguous paths,
pending callbacks, and non-dynpro results remain read-only.

The saved native captures contain top-level menu events only, including
`SES 41 01 09 00 00` for Program > Activate. A research-only headless trial
then sent the current observed path bytes in that same SES position field.
`41 06 04 01 00` reached a program-selection dynpro with
`RS38M-PROGRAMM`; `41 06 04 04 02` reached View Cluster Maintenance with
`VCLDIR-VCLNAME`. The general `diag_click_control` now uses that event for
advertised nested leaves. `scripts/diag-headless-nested-menu-smoke.py`
reproduces both transitions, reads their destination fields, and rejects a
stale revision. The existing controls smoke still verifies top-level menu
actions and 137 readable ALV rows. This demonstrates these menu path shapes
on local A4H; other branches, GUI releases, and ECC are unverified. Function
codes seen only in the menu tree do not get direct session-function clicks;
SE09 had no such code, so that gate still has synthetic coverage only.

The same debugger Breakpoints view supplied an A4H validation case for
general dynpro row discovery. Its lower source pane carries three consecutive
decoded rows, each with cells at columns 1, 4, and 7. The new read-only
`positioned_rows` inventory control reports a three-by-three geometry;
`diag_read_dynpro_rows` returned all three rows with individual atom IDs.
The first source cell matched a separate `diag_read_control`, and a stale
revision was rejected. A synthetic row-page test verified that invisible
cell text remains redacted. The grouping uses only repeated positions in one
wire group, labels its interpretation as inferred, and offers no row action.
The headless controls smoke still passed after this addition. Other dynpro
tables and ECC row layouts remain unvalidated.

The pinned `open-diag-go` `EncodeMessage` rejects `compress=true` even though
the native debugger version-table reply used outer LZC and the generated
outer LZH reply is required for this A4H path. A focused upstream patch in
the separate `C:\temp\open-diag-go-lzh-20260926` clone adds restricted-window
SAP-LZH encoding to that API (`Compress=2`) and synthetic round-trip tests.
`go test ./pkg/diag` passes. The upstream full suite still fails on existing
missing `alv.CompressLevel` and `alv.CompressExact` symbols. A temporary MCP
build linked to this patched library reached the live A4H Classic Debugger,
stepped to a new source line, and read `SY-SUBRC = 0` through general controls.
The patch is [open-diag-go PR #2](https://github.com/oisee/open-diag-go/pull/2)
at commit `3876689`; the published diff contains only Go source, tests, and
module metadata. The main server remains pinned to the accepted local encoder
until an upstream version is available.

The same three accepted callbacks can now be answered through one MCP tool,
`diag_respond_pending_callback`. `diag_list_controls` advertises `respond`
and an exact reply profile on each supported pending call. The tool checks
the inventory revision under the session lock, dispatches to the validated
profile, and returns the next control inventory. The
`--try-discovered-replies` headless probe advanced all three callbacks on
A4H; it also verified that a stale revision and a non-pending call are
rejected. Other RFC_TR calls stay read-only with their observed bytes and
limitation exposed.

The 2026-09-26 headless interactive-list smoke ran active report
`Z_DIAG_MCP_250925L` through the same general callback action. Its primary
list advertised Choose; clicking `DIAG_MCP_SELECT_ME` opened the secondary
`DIAG_MCP_SELECTED` list. Back restored the primary list. The final Back
advertised `a4h_classic_list_back_object`; the general responder sent the
previously A4H-accepted compact object reply and reached SE38 with the report
name intact. The smoke discovered `a4h_frontend_initial`,
`a4h_frontend_property`, and `a4h_classic_list_back_object` without research
answer tools or native GUI access. Other list status functions and ECC remain
unverified.
The non-interactive `Z_DIAG_MCP_250925I` smoke also reached SE38 through this
profile after reading its four-line list.

The same inventory-driven responder now covers the six previously accepted
RSPARAM ALV callback shapes. A fresh live A4H run of
`scripts/diag-headless-controls-smoke.py` on 2026-09-26 discovered and answered,
in order, `a4h_grid_setup` (50 verbs), `a4h_grid_data` (205 verbs),
`a4h_grid_client_table` (320-byte DataProvider stream), `a4h_grid_followup`
(17 verbs), `a4h_grid_registry` (five verbs), and `a4h_grid_properties`
(five verbs). Each reply used the inventory revision, and the run ended with
the rendered five-column grid and 137 readable rows. The script prints its
`discovered_callback_profiles` sequence and `headless_checks_passed: true`;
it saves no DIAG capture. Profile preflight verifies the request shape and
that the response builders can account for every logical result slot before
advertising `respond`. Unknown shapes still expose bounded wire data without
claiming an action. This proves replay of the A4H ALV callback chain through
the general MCP action, not grid cell input or compatibility with another SAP
release.

On 2026-09-26, the SE09 Display Selection path revealed a callback routing
error. Its compact object request has the same decoded logical result shape
as SE38 Create, but sending the SE38 full-table reply is not the accepted SE09
exchange. The saved SE09 headless/native evidence established the compact
inline-PARAMS reply with its counted compressed closing byte. The general
inventory now selects `a4h_transport_display_object` only after the advertised
Request/Task > Display Selection menu action; SE38 program-field input keeps
`a4h_frontend_create_object`. The general responder sent the compact reply on
a fresh live A4H session, collected `.04` and `.06` items, and stopped at the
empty completion frame. The inventory then reported `bulk_only: true`, a
bounded bulk wire region, and no stale screen actions. The headless controls
smoke printed `headless_checks_passed: true` and both distinct callback
profiles. No native GUI was opened for this run. The transfer still provides
only text fragments and unphased structural groups, not a validated list
widget or row activation event.

The live SE09 and SE38 compact requests each measured 1,959 bytes with two
input slots, one result slot, and four value records, so these visible summary
counts cannot safely select the reply framing. The repeated groups are now
represented as a `repeated_text_groups` control with only `read` and
`read_rows`. The live smoke read its metadata and one group through the
inventory ID; it still reports the unknown phase and no selection action.

An in-memory audit of the two protected, accepted SE09 display transfers on
2026-09-26 isolated each `.04`/`.06` pair: 29,702 and 4,462 bytes, with 287
printable text tokens. The structural detector found 57 four-field groups at
a 369-byte stride, starting at bulk offset 12,946. Relative field offsets
were 0, 33, 140, and 183. Every first field was a single digit; every second
was a ten-byte transport-ID shape; every third was a nine-byte identifier;
the fourth contained variable text. The existing heuristic found 58 request
IDs, one at offset 12,039 outside that repeated run. Therefore the repeated
groups do not prove complete semantic rows or their activation event. A fresh
headless A4H run found 50 groups with the same field offsets and token-shape
pattern. The inventory now exposes these observed counts in `field_profiles`
while keeping `phase_known: false` and only read actions. Reproduce the
protected audit without writing plaintext:

```powershell
cd servers/mcp-sap-diag
go test -c -o C:\temp\diag-se09-audit.test.exe .
cd ../..
python scripts/diag-accepted-se09-geometry-check.py C:\temp\diag-se09-audit.test.exe C:\temp\diag-se09-inline-probe2-sensitive.jsonl.dpapi
```

The same inventory-driven responder now handles the common 152-verb initial
frontend callback and its value-only follow-up. The 2026-09-26 SE09/SE38
control smoke used those profiles in five fresh sessions and also answered
the compact SE38 Create object callback this way. A separate read-only
`diag-headless-editor-controls-smoke.py` run opened RSPARAM in SE38 Display
and answered six advertised profiles in order: `a4h_frontend_initial`,
`a4h_frontend_property`, `a4h_editor_features`, `a4h_editor_setup`,
`a4h_editor_no_table`, and `a4h_editor_document`. The last request carried
128 editor verbs and source bytes; after its reply, A4H displayed the source
editor. The current dynpro exposed `RS38M-PROGRAMM` without a value at that
point, so the document profile requires a `program` argument. The reply path
decodes source from the current pending request and rejects a mismatched name
before sending a frame. A wrong-name trial preserved the pending revision;
the correct RSPARAM reply advanced successfully. The test prints source
length and SHA-256 only. At this stage editor text mutation was still limited
to the direct source writer; the general action was added in the next trial.
The same six-profile sequence also reached SE38 Change for existing local
report `Z_DIAG_MCP_250925I` without changing its source. A probe for
`Z_DIAG_MCP_260925S` returned an ordinary SE38 error instead of an editor
callback, so that name is not used as proof of Change compatibility.
After the accepted document reply, `diag_list_controls` now reports a
revision-bound Control Framework `editor` with a text preview and `read`.
`diag_read_control` returned the full source; the live smoke compared it
byte for byte with the source decoded from the preceding pending callback
for both RSPARAM Display and the local report's Change screen. The editor
control was initially read-only. Generic GUI status and menu clicks
on retained Control Framework editor and grid screens are withheld because
their frontend event path has not been validated through the general action.
The Change screen still lists its Save function for reading, without a click
action; Display showed no Save function.

A live headless `diag-headless-editor-replace-smoke.py` run then created local
report `Z_DIAG_MCP_260926G` and opened its Change editor through the six
discovered callback profiles. Its editor control advertised `read` and
`replace_text`; the Display editor remained read-only. The new
`diag_replace_editor_text` action checked the editor ID and screen revision,
the caller's expected source SHA-256, and the replacement report declaration.
It sent the previously accepted A4H editor Save event and three Save callback
replies on the current session, then closed that session before a fresh DIAG
source readback. A separate source-read tool call returned the exact desired
source, and direct activation verified Active status with the same source
hash. Stale revision and wrong hash trials were rejected without changing
the screen. The smoke writes no capture and prints hashes and status only;
`--resume` verifies and activates an already saved target after a partial
run. A second fresh run on `Z_DIAG_MCP_260926H` passed the same checks,
including matching the specific stale-revision and wrong-hash rejection
errors. This demonstrates source replacement through an advertised general
editor control on the local A4H Change path. It does not establish a generic
Save function click, transportable-object dialogs, other editor types, or ECC
compatibility.

An external trace named `grid-select` contained 22 frames, including
logon-related callbacks and a final GUI event, but no validated ALV row
selection or debugger continuation. Its filename is not evidence that SAP
accepted a grid action. A 2026-09-26 in-memory reinspection found that the
last client frame was a 149-byte function event (`SES 50 0f`) followed by an
empty server frame, without a demonstrated row or cell transition. Further
native GUI access requires coordination with
the user; existing protected captures and headless trials are the current
baseline.

The SE09 Workbench radio's compact frontend call now advertises
`a4h_transport_create_object` after a general `diag_click_control`; the live
controls smoke answered it through `diag_respond_pending_callback`. A separate
2026-09-26 headless transport smoke clicked the SE09 Create menu, selected the
Workbench radio, entered and read back a unique description through general
controls, then sent `=SAVE` once with the current screen revision. The details
dialog did not advertise Save as a clickable control, so that last command
remains an explicit OK-code. A fresh SE09 list independently found request
`A4HK900152`, description `DIAG general controls 20260926060435 19400`, and
owner `DEVELOPER`. A separate generic Display Selection bulk inventory exposed
the same ID and description. The Save response arrived, and the list parser
reported no partial rows. This proves A4H request-header creation, not a
general transport table click, task creation, object assignment, or release.

The saved SE09 details response and a fresh 2026-09-26 headless run showed
that the active modal GUI status exposed Help, Cancel, and New GUI Window but
no Save function or button. The client now inventories each nonempty
`MNUENTRY.01`–`.04` item as a bounded, revision-bound wire region so an
uninterpreted toolbar or menu can be inspected without assigning it an
action. The live controls smoke read one modal status region and confirmed
Save remained unadvertised. After SE09 Display Selection ended in a
bulk-only frame, the old GUI-status regions disappeared from the inventory
and their direct reads were rejected as stale. The general-control transport
smoke therefore retains an explicit revision-bound `=SAVE` command at that
step; a discovered Save control needs additional wire evidence.

The 2026-09-26 public-interface error check used a fresh headless A4H
session and `scripts/diag-headless-public-smoke.py`. In SE38, `sap_set_value`
staged `RSPARAMS`; `sap_click` on Display returned the same screen and SAP
status `E: RSPARAMS`. `VARINFO.03` carried type `E`, class `DS`, number `017`,
and observed variable `RSPARAMS`. The earlier public result passed only that
variable to the model. With the user's permission, a native SAP GUI connection
was traced through a local NI relay while SE38 Display and Help were operated
using OS mouse clicks and key sends. Its error frame contained the complete
English line `E: Program RSPARAMS does not exist` as APPL item ID `06`, SID
`0b`, alongside `VARINFO.03`. The parser labels that item
`ST_R3INFO.CLIENT`; its observed bytes were the rendered status line. The
public projection now uses this line only when its type agrees with the
structured status, preserves the raw variable and class/number, and reports
`sap_error`. It does not open another SAP session to query SE91. An English
logon was used; the public interface now defaults to EN unless configured
otherwise.

The Help action after this error raised a compact `RFC_TR.00` frontend object
request in the headless session. The decoded `CreateObject` request matched an
already supported full-table reply layout, but the previous profile was gated
to a report-name action. The new `a4h_status_help_object` profile requires
the observed request plus the initiating Help function, and A4H accepted its
generated reply. The same headless session returned to ready SE38, displayed
corrected report `RSPARAM` in the editor, and passed `sap_reset`. The native
Help trace also showed frontend `.00`/`.01` pairs and `.06` transfers, but
those do not establish general Performance Assistant support. Reproduce the
supported headless sequence with `scripts/diag-headless-public-smoke.py`.

The 2026-09-26 `sap-magic` report-creation failure in a separate Codex task
stopped at SE38 Program Attributes. `TRDIR-SUBC` appeared as a combobox, but
the public `sap_select` accepted only radios and checkboxes; `sap_set_value`
and `sap_click` also rejected the combobox. Submitting the title with Enter
before choosing a program type produced a stacked `Enter a value` dialog,
which made the underlying Type control inactive. The lower-level
`diag_select_control_key` had already been validated against A4H. The public
`sap_select` now exposes that action for a one-byte key and can send staged
title text with the dropdown event. A fresh A4H headless run selected key `1`
for Executable program, retained the title, and returned the selected key.
This test stopped before Save. The modal public tree did not advertise Save,
although the expert creation flow already knew its DIAG event. A 2026-09-27
headless inventory found an enabled Save entry with code `0` in both
`MNUENTRY.03` and `.04`. `open-diag-go`'s `FunctionLabels` excludes code zero,
and the server's own function inventory excluded it too. The saved native
Program Attributes trace confirmed the Save PAI uses `SES 50 00`. Selecting
Type produces a modal redraw with no MNUENTRY items and changes only byte 10
of the 22-byte top dynpro descriptor, so the previous retention rule also
dropped Save. The local projection now requires matching enabled toolbar and
function-key captions before exposing slot zero, and retains the GUI status
across that observed descriptor change. The public `sap_click` on Save reached
Object Directory Entry on A4H. Its `Local Object` function 7 is also exposed
and routed to the already validated native package-field cursor PAI. Public
controls created `Z_DIAG_MCP_PUBLIC_260927`, with a 290-character generated
source confirmed by fresh DIAG readback. The regular public smoke checks Save
and Local Object visibility without creating an object. Public editor source
replacement and activation remain unimplemented even though expert direct
tools cover the validated local A4H path.

For required SNC connections, the current client has no negotiation or
payload protection layer. SAP documents the server parameters
[`snc/enable`](https://help.sap.com/docs/ABAP_PLATFORM_NEW/e73bba71770e4c0ca5fb2a3c17e8e229/59e74eec7c394322869c752947412bb2.html)
and [`snc/only_encrypted_gui`](https://help.sap.com/docs/SAP_NETWEAVER_AS_ABAP_752/e73bba71770e4c0ca5fb2a3c17e8e229/dcfc76d5dd204cd29969cd52ceac4d7d.html).
An ECC compatibility system is not yet available, so the A4H result should
not be treated as proof of release compatibility.

1. Build a reusable Control Framework call model and responder from decoded verbs, parameter descriptors, value records, and frontend object state. The generic dynpro inventory is live verified, but pending callbacks still require observed A4H reply profiles. Decode list, tree, ALV grid, and editor contents into semantic controls with supported read and action capabilities.
2. Replace the SE09 text-triple heuristic with a semantic list decoder and validate other selections, then verify object assignment, task and request release, and deletion through general control actions. The length-prefixed text scanner now reconstructs strings across bulk item boundaries, and a read-only structural detector reports repeated four-field groups at a 369-byte stride on SE09. Group phase, column metadata, and selection actions remain unknown. Capture debugger workflows separately. Activation currently covers local reports; transportable objects may have a different confirmation path.
3. Repeat source and activation workflows against an older ECC release before claiming backwards compatibility. Test SNC landscapes separately; current local evidence is plain DIAG only.

Raw DIAG captures can contain credentials and source. Keep them outside the repository and expose only redacted, structured results from MCP tools.
