# A4H SAP GUI DIAG wire capture (2026-09-25)

This records protocol shapes from an authorized local A4H trial session. A
transparent TCP relay forwarded a native SAP GUI 7.40 connection from
`127.0.0.1:3210` to the dispatcher at `127.0.0.1:3200`. The GUI logged in,
opened SE38, and displayed standard report `RSPARAM`. No source was changed.
The path used neither the `mcp-sap-gui` scripting server nor RFC/ADT endpoints.

The metadata log is `C:\temp\diag-gui-logon-metadata.jsonl`. The payload
capture, which includes the password and session state, was removed after a
Windows DPAPI protected copy was verified at
`C:\temp\diag-gui-logon-sensitive.jsonl.dpapi`. That encrypted file is bound to
this Windows user. No payload capture is in the repository.
Temporary plaintext frame extracts used for the experiments were deleted after
the source-read comparison and test run.

## Current A4H read result

After the staged capture-replay experiments documented below, the MCP client
generated every observed frontend answer in the same workflow. A live run of
`diag_read_report_source_direct` logged in, opened SE38, displayed `RSPARAM`,
answered six `RFC_TR.00` calls with generated `RFC_TR.01` frames, and returned
the 195-character source. All capture-template environment paths were set to
nonexistent files. The first, fourth, and sixth `EXPORT_XML` values are also
generated; the sixth value includes the line count decoded from the live
source. The responder tracks handle allocation and release, frontend scalar
properties, feature strings, theme colors, and compressed result tables.
Native-answer comparisons cover the original A4H GUI 7.40 `RSPARAM`
sequence, while live acceptance now covers both report reads. The dated
experiments below explain how each
wire component was found; their intermediate statements about requiring
captured answers do not describe the current implementation. A later section
documents verified source writes and local-report activation; transports,
debugging, ECC and SNC remain open.

A subsequent Display probe of standard report `RSPFPAR` found a larger source
layout. Its `RFC_QUEUE` table inflated to nine 1,853-byte editor records.
Removing the 68-byte header from each record reassembled a nested SAP-LZH
stream that inflated to 79,440 bytes of UTF-16LE source. The one-call MCP
reader returned 39,701 characters and completed all six generated replies
without a capture template. The source starts with comments, so report-name
validation cannot assume a `REPORT <name>` declaration.

A Change probe of standard report `RSPARAM` showed that the first five
frontend calls retain their Display shapes, while the sixth has 129 verbs,
252 descriptor records, and 369 value records. Its line-protection verbs
did not require new result types; the generated reply completed and the
editor showed the active report. No source was saved. A `UI_EVENT_SOURCE`
function-3 Back event was accepted and produced a further value-only frontend
call. Save from an unchanged editor produced the same request: one inline
input-only `PARAMS` row and two `VARS` records (`O11` and zero). A generated
reply for that shape was accepted by live A4H after either function, but the
editor was redrawn. This does not demonstrate source transmission or saving.

## Observed exchange

| Step | Frame shape | Observation |
| --- | --- | --- |
| Connect | GUI hello: 317 NI payload bytes, 200-byte DP header, 7 DIAG items | The synthesized hello used by `mcp-sap-diag` has the same framing. |
| Logon | GUI PAI: 485 compressed NI payload bytes, 23 DIAG items | Echoes `ST_USER.26`, `SES`, `ST_R3INFO.SYSNAME`, `DYNN.01`, layout and container; includes frontend `ST_USER` state, changed field atoms, cursor and metrics XML. |
| Post-logon setup | Several `info=02` responses, then `RFC_TR.00`; GUI replies `RFC_TR.01` | The Control Framework exchange is required before SAP Easy Access is rendered. |
| SE38 | GUI PAI contains `VARINFO.04` with the `/nse38` OK-code | SAP opened **ABAP Editor: Initial Screen**. |
| Report display | GUI entered `RSPARAM` and selected Display | SAP opened **ABAP Editor: Display Report RSPARAM**; source was visible in the native editor. |
| Editor data | Repeated server `RFC_TR.04` bulk frames, often 29,715 item bytes, acknowledged by 34-byte GUI poll frames; then `RFC_TR.00` / `RFC_TR.01` calls | The large transfer contains editor lexer data. A later `RFC_TR.00` carries the report source as a nested UTF-16LE stream. |

Concatenating the editor's `RFC_TR.04` fragments with the final `RFC_TR.00`
fragment reconstructed an outer SAP-LZH stream. It decompressed to 305,745
bytes: exactly 165 fixed records of 1,853 bytes. Each record has a 68-byte
frontend header. The nested compressed stream starts near the end of the first
record and continues after each subsequent record's header. Removing those
headers and the RFC row markers makes the nested LZH stream decompress to
1,389,100 bytes. Its contents are syntax lexer definitions, not source. The
earlier failure near compressed offset 93 was caused by leaving a record header
inside the stream.

A later editor setup `RFC_TR.00` has four LZH streams. A nested stream inside
its descriptor data decompresses to 480 bytes of UTF-16LE `RSPARAM` source,
including padding. Trimming the padding and normalizing line breaks yields 195
characters. The initial live MCP `diag_read_report_source` result matched the
native capture's decoded text exactly. At this stage, the session still
relied on captured Control Framework answers.

The logon PAI's ordered item shapes were:

```text
ST_USER.26(4), SES(16), ST_USER.SUPPORTDATA(8), ST_USER.24(8),
ST_USER.17(2), ST_USER.16(2), ST_R3INFO.SYSNAME(16),
ST_USER.1f(33), ST_USER.20(15), ST_USER.21(9), ST_USER.25(2),
ST_USER.09(3), ST_USER.1d(1), ST_USER.0f(4), ST_USER.19(2),
DYNN.01(22), VARINFO.08(16), VARINFO.06(33), CONTAINER.01(9),
DYNT_ATOM(83), DYNT.0b(10), XML(266), EOM(0)
```

This list contains item names and lengths only. The changed atoms were three
input fields at the user, password, and language positions; no value is
recorded here. The `ST_USER.26`, `ST_R3INFO.SYSNAME`, layout, and container
values matched preceding server or hello items. A smaller generated PAI also
passed A4H authentication, so these additional frontend values were not
required for this trial; compatibility across GUI and SAP releases remains
unverified.

## Independent headless check

`open-diag-go`'s experimental terminal client consumed a temporary copy of the
GUI capture as a PAI/control-answer template. It sent an uncompressed 23-item
logon PAI, received the post-logon `RFC_TR.00`, replayed a captured
`RFC_TR.01`, then sent `/nse38` and answered another control call. The server
returned a new dynpro frame. This establishes that headless DIAG navigation is
possible with the complete frontend exchange. It does **not** establish a
capture-free or cross-release implementation; the upstream client itself
marks control-answer replay as fragile when OLE handles or call order change.

The local MCP server sends a smaller generated PAI. With the trial's published
credentials, it reached the post-logon `RFC_TR.00`. Five captured GUI control
answers, replayed as a research probe, carried the same session through SAP
Easy Access, `/nSE38`, and `=SHOP` with the `RS38M-PROGRAMM` field set to
`RSPARAM`. The generated `RFC_TR.04` polls let it collect 290,276 bytes of
lexer transfer data. At the next editor setup call, the MCP source decoder
returned the exact `RSPARAM` text from the native capture. This run exposed
the need for a generated, session-specific `RFC_TR.01` responder. At that
stage, source editing and activation, transports, debugging, ECC
compatibility, and SNC were unverified.

A later live run used four captured answers, generated the fifth no-table
`RFC_TR.01` from the headless connection's own IPv4 address, then received a
sixth `RFC_TR.00` carrying the 195-character `RSPARAM` source. Replaying the
native sixth answer advanced the MCP session to a non-pending screen with
three decoded fields. The generated fifth answer had no captured payload or
frame template and A4H accepted it; the other replies in that run used research replay.

## Control Framework reply structure and compression probe

Five native `RFC_TR.00` / `.01` pairs were compared by decompressing each
inner SAP-LZH stream. The first request had four streams: a 285-record result
descriptor (44 bytes per record), a larger input descriptor, a 257-record value
pool (337 bytes per record), and 152 verbs (53 bytes per record). Its reply had
the result descriptor and value pool. The result descriptor contained 217 input
slots, 45 output slots, and 23 other slots; the reply blanked all input and
other slots and retained all 45 output slots with frontend result types. The
value pool kept its size, cleared 195 input records, filled 20 distinct result
records, and left 42 records unchanged. Other observed calls had the same
request-to-reply reduction pattern, apart from a small value-only call.

To test the compression requirement separately, the first captured answer's
value pool was decompressed and recompressed without changing its logical
contents. Replacing the native compressed stream with `open-diag-go`'s Go
DEFLATE writer yielded a valid locally decoded stream, but A4H did not finish
the control call within 15 seconds. Replacing it with the GPL
[`sapcomp`](https://git.sr.ht/~xje4/sapcomp) SAP-LZH writer, while preserving the
native reply envelope and row layout, let A4H finish the call. The native
answer without any recompression also finished normally. This is a codec
compatibility result for one call, not a generated Control Framework answer.
The GPL reference implementation was run outside the repository and is not
part of the MCP server.

A smaller 1,011-byte value-only call offered an additional codec check. Go's
standard compressor output decoded locally but A4H timed out. Marking its
single data block as final made that particular call succeed; a different Go
encoder that also marked its data block final still timed out. The GPL
reference codec succeeded on that call too. This rules out treating a valid
DEFLATE roundtrip, or merely setting the final-block bit, as sufficient proof
of SAP compatibility. The MCP `diag_inspect_control_research` tool now reports
the pending call's stream roles and record counts without returning raw values;
its live A4H output matched the native first-call 4-stream / 152-verb shape.

In a full source-read repeat, Go-compressed copies of the first three native
answer value pools were accepted. The fourth Go-compressed copy timed out at
A4H. All seven Go compression levels that fit that native row layout, plus
three fitting zlib variants, timed out on the same fourth call. A `sapcomp`
compressed copy of that fourth pool completed the flow and the MCP server
again read 195 characters of `RSPARAM`. Every candidate decoded locally to
the same value bytes. This is evidence of SAP encoder compatibility details
beyond RFC 1951 validity. A later strict-decoder probe identified two rejected
features, described below.

With the reply table encoder able to resize rows, the 55,268-byte fourth
`VARS` pool was recompressed again without changing its logical content. A
55,287-byte stored-DEFLATE Go stream made A4H close the connection. A
547-byte Go level-6 stream still timed out even with 16 additional zero bytes
counted in its table length. The external `sapcomp` reference made a 558-byte
stream: declaring that length plus the previously observed five zero trailer
bytes timed out, as did one extra counted zero; **two extra counted zero bytes
were accepted**. The accepted and rejected reference-codec frames had the
same row count and content, differing only in the declared length field and
how many trailing zero bytes it counted. This shows that valid local
decompression is not enough and that the effective padding is encoder
dependent. Extra padding did not make the Go level-6 stream acceptable.

The independent `sapcomp` decoder gave a specific reason for each rejected Go
stream from the fourth value pool. Standard Go level 6 used a back-reference at
distance 23,259, while that reference decoder accepts at most 16,122. Go's
Huffman-only mode stayed within that window but emitted a code-length tree the
reference decoder rejected as incomplete. The permissive local `sapcompress`
decoder had accepted both streams, explaining why its roundtrip check did not
predict live behavior. A new Go encoder using
[`klauspost/compress/flate.NewWriterWindow`](https://pkg.go.dev/github.com/klauspost/compress/flate#NewWriterWindow)
with a 16,122-byte window produced a 716-byte compressed copy of the same
55,268-byte pool. The strict reference decoder accepted it. Reframing the
fourth reply around that copy, with two additional counted zero bytes, also
completed the live A4H call. The MCP flow then read the same 195-character
`RSPARAM` source and reached a non-pending screen after the remaining observed
replies. The new `compressControlLZH` function is in the Go prototype. The
first reply then used generated handle and scalar results; at that stage,
`EXPORT_XML` and later result-bearing answers still required generation.

The same restricted-window writer produced nine compressed `PARAMS`/`VARS`
streams from five native answer frames, and `sapcomp` decoded all nine to the
expected plain lengths. This checks the codec across the observed table sizes.
The fourth `VARS` replacement and the first-call table replacements described
below have been tested against the live SAP process.

A first-call reconstruction used the live `RFC_TR.00` table headers and
ST_USER counter, generated the frontend identity and complete `RFC_TR.01`
envelope, derived the `PARAMS` result descriptor and `VARS` record skeleton
from that live request, and recompressed both tables with the Go writer. The
20 filled result records and `EXPORT_XML` bytes initially came from the native
answer as a research oracle. A4H timed out when either Go table used only the
standard five-byte trailer. Adding **two counted zero bytes** to each Go
table made `PARAMS` alone, `VARS` alone, and both together pass live A4H. The
full MCP flow read the same 195-character `RSPARAM` source and reached a
non-pending screen after the later observed answers. Rebuilding the envelope
with native compressed tables also passed, isolating the first timeout to
table encoding/padding. This validates the generated first-call wire
envelope. A subsequent run generated all 20 result records from the live
request: 17 handle slots followed the observed allocation/free sequence and
three scalar slots used an explicit A4H GUI 7.40 frontend profile. Every
generated record matched the native answer byte for byte, and A4H accepted
the rebuilt frame in the full source-read flow. This intermediate run used
captured `EXPORT_XML`; the current run generates it.

An experiment that cleared a supposed `CONTROL_CONTAINER` bit in the hello
did not avoid the post-logon Control Framework call. Inspection of the pinned
`open-diag-go` hello builder showed that the modified 32-byte ST_USER.0b item
is an RFC parent identifier, while ST_USER.SUPPORTDATA is a separate 8-byte
item. The misleading profile switch was removed from the MCP client; its
result cannot be used as evidence about capability negotiation.

A separate isolated probe changed the actual 8-byte ST_USER.SUPPORTDATA item
to all zeroes. A4H still accepted logon and sent a four-table, 152-verb
`RFC_TR.00` request. This closes the simple capability-negotiation shortcut
for this A4H flow; it does not rule out transaction-specific classic screens
or other frontend capability combinations.

The first, third, and fourth native requests held 152, 3, and 65 fixed-width
verb records respectively. Every observed verb record had a printable name,
an object ID, and a final `C`, `S`, or `G` flag. The MCP decoder now recognizes
that record shape even when a call has no `CreateObject` verb. A live first-call
inspection still reports four streams, 152 verbs, and the expected result
descriptor and value pool. The first reply envelope was generated before the
later result-bearing reply envelopes were completed:
the first request had four compressed streams and its answer two; another
small value-only call had one in each direction. Each observed request/answer
pair shared a 20-byte RFC_TR prefix, but the remaining parameter framing
varied with the call.

For the observed compressed tables, the name (`PARAMS`, `VARS`, `VERBS`, or
`RFC_QUEUE`) ends exactly 28 bytes before the SAP-LZH header. The last four
bytes of that table header are a big-endian counted stream span plus five zero
trailer bytes. The counted span can itself contain encoder-specific zero
slack, so it is not necessarily the shortest compressed stream. This
five-byte trailer explains a live `RFC_QUEUE` whose declared length exceeded
the dechunked stream by five bytes; all 25 captured streams decoded correctly
when trimmed at declared length minus five. In every
observed `PARAMS` and `VARS` reply, only byte 22 of this header changed from
request flag `0xd7` to frontend reply flag `0x82`, plus the four-byte length.
The first RFC row holds the eight-byte SAP header and 234 further bytes;
additional rows hold 250 bytes after a six-byte marker, followed by a six-byte
terminator. Zero padding fills the last row. Reconstructing each native
compressed table from its request header and answer stream produced byte-for-
byte identical `PARAMS` and `VARS` table segments in four request/answer
pairs, and the row framing alone matched all 25 observed table streams across
five pairs. The MCP prototype now has a table parser and serializer for this
observed A4H shape.

All six captured `RFC_TR.01` answers ended with a 57-byte
`XML_DATA_STREAM` footer. Apart from one marker byte on the no-table call,
the only changing bytes were a four-byte little-endian float; their values
were consistent with frontend elapsed times. Replacing that field with zero
in the first five answers still completed the live SE38 flow and read the same
195-character `RSPARAM` source. The prototype now generates this footer, and
opt-in tests compare its table and footer encoders against the encrypted
capture's locally extracted frames. At this stage it still lacked the
frontend-result generator and `RFC_TR.01` parameter envelopes for later calls
with result tables. The no-table fifth answer was then
generated in full: a GUI 7.40 identity lead-in with the current connection's
IPv4 address twice, a zero-filled `EXCEPT_DESCRIPT`, empty `PARAMS` and `VARS`
declarations, and the zero-elapsed-time footer. Its complete generated DIAG
frame matched the native fifth frame after normalizing elapsed time, and A4H
accepted it in a live session.

Three result-bearing native answers start with `EXPORT_XML`. Its scalar value
is framed by a two-byte big-endian length that counts the XML bytes plus one
NUL terminator. The subsequent marker introduces `EXCEPT_DESCRIPT`. Given
the captured XML and compressed result streams as inputs, the initial encoder
assembled the complete `RFC_TR.01` value for the first, fourth, and sixth
answers byte for byte, after zeroing the elapsed-time field. That isolated
envelope serialization; the current responder computes these frontend outputs.

The `PARAMS` reply descriptor is now generated from the live request without
copying a captured answer: each 44-byte record outside the `_RESULT` family
becomes spaces; a result record stays in place with only its three-byte type
field replaced. `_RESULT_QUEUEONLY` is also a result record. Each result's
group number selects one of the request's 53-byte verb records. In the four
native pairs with a `PARAMS` table, the observed verb-to-type mapping
reconstructed every native reply descriptor byte for byte: object and queue
results used type 9, several setter returns type 2, container and font-size
results type 3, GUI feature and font-name strings type 8, and color values
type 19. The prototype rejects an unknown verb instead of guessing its type.
This establishes descriptor framing for the observed verbs; it does not
execute those frontend operations or fill their returned values.

The `VARS` pools kept their 337-byte record counts in all five observed pairs.
Every non-result record preserved by the GUI carried an existing `O` handle
(with an optional trailing `-`); all other non-result records became spaces.
Every `_RESULT` record was replaced with a frontend result. One string result
changed its marker to `_SRESULT`. A skeleton serializer using those rules
matched all five native pools when given the actual result records. The
type-9 handle result records had a uniform `000000000O<n>` value and can now
be generated when the frontend object manager supplies `n`. The large first
call also has an `RFC_QUEUE` stream of 18 fixed 1,853-byte records. Executing
the queue, computing scalar/string results, and allocating or reusing handle
IDs were open at that stage; the current responder generates the observed
results and uses native records only as a test oracle.

## Report creation and local package selection

A later native GUI 7.40 capture covered SE38 report creation. Entering the
report name triggered a compact Control Framework object call. The actual
Create action used `VARINFO.04` value `=NEW`, which opened Program Attributes.
Selecting Executable program sent an `0x79` DYNT atom at the `TRDIR-SUBC`
dropdown position with key `1`, together with `=DROPDOWN_ENTER_SC` and a
16-byte `UI_EVENT_SOURCE` event. Saving the attributes opened Object Directory
Entry. The native Local Object action sent a PAI with `SES` starting `50 07`
and a `DYNT_FOCUS_1` cursor at the package field `KO007-L_DEVCLASS`; it sent
no changed-field DYNT atom or OK-code.

The direct client reproduced these packet shapes. A4H created a local report
in `$TMP`, and a second direct DIAG session read its SAP-generated source.
The one-call MCP creation tool was verified with `Z_DIAG_MCP_250925D` and a
278-character source readback. That capture ended before native editor Save,
so it contained no source-write packet.

A later native Change session entered `WRITE sy-datum.` in the disposable
report and attempted Save while the editor was still finishing its initial
Control Framework exchanges. Its last two `RFC_TR.01` packets were editor
setup replies; neither carried `ABAP_SOURCE`, and a fresh direct DIAG readback
did not contain the edited line. That trace is not evidence of a source-write
flow. The next capture had to wait for the final editor redraw before Save.

## Changed-editor Save and source transfer

The next coordinated native GUI session waited for the final SE38 Change
redraw, entered `WRITE sy-datum.` in disposable report
`Z_DIAG_MCP_250925D`, and clicked Save. The metadata relay recorded 39 new
frames; the editor status displayed that the program was saved. A separate
direct DIAG read returned the changed source.

The native Save PAI had `SES` bytes `50 0b`, no OK-code, and an empty changed
DYNT atom. SAP then issued two `SAPLOLEA` / `OLE_FLUSH_CALL` requests. The
first had four 44-byte `PARAMS` records and five 337-byte `VARS` records;
the GUI returned a newly allocated `O13` handle. The second had six
descriptor records and eight values; its type-8 result echoed the
`SAPR3://` source-document URL. The next request was
`SAPLCNDP` / `DP_GET_CLIENT_TABLE45A`. Its GUI reply carried
`SUBTYPE=ABAP_SOURCE`, `TOTALSIZE` as a four-byte little-endian source byte
count, and a `DATABIN` table of 120-byte rows. A SAP-LZH stream inside that
table decompressed to UTF-16LE source with CR line separators and zero
padding. The server later returned a success status and an editor redraw.

The generated writer follows that observed sequence. A4H's Save handler
waited when the first two generated result tables used a nonfinal DEFLATE
block, even though the same data decoded locally. Setting the first block's
final bit and using the native frontend table marker allowed the generated
replies to advance. The generated `ABAP_SOURCE` transfer then saved the
replacement. `Z_DIAG_MCP_250925I` was changed twice without a GUI or
capture template; independent direct reads matched both replacements
exactly. A 7,028-character replacement in `Z_DIAG_MCP_250925J` also passed
readback and exercised multiple `DATABIN` rows. The client closes the Save
session after source transfer and
verifies with a new session; the later redraw-only Control Framework call
is not yet modeled. This evidence is specific to local A4H and the observed
GUI 7.40 profile.

## Local report activation

A coordinated native GUI 7.40 trace of `Z_DIAG_MCP_250925J` captured the
SE38 Change activation path. Program > Activate sent a DIAG PAI with `SES`
prefix `41 01 09` and opened the Inactive Objects popup. Its Local objects tab
listed the disposable reports, with J as the current selected row. Clicking
the popup's green confirm button sent `SES` prefix `50 00` with the modal
dynpro state. A4H emitted progress `RFC_TR.06` frames, a redraw-only
`SAPLOLEA` / `OLE_FLUSH_CALL`, and then displayed J as **Active**.

The generated headless client sent the two menu and popup events using its
live DIAG session state. It activated `Z_DIAG_MCP_250925I`; a separate Change
session read **Active** while another disposable report remained **Inactive**.
The one-call `diag_activate_local_report_direct` subsequently activated
`Z_DIAG_MCP_250925H` and newly created `Z_DIAG_MCP_250925K`, independently
verifying **Active** plus unchanged source SHA-256 digests. Like the source-write
path, it closes the original connection before the final redraw-only frontend
callback. The result establishes the
local A4H executable-report flow; it does not establish transportable-object
activation or older ECC compatibility. The sensitive trace is DPAPI protected
outside the repository at
`C:\temp\diag-activate-250925-sensitive.jsonl.dpapi`; plaintext was removed.

## Read-only SE09 transport selection

The headless client opened SE09 and used its live Request/Task menu to select
Display Selection. The menu PAI used `SES` prefix `41 01 02`. A compact
`SAPLOLEA` / `OLE_FLUSH_CALL` requested three 44-byte parameter descriptors
and four 337-byte value records. Its inline `PARAMS` result and a generated,
compressed `VARS` table advanced A4H to a 29,702-byte `RFC_TR.04` bulk
chunk. The client polled with an empty `RFC_TR.04`; A4H followed with an
`RFC_TR.06` context chunk and an empty DIAG completion frame. A preliminary
length-prefixed-string reader returned 57 complete transport ID, owner, and
description triples. It marked one ID incomplete where a string crossed a
chunk boundary. Joining the `.04` and `.06` item values before scanning now
recovers that row: the same protected capture decodes to 58 complete rows and
no incomplete rows. The last ID begins at offset 29,584 of the `.04` item;
its owner begins at 29,691 and crosses into `.06`. A fresh headless A4H run
returned 55 complete rows and no incomplete rows from the current list.
In the protected capture, 56 successive request IDs are spaced exactly 369
bytes apart after an initial 940-byte gap. The following owner and description
strings start 107 and 150 bytes after each ID; a fourth short value starts
336 bytes after most IDs. This is evidence of a fixed-width SE09 list record
on this screen, but its column metadata and selection events remain undecoded.
An `RFC_TR.00` callback following a `.04` transfer is a separate frontend
operation, so the generic text scanner no longer appends `.00` bytes to the
preceding bulk stream. A fresh direct `RSPARAM` read still returned 195 source
characters after that separation.

The generated `VARS` table counts its closing compressor byte. Trimming that
byte made A4H show `CALL_FUNCTION_LZ_EXPAND_ERROR`. This detail is specific to
the observed A4H reply profile. The encrypted headless trace is outside the
repository at `C:\temp\diag-se09-inline-probe2-sensitive.jsonl.dpapi`.
The reader does not create, change, assign, or release requests; other
selection options, ECC, and SNC are unverified.

## Workbench request creation

From SE09's initial menu, Request/Task > Create opened the `KO042` request
type radio dialog. The generated radio-state PAI selected
`KO042-REQ_CONS_K` (Workbench Request) and Enter. A4H issued the same compact
three-descriptor, four-value `SAPLOLEA` callback. The generated inline reply
opened the `KO013` details modal with an empty `KO013-TRKORR` request number
and editable `KO013-AS4TEXT` description. Submitting the description redrew
that modal with the value retained. Sending `=SAVE` created request
`A4HK900146`; the direct caller's ordinary dynpro reader timed out, while a
new headless SE09 list session found the ID, owner, and exact description.

The one-call research tool sends Save once and verifies independently. It
created and verified `A4HK900148`; a repeated call with the same description
stopped at preflight and reported the existing ID. Both are disposable test
requests in the local A4H trial. The current list parser may omit rows whose
framing differs from the observed text triples, so an unverified Save outcome
must be inspected before retrying. Assignment and release have not been traced.

## Generic dynpro controls and remaining widget gap

The retained headless connection now projects ordinary DYNT atoms, top-level
MNUENTRY menu items, and GUI status functions into screen-local control IDs.
Live A4H checks used those IDs to open SE09 Request/Task > Create, select its
Workbench Request radio button, enter an unsaved description, and submit the
SE38 program-type dropdown key `1` on an unsaved Program Attributes screen.
The dropdown key is submitted through the observed `0x79` atom and
`=DROPDOWN_ENTER_SC` event. On the returned `0x7e` atom, the last byte after
`=DROPDOWN_ENTER_SC` changed from a space to ASCII `1`. The generic inventory
now returns that byte as `selected_key` when this suffix shape matches. Other
dropdown layouts report unknown state; option labels are not decoded.

The current dynpro and any pending `RFC_TR.00` item both contribute to the
control-inventory revision. While a callback is pending, the API reports its
decompressed table roles, verb counts, descriptor slots, and value-record
count separately from screen controls. Generic callback execution is not
implemented. The SE09 Workbench radio selection produced a three-descriptor,
four-value callback; answering it still required an observed A4H reply
profile before the next dialog appeared. Its structural shape matched the
callback after entering a new report name in SE38, but their verified answer
envelopes differ, so shape alone does not justify a common responder yet.

After the SE09 Display Selection bulk transfer, `diag_list_controls` showed
277 read-only, length-prefixed wire strings. Those are not semantic control
nodes or reliable rows. The upstream `open-diag-go` ALV decoder returned
`ErrNoCatalog` on the observed 29,702-byte `.04` and 4,462-byte `.06`
chunks. The transport reader still recognizes ID/owner/description runs
heuristically, although the generic text scanner now joins bulk item bytes
before finding strings. A reusable
Control Framework list, tree, grid, and editor model requires further wire
decoding and live verification.

An offset-preserving scanner now detects repeated anonymous text geometry
without relying on transport IDs. On a fresh headless SE09 transfer, it found
52 four-field groups at a 369-byte stride; the SE09-specific parser found 55
complete requests. A paged MCP read returned groups whose first fields were
a short numeric value, request ID, owner, and description. That alignment
shows why the detector reports `phase_known: false`: the group boundary is
not yet proven to be the GUI row boundary. The candidate is read-only and
separate from the control inventory; it cannot be clicked or treated as a
decoded ALV grid.

## RSPARAM ALV queue and grid data

After the headless A4H frontend answered the observed 50-verb grid setup
request, A4H sent a 205-verb `RFC_TR.00` with a 51,884-byte decompressed
`RFC_QUEUE`. It has 28 rows of 1,853 bytes. Two protected native SAP GUI
captures of related 262- and 311-verb callbacks each have 34 rows of the same
size. Each row holds an opaque 64-byte header, a four-byte big-endian sequence,
and 1,785 payload bytes. Consecutive rows with the same header have sequence
1 through N. This yields ten headless objects and twelve objects in each
native capture. Each object's joined payload contains exactly one
`SAPR3://` URL that also occurs in a `SetDataFromUrl` `#3` value record. This
association is observed wire data, not a claim that the object is a screen
control. The MCP queue-object tools validate framing and expose bounded raw
pages for structures they cannot safely interpret.

Two of the headless objects contain nested SAP-LZH streams for a field catalog
and grid data. The catalog has five 576-byte records and the data uses
192-byte cell slots. Both native captures have the same five field names but
use 904-byte catalog records and 448-byte cell slots. The catalog names are
`NAME`, `USER_VALUE`, `DEFAULT_VALUE`, `DEFAULT_USUBS_VALUE`, and `DESCR`.
The data row marker is `ff ff ff ff`, followed by a row number and five
numbered cell slots. Marker stride is 1,152 bytes in the headless packet and
2,688 bytes in the native packets. Both profiles have a 12-byte cell header,
a variable-width text region, and a 52-byte non-text trailer. Each decodes
136 complete rows and a trailing row with only its first two cells present.
The first three row keys are `Autostart`, `CPU_CORES`, and `DIR_ATRA`, in
agreement with the native GUI display. The remaining cells in the partial
row are reported missing. Non-ASCII text is flagged and its original bytes
are available through the queue tools; no unverified codepage conversion is
applied.

The optional `TestNativeA4HCallbackGridFromStdin` runs the repository decoder
against each native trace without persisting plaintext. Build a Go test binary
and use `scripts/diag-native-alv-trace-check.py` with the DPAPI capture and
server-to-GUI frame index (24 for the direct trace, 184 for the research
trace). Both local runs passed. The headless smoke test passed the same field,
row, and first-cell checks against live A4H. All 137 rows were checked in
order in each trace; no present cell required the raw-text fallback. The
preview is still inside a
pending callback. The client has not generated an accepted reply to the
205-verb call, displayed an actionable grid, or validated grid selection and
editing. The frontend feature profile changes the catalog and cell widths;
upstream `open-diag-go`'s fixed 904/448 widths cannot be the behavioral
baseline for the headless packet. An older ECC dispatcher is not yet
available for comparison.

The native `.01` replies also show why the next reply needs a state model.
Both `EXPORT_XML` values contain three `DATACHANGES` groups and eight `IT`
entries. The first group clears an index and inserts five column entries;
the other two clear an index. The five `C2` values differ between the two
native GUI routes (`9,9,8,7,38` versus `10,18,30,26,45`); their exact
frontend meaning is not yet established. The direct route
has one `CONTROL` with eight properties; the Display route has two controls,
fourteen properties, and GUI metrics. In both, the current cell text is the
decoded first-row `Autostart`, the current and first-visible column ID is
`NAME`, and the current/first-visible row IDs are the same padded numeric row
one. These fields are derived from the frontend layout and loaded data; a
fixed XML reply copied from either native route would not represent the
headless client's state.

The two native `.01` value pools give two additional reusable result rules.
Each `SaveDataToUrl` type-8 result contains the exact `SAPR3://` URL from
its own `#3` input and retains a `_RESULT` VARS marker. Each observed
`SetRowHeight` type-2 result contains scalar `0`. Generated records for
both verbs matched the native replies byte for byte. The live headless
205-verb request has 20 distinct handle-result VARS slots, one
`SaveDataToUrl` slot, and one `SetRowHeight` slot. A read-only probe built
all 22 logical result records, their PARAMS descriptors, and a VARS pool
from the pending request. A generated `EXPORT_XML` with the native direct
route's element and attribute values matched that native XML semantically,
but using its literal data-change handles (`3,4,6`) in the headless reply
caused an A4H `MESSAGE_TYPE_X` dump in `TRACE_XML` with "Error in data
stream." The native catalog is queue object 2; the headless catalog is
object 1. Translating those handles by the observed one-object offset to
`2,3,5` advanced live A4H without the dump. The next headless callback has
1,698 RFC item bytes and a 320-byte decoded stream with SHA-256 prefix
`9765d52f9d04`, exactly matching native direct-route frame 26 after its
grid-data reply. This is evidence of A4H accepting the observed 205-verb
reply profile.

Native frame 27 answers `DP_GET_CLIENT_TABLE`: the seven scalar values,
five `DATAASC` columns, and footer were reproduced from the live request and
retained grid. Its FORMAT table decompresses to the 320 bytes requested in
frame 26. Both protected native GUI captures have a final DEFLATE block and
ten counted zero bytes at the end of the compressed FORMAT value. The local
Go stream initially had a nonfinal block and two zeros; A4H raised
`CALL_FUNCTION_LZ_EXPAND_ERROR`. A final block alone still raised that error.
With ten zeros A4H accepted the generated response and sent a 3,318-byte
17-verb callback whose four decoded stream lengths are
`1628,7412,14154,901`; the PARAMS SHA-256 prefix `120aaed07e5c` matches
native frame 28.

Native frame 29 has type-3 `CurrentCellRowIDNumeric` and
`CurrentCellRowIDSubNumeric` results, `1` and `0`, and type-9 object handles
in two reused slots. Its XML acknowledges the two data-change tables and
the current shell state. The generated row records and XML tokens matched
the native reply; A4H accepted the headless reply and sent a 2,288-byte
five-verb `GetRegValueEx` call matching native frame 30's PARAMS hash
`8399cc2a88e0`. The native GUI returned two empty type-8 registry values
and Excel/Word application associations. This is a declared frontend
profile, not a host registry lookup or Office implementation. A4H accepted
the generated reply and sent five `SetProperty` verbs matching native frame
32's PARAMS hash `854783ddf5cc`. After the final no-result reply, A4H
returned a normal report screen with no pending callback. The retained grid
is readable through `diag_list_controls` and `diag_read_grid_rows`.
No grid selection, edit, or scroll action is advertised without a matching
native input trace and live headless validation.
