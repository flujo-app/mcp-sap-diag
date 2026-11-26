# Experimental SAP DIAG MCP server

This is a direct TCP client for the SAP GUI DIAG dispatcher. It uses the
MIT-licensed `open-diag-go` parser and the official Go MCP SDK. It does not use
SAP GUI scripting, GuiXT, RFC, or ADT.

**Validation baseline:** Native SAP GUI communication with the live A4H
dispatcher supplies the wire examples. The headless client must reproduce an
accepted interaction against A4H and verify the resulting state; source edits
and other persistent changes need an independent readback. `open-diag-go` is
reusable parsing code, not an authority on SAP behavior. Simulated servers and
synthetic fixtures can check codecs and invariants, but do not establish a
supported GUI interaction. ECC compatibility remains unverified until a live
ECC dispatcher is available. Sensitive captures stay outside this repository.

**Current scope:** The server opens and retains a dispatcher connection, logs
in with `SAP_DIAG_USER` and `SAP_DIAG_PASSWORD` from its environment, and sends
named dynpro fields and OK codes. Password fields are redacted from tool
results. `diag_read_report_source_direct` performs the observed A4H SE38
Display flow in one call: logon, `/nSE38`, program selection, six generated
Control Framework replies, editor bulk polls, and UTF-16LE source extraction.
No native GUI, scripting, GuiXT, ADT, RFC gateway call, or captured answer is
needed for this path. Live local A4H runs returned the 195-character source of
`RSPARAM` and the 39,701-character source of `RSPFPAR`, reaching a non-pending
screen with all capture-template paths set to nonexistent files. The larger
report's source occupies a nested compressed stream split across nine
1,853-byte editor records; the decoder removes their 68-byte headers before
inflating the source.

The responder derives `PARAMS` and `VARS` result tables from each live
`RFC_TR.00` request, allocates frontend object handles, applies an explicit
GUI 7.40/A4H frontend profile, generates the observed `EXPORT_XML` values,
compresses tables with a restricted-window SAP-LZH writer, and serializes
the `RFC_TR.01` envelopes. The six reply shapes were compared against a
native SAP GUI trace and accepted by the live A4H system. Separate research
tools expose each step and preserve capture replay only for differential
protocol studies. `diag_fire_function_research` sends a GUI function number
through `UI_EVENT_SOURCE`; a live A4H Back action reached the next Control
Framework call. `diag_answer_small_control_research` generated the subsequent
two-value reply for both Back and Save on an unchanged editor. A4H accepted
those replies but redrew the editor; that unchanged-buffer event did not
transmit source.
Screen results include parsed menu entries and function numbers.

A later native trace covered Save after changing the editor buffer. The
`diag_write_report_source_direct` tool now follows that A4H sequence: SE38
Change, editor Save, two generated frontend object replies, a generated
`SAPLCNDP` `ABAP_SOURCE` transfer, and an independent DIAG readback. The Save
replies require a final DEFLATE block and the observed frontend table marker.
No captured response files or native GUI are used at runtime. A4H twice saved
and read back new source in disposable `Z_DIAG_MCP_250925I`. A 7,028-character
replacement in `Z_DIAG_MCP_250925J` also passed an independent readback,
exercising multiple compressed `DATABIN` wire rows.

On 2026-09-25, the headless source smoke created disposable
`Z_DIAG_MCP_260925R`, replaced its source with a short two-line report,
activated it, read it back through a fresh DIAG session, and executed it as a
classic list with the expected marker. A prior run on `Z_DIAG_MCP_260925Q`
found that the source decoder wrongly required two line breaks: Save succeeded,
but fresh readback rejected the 75-character source. The decoder now accepts
valid one-line and two-line reports while rejecting control characters and
single-line callback text without a leading report declaration. The Q run
then completed activation and fresh readback.

The `diag_activate_local_report_direct` tool follows a separately captured
SE38 Change activation: the editor's Program > Activate menu event opens the
inactive-objects list, and its Local objects confirmation starts activation.
The generated PAI frames use the live session and popup state. The tool then
closes the editor connection and verifies **Active** status and unchanged
source through a fresh DIAG session. The one-call operation activated
`Z_DIAG_MCP_250925H` and newly created `Z_DIAG_MCP_250925K` on A4H; a
research run separately activated `Z_DIAG_MCP_250925I`, while another
disposable report remained inactive.
The final redraw-only OLE callback is not yet modeled.

The research-only `diag_answer_create_control_research` tool answers one
compact frontend object call triggered when an SE38 report name is entered.
After that reply, `diag_send_okcode` with `=NEW` opens Program Attributes.
The native GUI trace shows `TRDIR-SUBC` selected as key `1` (Executable
program) through `=DROPDOWN_ENTER_SC`; this prototype can now encode the same
short dropdown atom and event from a named field. The one-call
`diag_create_local_report_direct` tool now completes the observed A4H path:
Program Attributes, Object Directory Entry, Local Object in `$TMP`, and a
fresh DIAG source readback. It created `Z_DIAG_MCP_250925D` and verified the
278-character SAP-generated report skeleton.

This is a narrow proof of interoperability for observed SE38 report reads,
local report creation, complete source replacement, activation of a local report,
and preliminary SE09 transport listing and Workbench request creation.
Other reports, object types, call sequences, releases, and SNC
landscapes still need validation. Object assignment, task and request release,
and broader debugger actions remain unverified. The external GPL codec used during
research is not included.

## Generic control API

The retained session also exposes `diag_list_controls`, `diag_read_control`,
`diag_click_control`, `diag_set_control_text`, `diag_submit_controls`, and
`diag_select_control_key`. Each returned control has a screen-local ID,
visible text or state where decoded, and explicit supported actions. Pass the
inventory's `revision` as `expected_revision` when reading or acting on a
control; stale revisions are rejected. Invisible dynpro values are redacted.
Menus, function labels, named input fields, buttons, radio buttons, and
checkboxes are projected from live dynpro items. A `0x7e` dropdown offers
`select_key` only when its atom contains the observed `DROPDOWN_ENTER_SC`
event and a readable one-byte selected-key suffix. Its current key is returned
as `selected_key`; other layouts report `state: unknown` and stay read-only.
Option labels are not decoded yet. On an unsaved A4H Program Attributes
screen, headless `select_key` changed `TRDIR-SUBC` from unset to key `1`, and
the next dynpro reported that key as selected. The other three dropdown atoms
did not advertise a validated selection event.

Repeated ABAP field names on a dynpro, as in step loops or table controls,
receive distinct atom-indexed IDs and remain readable. The client does not
offer row mutation for them: neither generic control submission nor the
legacy name-based field call may silently choose one row. A synthetic
two-row fixture verifies the identity and action gate. Row-specific PAI and
ECC table behavior still need live protocol evidence.

The inventory also groups confirmed input/output atoms into a read-only
`positioned_rows` control when at least three consecutive rows have the same
column positions within one dynpro wire group. `diag_read_dynpro_rows` pages
up to 20 rows with each cell's original ID, text, state, protection, and
redaction. This is geometric evidence only: headers, SAP table identity,
selection, and editing are unknown, and the group advertises no click.
The 2026-09-26 headless debugger probe read the three displayed source rows
at columns 1, 4, and 7 through this tool, matched the first source line
against `diag_read_control`, and rejected a stale revision. A synthetic
three-row test checks that an invisible cell stays redacted in the page.

`diag_submit_controls` accepts `expected_revision`, a `fields` map keyed by
visible input control IDs, and an optional `action_id`. It sends all changed
fields with Enter or with one advertised dynpro button in a single PAI. An
advertised GUI status function can be used alone. The revision is checked
again while the session lock is held immediately before writing the PAI. This
is useful for dialogs that validate fields together. It does not submit
password fields or arbitrary unadvertised functions.

Dynpro controls now report `wire_bytes` and `parser_status` (`confirmed`,
`inferred`, or `raw`). An undecoded atom states its limitation and offers
`read_wire`; `diag_read_control_wire` returns a bounded hex page of the exact
server-to-frontend atom, its full-atom SHA-256, and the limitation. The call
requires the inventory revision and control ID. Invisible controls cannot
offer or use `read_wire`, so their value bytes stay redacted. The live A4H
logon password atom was checked for that rule. The A4H SE09
unsaved description field was read back both as a parsed value and as its
observed atom bytes in the headless control smoke. Raw atoms are evidence for
further decoding, not proof of a safe click or edit action.
The same smoke reaches SE38 Program Attributes without saving a report and
reads all four live `0x7e` dropdown atoms through this fallback. Their wire
lengths were 81, 78, 63, and 84 bytes in the A4H run; option labels remain
undecoded.

If an atom length is malformed, `diag_list_controls` retains the complete
atoms before the error, adds an `unparsed_atom_tail` control, and reports
`incomplete` and the byte offset in `limitations`. Generic mutation actions
are disabled for that screen. A default `diag_read_control_wire` call on the
tail returns its length and SHA-256 while withholding bytes that may include
an invisible value. Set `allow_unparsed: true` to read bounded raw hex
explicitly. The PAI builder refuses actions on a partial screen; close or
reopen the session before acting. This fallback has a malformed-wire unit test; no malformed
DYNT_ATOM group has been observed in the live A4H session. A framed DIAG
receive-path test also verifies that the partial screen reaches the inventory
instead of being discarded by the lower-level screen decoder.

The inventory reports `dialog_layers` and `active_layer`. Each 16-byte `SES`
item starts a screen layer; multiple DYNT_ATOM groups can belong to one layer.
When a modal dynpro is stacked over earlier layers, the earlier controls
remain readable but lose their edit and click actions. The generic PAI uses
the top layer's session token and dynpro descriptor. Menu and GUI status
entries are scoped to the active layer. A4H native and headless traces verify
the modal `Cancel` function (`function:12`), which is clickable; other modal
menu and function entries remain read-only. A4H omits the
function table on some redraws; the client retains it only when the top
dynpro descriptor and dialog depth match. In the A4H SE09 Create dialog, the frame had three session
layers, and only the third layer's radio actions were offered.
When a response contains GUI status or menu entries but no active dynpro
descriptor, dynpro atoms, or classic-list body, those entries remain readable
without `click`. The inventory reports this limitation explicitly. A prior
headless debugger cursor trial produced such a status-only response; it did
not establish a safe follow-up action. A synthetic test covers this gate, and
the A4H controls smoke still verifies menu and function clicks on ordinary
screens. A fresh A4H status-only action sequence remains unverified.

The menu inventory also retains entries after the top-level run of
`MNUENTRY.02` as `menu_tree` controls. They expose their caption, observed
function code, `menu_path`, `parent_id`, and `wire_source`, `wire_offset`, and
`wire_bytes` for a bounded `diag_read_wire_region` call. The path comes from
four position bytes repeated twice in each observed entry header. A leaf with
an unambiguous parent and the observed enabled flag advertises `click` only
on an active ordinary dynpro; submenu parents and entries lacking that flag
stay readable. A function code found only in the menu tree is not offered as
a direct function click. The headless A4H SE09 controls smoke found 50 nested
entries, resolved all 50 parent paths, and offered 30 enabled leaves. Run
`scripts/diag-headless-nested-menu-smoke.py` for two general `diag_click_control`
checks: System > Services > Reporting opened the program field
`RS38M-PROGRAMM`, and System > Services > Table Maintenance > View Cluster
Maintenance opened `VCLDIR-VCLNAME`. Each destination field was read back
through `diag_read_control`; stale revisions and unsupported entries were
rejected. The native trace confirms only the top-level `SES 41` prefix, while
live A4H acceptance confirms the two nested position shapes. Other menu
branches, GUI versions, and ECC remain unverified.

Complete SBA/SFE/SLC/text runs are recognized as classic ABAP list screens.
`diag_list_controls` exposes up to 512 positioned text or box runs,
including their row, column, and color. Its `classic_list` summary gives the
total run and line counts. `diag_read_classic_list_lines` reads 1–100 complete
lines per page with `expected_revision`, `start`, and `limit`.
`diag_read_classic_list_runs` pages through all runs in their wire order,
including those beyond the first 512, with `list:N` IDs and advertised
actions. `diag_read_control` and `diag_click_control` accept those IDs with
the same revision. The A4H interactive report verified paged run read and
Choose; a synthetic 515-run screen verifies the limit crossing. Live A4H
selection beyond run 512 has not been observed. Box codes are
shown as Unicode line glyphs. A live A4H run of active disposable report `Z_DIAG_MCP_250925I`
returned four list lines and five runs, including the expected marker at row
2, column 0. The marker was independently read through `diag_read_control`
and `diag_read_classic_list_lines`, then visually matched to a coordinated
native GUI run. The native Back event used `SES` function mode `50 03` and a
blank dynpro descriptor. The headless Back control emits that shape and A4H
accepts it; the current headless frontend profile receives a compact object
callback before SE38 reappears. The 2026-09-26 interactive-list smoke answered
that callback through its advertised `a4h_classic_list_back_object` profile,
then verified the original program field in SE38. Back is the only clickable list status
function; other list functions and menu items remain read-only until traced.
Plain line click, F2, and double-click sent no DIAG frame on this report.

A second disposable report, `Z_DIAG_MCP_250925L`, defines
`AT LINE-SELECTION`. Native double-click on its `DIAG_MCP_SELECT_ME` line sent
`SES 50 02` (Choose) with the clicked row and column; A4H displayed a
secondary list containing `DIAG_MCP_SELECTED`. The MCP inventory offers
`click` on non-box list text runs only when function 2 is advertised as
Choose. The generated headless selection PAI was accepted by live A4H and
reached the same secondary list. Back restored the primary list, then SE38.
GUI status omitted on the secondary list is retained only when its session,
system, title, and dialog depth match the previous list. Custom hotspots,
page functions, and ECC behavior remain unverified. The separate RSPARAM ALV
report reaches a readable grid after six accepted callback replies; its grid
input actions remain unverified.

When a server-to-frontend `RFC_TR.00` call blocks the dynpro, the inventory
reports `control_pending: true` and a separate `pending_call` with table,
verb, descriptor, and value counts. Exact live-accepted A4H profiles
advertise `pending_call.actions: ["respond"]` and a `reply_profile`;
`diag_respond_pending_callback` executes them with the current revision.
Unknown callbacks remain read-only with bounded wire access. A callback is
not a clickable screen control. A callback's bytes participate in the screen
revision, so a new pending call cannot reuse a stale action token.
The common initial frontend reply and its value-only follow-up are also
advertised by this action. A live headless run used them repeatedly to reach
SE09 and SE38, then answered the SE38 Create object call through the same
action. The read-only SE38 Display path advertises four more exact A4H
profiles: editor features, setup, no-table continuation, and document setup.
The document profile lists `required_arguments: ["program"]`; the supplied
name is checked against source decoded from the current pending call before
any reply is sent. The run reached the RSPARAM source editor and rejected an
unrelated report name without changing the pending revision. These profiles
are specific to the observed A4H layouts and declared GUI 7.40 frontend.
After the document reply, the inventory exposes a revision-bound
`control_framework` `editor` control with a text preview and `read` action;
`diag_read_control` returns its complete source. The smoke test matched that
text to the pending source for RSPARAM Display and a disposable report in
Change mode. When an existing Z or Y report's Change editor also exposes its
Save function, the editor advertises `replace_text`.
`diag_replace_editor_text` checks the control ID, revision, and optional
source SHA-256; sends the observed editor Save exchange on the current DIAG
session; closes it; and verifies the complete source through a fresh DIAG
readback. A live A4H run created disposable report `Z_DIAG_MCP_260926G`,
replaced its source through this control action, independently read it again,
and activated it. Stale revision and wrong source hash were rejected before
Save. This is validated on the local A4H report path; a transportable-object
Save dialog and ECC remain unverified. On rendered Control Framework editor and grid screens, the
inventory keeps unvalidated GUI status and menu events read-only rather than
advertising `click`; the Change editor's Save function is visible but has no
standalone general click action.
`diag_read_callback_operations` pages through up to 50 wire verbs at a time,
including their observed object ID, verb name, flag, and PARAMS value-slot
references and wire type codes. `diag_read_callback_parameter` reads one
operation's exact 44-byte PARAMS descriptor and referenced 337-byte VARS
record, including hex and a printable ASCII view when valid.
`diag_read_callback_stream` pages through decompressed table bytes by stream
index (up to 4096 bytes per call). Both tools require the current screen
revision and retain unknown bytes without inferring frontend execution or
widget identity. Their output can contain business data and is not saved by
the server. The A4H headless RSPARAM probe returned all 50 operations,
including `GetGuiFeatures`, from its first live pending callback. An
A4H-validated reply profile generates that observed grid setup answer using the
live request, allocated handles, result types, and an explicit GUI 7.40
profile. A4H accepted it and advanced to a 205-verb callback. Its decompressed
`RFC_QUEUE` contains 51,884 bytes. The queue-object tools validate 28 fixed
1,853-byte rows, group their 64-byte headers and row sequences into ten
objects, and link each object's `SAPR3://` reference to the observed
`SetDataFromUrl` parameter. Two protected native SAP GUI traces have the same
row layout and URL linkage, with 34 rows and twelve objects each. The tools
page through the joined payload bytes without assigning a widget type to an
opaque object. Native GUI replies to related 262- and 311-verb A4H calls agree on
the result types of `GetTable`, `Force`, `formats`, and `r3TableAutoObj` (9)
and `SaveDataToUrl` (8). All 64 result descriptors in the live headless 205-verb
request now have a type observed in those native replies. ALV cell selection
and editing remain unmodeled. A read-only
`diag_probe_callback_handle_plan_research` call shows that 62 type-9 result
descriptors share 20 distinct VARS slots; the current handle allocator
predicts 20 values on a copy of its state. It also derives one
`SaveDataToUrl` URL result and one `SetRowHeight` zero result. Both rules
match the two native A4H reply records byte for byte, including the native
`_RESULT` marker on the type-8 URL result. The read-only probe can now build
all 22 distinct logical result slots for the live 205-verb request without
changing the session. The summary's legacy `result_slots` field counts
PARAMS descriptors, including repeated VARS references. The A4H grid data
reply profile combines that pool with
`EXPORT_XML` from the decoded first cell, row, columns, and a declared
GUI 7.40 layout. The native direct trace's fixed data-change handles caused
an A4H `MESSAGE_TYPE_X` dump when copied to the headless call. Deriving the
handle offset from the catalog's queue-object position instead advanced
live A4H to a 1,698-byte client-table callback. Its decoded 320-byte stream
has the same SHA-256 as the next callback in the protected native direct
trace. `diag_answer_observed_client_table_research` returns a request-derived
FORMAT stream and field catalog. A4H rejected the first two compression
variants with `CALL_FUNCTION_LZ_EXPAND_ERROR`: a nonfinal DEFLATE block and
then a final block with only two trailing zero bytes. The two native GUI
replies both had a final block and ten counted trailing zero bytes. With
those properties, A4H accepted the generated reply and emitted the native
17-verb callback. Generated answers for that callback and the following
registry and property callbacks also advanced A4H to a normal report screen.
The registry answer uses an explicit GUI 7.40 Office association profile;
this is observed A4H behavior, not a general registry implementation. All six
accepted ALV replies are now advertised as `respond` on the pending call and
invoked by revision-checked `diag_respond_pending_callback`. The 2026-09-26
headless smoke run exercised that general action for grid setup, data,
client table, current-cell follow-up, registry, and properties, then read the
rendered grid. These are exact A4H reply profiles, not arbitrary Control
Framework callback support.

`diag_list_callback_grids` and `diag_read_callback_grid_rows` expose a
revision-bound, read-only preview of grid data in the pending queue. The
decoder identifies a unique field catalog and data packet, checks row and
column markers, and derives slot widths from the observed packets. The live
headless A4H callback used five 576-byte catalog records and 192-byte cell
slots; the two native SAP GUI traces used the same five fields with 904-byte
catalog records and 448-byte cell slots. All three decode `NAME`,
`USER_VALUE`, `DEFAULT_VALUE`, `DEFAULT_USUBS_VALUE`, and `DESCR`, followed by
136 complete rows and one trailing row with only two cells. The first rows
(`Autostart`, `CPU_CORES`, `DIR_ATRA`) agree with the native GUI display. Missing
cells and text outside printable ASCII are marked explicitly; the queue-object
tool remains available for the original bytes. This preview has no advertised
grid click, selection, edit, scroll, or save action. After SAP accepts the
complete callback sequence, `diag_list_controls` exposes the retained ALV
grid as a `control_framework` control with `read` and `read_rows` actions;
`diag_read_grid_rows` pages its rows with the current screen revision. The
live smoke test paged all 137 pending rows and read the first rendered rows;
no present cell in that A4H packet required the non-ASCII fallback.
`wire_regions` in the inventory advertises the byte lengths of any pending
`RFC_TR.00` item and retained `.04` / `.06` bulk transfer. Call
`diag_read_wire_region` with its `source`, `expected_revision`, byte `offset`,
and `limit` (1–4096) for a bounded hex page, total length, and SHA-256. This
exposes observed server-to-frontend data when widget interpretation is unsafe;
it does not assert a control type or a click action. Wire pages can contain
sensitive business content and are never stored by the server.
The same inventory now exposes nonempty active-layer `MNUENTRY` items as
`mnuentry_01` through `mnuentry_04` wire regions (menu bar, menu tree,
application toolbar, and function keys). A4H headless controls smoke read a
bounded modal status page. The SE09 details status advertises Help, Cancel,
and New GUI Window but no Save control; raw status access does not turn Save
into a validated click. When a bulk transfer completes without a new dynpro,
these previous-screen status regions are withheld and direct reads are
rejected as stale.

After a retained `RFC_TR.04` / `.06` transfer, the inventory can expose
read-only `wire_text` fragments and `diag_read_control` can return a full
fragment. It scans the bounded bulk items as one stream, so a string split
between `.04` and `.06` is reconstructed. A subsequent `.00` frontend callback
is kept separate from that stream. Those strings are not yet mapped to list rows, ALV cells, trees,
or editor widgets. The inventory bounds its preview to 512 fragments and
counts all fragments as `wire_text_total`.

SE09 Display Selection now uses the advertised
`a4h_transport_display_object` callback reply after a general menu click.
The reply is distinct from the SE38 Create object reply even though their
decoded logical results have the same shape: A4H accepted different compressed
framing on the two paths. The subsequent `.04`/`.06` bulk transfer ends with
an empty frame and no new dynpro. The inventory reports `bulk_only: true` and
exposes its wire text and structural candidate, while withholding controls
from the preceding screen. The row meaning and activation event are still
unknown.

The inventory may also report a separate `wire_record_candidate` when text
fields repeat at a fixed byte stride. `diag_read_wire_record_groups` pages
through its anonymous field groups using the inventory revision. This is
structural evidence only: `phase_known: false` means a group may begin in
the middle of a logical GUI row. The candidate has no proven widget identity,
column names, selection state, or click action. A headless SE09 run exposed
52 four-field groups at a 369-byte stride while the SE09-specific parser
found 55 request rows. The first candidate group began with a short numeric
value followed by an ID, owner, and description, illustrating the unknown
row phase.
The same candidate is now a `repeated_text_groups` control in
`diag_list_controls`, with `read` and `read_rows` actions and its limitation
on the control. `diag_read_control` returns its metadata;
`diag_read_wire_record_groups` returns the anonymous groups. The 2026-09-26
headless SE09 smoke verified this control and a paged group read.
The candidate's `field_profiles` report each field's byte offset within the
stride, text-length range, and counts of digit, uppercase-identifier, and
other text tokens. These are wire observations, not GUI column names. A fresh
headless run found 50 four-field groups at offsets 0, 33, 140, and 183 bytes
within the same 369-byte stride. Its first three fields were consistently a
one-digit value, a ten-byte identifier, and a nine-byte identifier; the fourth
was mixed text. `phase_known` remains false.

Headless A4H checks exercised a generic SE09 menu click, radio selection,
and unsaved description edit; submitting a generic SE38 program-type dropdown
key, receiving the next dynpro, and reading back the selected key;
and 277 read-only SE09 wire text fragments. No native SAP GUI was used for
these checks. Control Framework grid selection/edit behavior, dropdown
option enumeration, semantic list rows, and ECC compatibility remain open.

The reproducible `scripts/diag-headless-controls-smoke.py` test uses only the
DIAG MCP process and process-environment credentials. It opens SE09, activates
an advertised Refresh button on the main screen, then the generic menu and
modal radio controls, reads a bounded pending callback page and its decoded
verb sequence,
enters an unsaved description and project in one `diag_submit_controls` PAI,
reads both back,
checks that background dynpro controls are not actionable, closes the two
stacked SE09 dialogs through the retained modal Cancel function, reads a bounded
bulk page from a separate Display Selection session through the advertised
callback reply, checks that the transfer completed without stale dynpro
actions, and reads RSPARAM source
through a fresh SE38 session. A separate RSPARAM Execute probe decodes and
answers the observed 50-verb grid setup callback through the discovered
pending-call action, reads the 205-verb queue objects and validated grid
preview, then answers that callback with the native-derived GUI 7.40 profile
through the same action. It checks the next 320-byte client-table callback
against the native trace, answers the client-table, current-cell, registry,
and property callbacks through the discovered action, then reads the retained grid
from the final report screen. It reports
`report_output_status: grid_readable_actions_unvalidated`. The script also verifies a
PARAMS/VARS parameter binding, a decompressed `RFC_QUEUE` page, and
native-result-type coverage and a non-mutating handle plan for the pending callback. The local A4H run
returned `headless_checks_passed: true` for these checks. It prints structured
status only and writes no raw
capture. From the repository root, after setting `SAP_DIAG_USER`,
`SAP_DIAG_PASSWORD`, `SAP_DIAG_CLIENT`, and `SAP_DIAG_LANGUAGE` in the process
environment, run:

```powershell
python scripts/diag-headless-controls-smoke.py C:\path\to\mcp-sap-diag.exe
python scripts/diag-headless-editor-controls-smoke.py C:\path\to\mcp-sap-diag.exe RSPARAM
python scripts/diag-headless-editor-controls-smoke.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_250925I --change
python scripts/diag-headless-editor-replace-smoke.py C:\path\to\mcp-sap-diag.exe NEW_UNIQUE_Z_REPORT
```

To check the decoder against a protected native trace, build the optional Go
test binary and pipe a DPAPI-decrypted capture to it in memory. The example
frame indexes below refer to the two local A4H captures; other captures need
their own server-to-GUI frame index. The checker needs Windows `pywin32` for
DPAPI and prints test status only.

```powershell
cd servers/mcp-sap-diag
go test -c -o C:\temp\mcp-sap-diag-native-test.exe .
cd ../..
python scripts/diag-native-alv-trace-check.py C:\temp\mcp-sap-diag-native-test.exe C:\temp\diag-native-direct-20260925-sensitive.jsonl.dpapi 24
python scripts/diag-native-alv-trace-check.py C:\temp\mcp-sap-diag-native-test.exe C:\temp\diag-native-direct-20260925-sensitive.jsonl.dpapi 28
python scripts/diag-native-alv-trace-check.py C:\temp\mcp-sap-diag-native-test.exe C:\temp\diag-native-direct-20260925-sensitive.jsonl.dpapi 30
python scripts/diag-native-alv-trace-check.py C:\temp\mcp-sap-diag-native-test.exe C:\temp\diag-native-direct-20260925-sensitive.jsonl.dpapi 32
python scripts/diag-native-alv-trace-check.py C:\temp\mcp-sap-diag-native-test.exe C:\temp\diag-native-research-20260925-sensitive.jsonl.dpapi 184
```

For a known active executable report whose `WRITE` output includes a unique
marker, check live classic-list reading and, for an interactive report,
selection with:

```powershell
python scripts/diag-headless-classic-list-smoke.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_250925I DIAG_MCP_CLASSIC_LIST
python scripts/diag-headless-classic-list-smoke.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_250925L DIAG_MCP_SELECT_ME DIAG_MCP_SELECTED
```

To reproduce report creation, source replacement, activation, and independent
readback on A4H, use a **new** disposable report name. If a previous run
stopped after creation or Save, pass `--resume` after inspecting its state:

```powershell
python scripts/diag-headless-source-smoke.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925S
python scripts/diag-headless-source-smoke.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925S --resume
```

The first A4H run returned `classic_list_read: true`, `list_back: true`, four
lines, five runs, and marker row 2. The second also returned
`list_selected: true` after reaching the secondary list and returning. The
2026-09-26 runs of both reports discovered the final
`a4h_classic_list_back_object` reply through the general pending-call tool.
The script uses only the headless DIAG process, takes credentials from its
environment, and stores no wire capture. Both reports were prepared through
the direct source writer and activation tools. The first report's
154-byte UTF-16LE source crossed two `DATABIN` rows in a live editor callback;
the source decoder now joins this validated row-table shape before readback.

The script still uses observed A4H callback responders to reach the SE09
dialog. Their fixed reply profiles are not a general Control Framework
implementation.

The debugger entry probe sends `/h` on SE38 before executing an active
disposable report. The first A4H callback has nine verbs, including
`GetGuiVersion`; its object creation names `SAPGUI.InfoCtrl.1`. A saved native
GUI trace established the type-3 zero status, the four generated handle
values, a 266-byte GUI geometry `EXPORT_XML`, and DIAG reply mode `1`. The
headless `diag_answer_observed_gui_version_research` reply reproduces those
logical values and advances live A4H to the native-matching seven-verb
callback. The shared logical result builder also reproduces that callback's
native PARAMS/VARS records; its headless reply advances to a no-VERBS
`DP_GET_CLIENT_TABLE45A` request. The general pending-call inventory reports
that request's scalar names, value offsets, and table dimensions while keeping
its values behind revision-checked `diag_read_data_provider_scalar` and
`diag_read_data_provider_row` tools. The headless probe read the request's
three-byte `INTREP` value and 78-byte `FORMAT` row, rejected a stale revision,
and matched the row's SHA-256 against the protected native trace. The native
version-table reply used outer LZC compression. The same logical reply in an
uncompressed DIAG frame returned a classic report list; a generated outer LZH
frame advanced A4H into the Classic Debugger. The default
probe stops before answering; explicit flags advance one, two, or three
callbacks.
The generated DIAG-LZH writer is also proposed in
[open-diag-go PR #2](https://github.com/oisee/open-diag-go/pull/2). A temporary
MCP build linked against that patch passed the same live debugger step and
variable-read probe. This server keeps its local accepted writer until the
upstream change is available as a dependency.

The saved native trace makes an earlier event distinction explicit: frame 18
sends `/h`, and frame 20 starts the report with SES function mode `50 08` for
Execute. The probe now clicks the inventory's advertised `function:8` instead
of sending `=STRT`. A4H accepts this headless sequence and all three general
callback replies. The `/h`
redraw changes only DYNN descriptor byte 1 from 1 to 0 and omits its GUI
status; `diag_list_controls` now retains Execute across that observed redraw.
The GUI 7.40 hello now declares the native SUPPORTDATA profile; the client
generates its own per-connection frontend session suffix and virtual window
rectangle. Optional stdin audits compare the saved native frames with the
generated hello, `/h` PAI, and Execute PAI. Given the native session suffix,
all 15 `/h` and 11 Execute items match except the final byte of `ST_USER.0f`,
which changes across native actions. A bounded trial with the two observed
flag values still returned the classic list with an uncompressed version-table
reply, so the runtime keeps its declared zero value. The native hello used
German while the headless probe uses English.

The native path then sends eight standalone `RFC_TR.06` frames totalling
7,724 bytes before a 1,726-byte `RFC_TR.00` callback. The reader retains these
uninterpreted frames as the pending call's revision-bound `control_prelude`
wire region. The optional native trace audit verifies this input path and
bounded readback. The headless path reached a debugger dynpro with 155
controls, including `ABDBG-CURRLINE`, variable fields, and Single Step
function 5. `diag_click_control` on function 5 now sends a session-function
event on Classic Debugger screens: A4H moved from `MODULE exit.` to a new
source line. `diag_set_control_text` entered `SY-SUBRC` in `ABDBG-VNAME1`,
and `diag_read_control` returned its displayed value `0`. An earlier
`UI_EVENT_SOURCE` function 5 trial only redrew unchanged fields. The
`--try-debugger-run` probe then clicked the advertised Run (to Cursor)
function 8. A4H produced the active report's expected classic-list marker.
Clicking the list's Back function raised a three-descriptor frontend object
callback, which the general pending-callback action answered. The final screen
returned to SE38 with the same program field. The same probe then clicked the
advertised Display button and completed four editor callbacks through
`diag_respond_pending_callback`; the editor's general read action matched the
pending report source. The compact object and editor reply profiles now match
the decoded request and workflow state across later callback counts. Compact
calls can carry an uncompressed inline `VERBS` table; the decoder now exposes
its operations alongside compressed callback streams.
Breakpoint actions, other continuation destinations, arbitrary variables,
and older ECC remain unverified.
The optional `--try-debugger-breakpoint` headless probe then sends advertised
function 16 (`Set/Delete breakpoint`) after the variable read. A4H returns a
new revision and a success-status prefix, but the visible `ABDBG-BREAKP`
marker remains `@5F@`, so the breakpoint effect is unverified. A general
`diag_click_control` on the advertised `=BREK` dynpro button opens the
Breakpoints view; the probe verifies its label through `diag_read_control`.
This view still displays source-line atoms rather than a decoded breakpoint
table. The client does not claim that a breakpoint was set.
Function 16 immediately after Single Step and after submitting the displayed
source-line number also left the marker unchanged. A research-only PAI with
the cursor moved to `ABDBG-CURRLINE` yielded `S: FOCUS DATA` and no readable
debugger dynpro. That cursor override is not in the general MCP API.
The audits read an external JSONL capture from stdin with
`SAP_DIAG_NATIVE_DEBUG_PAI_SCAN=1` and log structure only. For example:

```powershell
go test -c -o C:\temp\mcp-sap-diag-debug-audit.exe .
$env:SAP_DIAG_NATIVE_DEBUG_PAI_SCAN = '1'
Get-Content C:\path\to\native-debug-sensitive.jsonl | & C:\temp\mcp-sap-diag-debug-audit.exe '-test.run=^TestNativeDebuggerPreludeFromStdin$' '-test.v=true'
```

Run:

```powershell
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-version-reply
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-followup-reply
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-data-provider-reply
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-discovered-replies
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-debugger-step
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-debugger-run
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-debugger-breakpoint
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-debugger-breakpoint-first
python scripts/diag-headless-debug-probe.py C:\path\to\mcp-sap-diag.exe Z_DIAG_MCP_260925R --try-debugger-line-focus
```

Requirements: Go 1.26.8 or newer and a reachable, plain DIAG dispatcher. The
local A4H Docker trial uses `127.0.0.1:3200` by default. To build and inspect
the first screen:

```powershell
cd servers/mcp-sap-diag
go build -o mcp-sap-diag.exe .
.\mcp-sap-diag.exe --probe
```

### SNC boundary

This client currently sends plain DIAG and cannot authenticate or protect a
DIAG session with SNC. SAP documents `snc/enable` and
`snc/accept_insecure_gui` as server controls for whether unprotected GUI
connections are accepted; `snc/only_encrypted_gui` can also require privacy
protection rather than a lower SNC quality of protection. See
[SAP's SNC parameter reference](https://help.sap.com/docs/ABAP_PLATFORM_NEW/e73bba71770e4c0ca5fb2a3c17e8e229/59e74eec7c394322869c752947412bb2.html)
and [the encrypted-GUI setting](https://help.sap.com/docs/SAP_NETWEAVER_AS_ABAP_752/e73bba71770e4c0ca5fb2a3c17e8e229/dcfc76d5dd204cd29969cd52ceac4d7d.html).
For a required-SNC landscape, the implementation needs the target's SNC
partner name, a compatible client GSSAPI/SNC library and identity, the quality
of protection, and the DIAG SNC negotiation and wrap/unwrap path. SAP's
[GUI SNC configuration](https://help.sap.com/docs/ABAP_PLATFORM_NEW/e73bba71770e4c0ca5fb2a3c17e8e229/76ea37bd31794c1da6f1ae9ba5a9df5d.html)
shows that an SNC connection can still use user/password logon, but the ABAP
password alone does not establish SNC. No SNC or older ECC connection has been
validated here.

## Simple screen interface

Run the executable with `--public` (or set `SAP_DIAG_PUBLIC_TOOLS=1` in its
process environment) to expose only
nine exploratory tools: `sap_screen`, `sap_reset`, `sap_navigate`, `sap_click`,
`sap_set_value`, `sap_select`, `sap_window_menu`, `sap_read`, and `sap_inspect`.
The protocol and research tools remain available when this variable is unset.
The public tools open and log on to a retained headless DIAG session using the
environment credentials. Every action returns the current screen as a compact
control tree with screen-local IDs, names, roles, values, advertised actions,
and limitations. The default tree summarizes menu titles and the first 40
classic-list runs; `sap_window_menu` and `sap_read` expose their full paged
content. `sap_read` and `sap_inspect` include that screen in their
response alongside the requested data. The tree is derived from observed DIAG
controls; it is not a native SAP accessibility API. Dynpro icon/tooltip prefixes
are removed from displayed button captions, while technical field names remain
available when a human label cannot be established safely.

For example, call `sap_navigate` with `{"transaction":"SE38"}`, then
`sap_set_value` with
`{"target":{"role":"textbox","name":"RS38M-PROGRAMM"},"value":"RSPARAM"}`,
then `sap_click` with `{"target":{"role":"button","name":"Display"}}`.
`sap_set_value` stages the value locally; it does not send Enter. The button
action submits the staged field in one dynpro PAI when that event is validated.
If SAP requires a separate Enter before a function, the client sends it, reads
the new screen, and clicks only if the same target is still unambiguous. The
result is marked `partial` if Enter changes the screen before the click.
`sap_window_menu` with one menu title lists that branch; a full title path
activates only an advertised leaf. Unknown callbacks remain `blocked` with
their wire-region references and `recovery: "sap_reset"`; no unvalidated reply
is sent automatically. `sap_reset` closes that headless DIAG session and logs
on to a fresh one, discarding staged values.

An SAP `E`, `A`, or `X` status returns `status: "sap_error"`, `message`, and
`sap_message` with the observed type, class, number, and variable text. When
the same DIAG response also contains a rendered status line, `message` uses
that line and `sap_message.full_text` keeps its text. On English local A4H,
displaying the mistyped `RSPARAMS` in SE38 returns
`E: Program RSPARAMS does not exist` with class `DS`, number `017`, and raw
variable `RSPARAMS`. The rendered sentence comes from `ST_R3INFO.0b`, not a
second SAP logon or a guessed message catalog expansion. If that item is
absent or disagrees with the status type, the client reports the observed
variable and a limitation. The public interface defaults the logon language
to English unless `SAP_DIAG_LANGUAGE` is set explicitly.

The public `sap_select` handles advertised dynpro radio and checkbox controls.
It also accepts `{"target":{"id":"..."},"key":"1"}` for a dropdown whose
tree node advertises `select`; the key must be one printable ASCII byte.
Staged textbox values can accompany that dropdown event in one PAI. On A4H
SE38 Program Attributes, key `1` was observed for Executable program, and
the public smoke confirmed that selecting it retained a staged report title.
Dropdown option labels are not enumerated generally, so callers must have an
observed key. ALV selection/editing/scrolling and general tree/table events
remain undecoded. Source editor text is readable through `sap_read`; source
replacement still uses the separately validated expert tool
`diag_write_report_source_direct`. On Program Attributes, Save is the enabled
toolbar/function-key slot `0` (`function:0`), represented in both
`MNUENTRY.03` and `.04`. Its native PAI uses `SES 50 00`. Selecting Type
changes one byte of the modal dynpro descriptor while retaining that GUI
status, so `sap_click` now exposes Save after `sap_select`. Save opens Object
Directory Entry, where the observed `function:7` Local Object action uses the
native package-field cursor PAI. A headless public flow created local report
`Z_DIAG_MCP_PUBLIC_260927`; a fresh expert DIAG session read back its
290-character generated source. Public source replacement and activation are
still separate gaps; this report creation does not establish those actions.
Run `scripts/diag-headless-public-smoke.py` against a freshly built
executable to reproduce automatic logon, SE38 Display and source readback,
SE09 menu selection, an unsaved Workbench radio selection, the SE38 typo,
Help callback, corrected report Display, reset recovery, and an unsaved
Program Attributes title, program-type selection, Save, and advertised Local
Object action on local A4H. The smoke closes before choosing Local Object.

To run as an MCP server over stdio, configure the client command as the
absolute path to `mcp-sap-diag.exe` with no arguments. Set `SAP_DIAG_ADDR` to
`host:32NN` for another dispatcher. The server writes protocol responses only
to stdout and errors to stderr.

For the local A4H report-read path, set `SAP_DIAG_USER` and
`SAP_DIAG_PASSWORD` in the MCP process environment, with `SAP_DIAG_CLIENT`
and `SAP_DIAG_LANGUAGE` if needed. Call `diag_read_report_source_direct` with
`{"program":"RSPARAM"}`. Credentials are never MCP tool arguments. Do not
set `SAP_DIAG_CONTROL_TEMPLATE` or its numbered variants for this tool.
Copy `config/sap-trial-login.env.example` to the ignored
`config/sap-trial-login.env` file and fill in the local credentials. Run
`scripts/load-sap-trial-login.ps1` in PowerShell to set the DIAG environment
variables before starting the MCP server; the Go server itself does not
auto-load the file. Raw DIAG traces can contain the logon password
and session state even when MCP tool results redact password fields. The local
research traces are stored as Windows DPAPI-protected `*sensitive.jsonl.dpapi`
files under `C:\temp`, separate from the metadata logs.

To create a new local executable report, call `diag_create_local_report_direct`
with `{"program":"Z_MY_REPORT","title":"My report"}`. The tool uses the
same environment credentials, chooses package `$TMP`, and returns
`verified: true` only after a separate DIAG session reads the new source. It does not
accept ABAP source text; use the write tool after creation.

To replace its entire source, call `diag_write_report_source_direct` with
`{"program":"Z_MY_REPORT","source":"REPORT Z_MY_REPORT.\nWRITE sy-datum."}`.
The source must contain the matching `REPORT` declaration. Pass
`expected_sha256` from a preceding read if concurrent edits are possible;
the tool rejects a mismatch. It returns `verified: true` only when a fresh
DIAG session reads back the requested source. The editor strips trailing
newlines; the tool applies the same normalization and returns
`normalized_trailing_newlines: true` when it does so. This path is verified
on the local A4H GUI 7.40 flow; ECC and other GUI releases need traces and
live validation.

To activate a local report, call `diag_activate_local_report_direct` with
`{"program":"Z_MY_REPORT"}`. The tool accepts optional `expected_sha256`,
uses the Local objects tab, and returns `verified: true` only after a fresh
Change session shows **Active** and the source hash is unchanged. It currently
supports the observed local A4H executable-report flow.

To inspect the current user's transport requests on A4H, call
`diag_list_transport_requests_research` with `{}`. It uses a new headless
DIAG session to open SE09 and choose Request/Task > Display Selection from
the live menu. It returns ID, owner, and description only for complete rows
in the observed `RFC_TR.04` and `.06` list chunks. `partial: true` and
`incomplete_rows` report rows that still fail validation after the chunks are
joined. The protected earlier capture now decodes to 58 complete rows with
no incomplete row; a new headless A4H run returned 55 complete rows and no
incomplete row. Counts reflect the system's current request list. This is a
research read, not a complete Transport Organizer API. Other selections and
SAP releases have not been checked.

To create a Workbench request on the local A4H system, call
`diag_create_workbench_request_research` with
`{"description":"A unique short request description"}`. It sends Save once,
then opens a fresh DIAG session to find the new ID and exact description.
`verified: true` is returned only after that readback. A4H created
`A4HK900148` in the one-call test. The Save dialog did not return a final
dynpro within 15 seconds even though SAP committed the request;
`save_response_missing: true` records that condition. If the same exact
description is already visible, preflight stops before creation and reports
its ID. If verification fails, inspect SE09 before retrying because Save may
have committed. The list decoder can be partial, and this research tool is
verified only on A4H.
Another live run on 2026-09-25 created and independently verified
`A4HK900150` with `list_partial: false` and `save_response_missing: false`.

The general-control transport smoke uses `diag_list_controls`,
`diag_click_control`, `diag_set_control_text`, and
`diag_respond_pending_callback` for the SE09 Create menu, Workbench radio,
description field, and compact frontend reply. The details dialog does not
advertise a Save control, so the smoke sends `=SAVE` through
`diag_send_okcode` with the current `expected_revision`. It sends Save once,
then independently verifies the ID and description through a fresh SE09 list
session and confirms both strings in a generic bulk inventory. The 2026-09-26
run created `A4HK900152`; `save_response_missing` and `list_partial` were
false. Use a fresh description for each run:

```powershell
python scripts/diag-headless-transport-controls-smoke.py C:\path\to\mcp-sap-diag.exe
```

This demonstrates request-header creation through discovered controls up to
Save. Save discovery, row selection, object assignment, tasks, release, and
older releases remain unverified.

Dependencies are pinned in `go.mod` and `go.sum`. `open-diag-go` at the pinned
revision contains a partly reverse-engineered, fixed 32-byte RFC parent
identifier in its synthetic hello; the separate ST_USER.SUPPORTDATA item is
eight bytes. Interoperability beyond the A4H trial is unverified. See
[the project survey](docs/diag-research.md) and
[A4H wire notes](docs/diag-a4h-wire-capture.md) for the capture findings
and acceptance criteria for source operations.

For a one-time authenticated protocol study, the local relay supports an
explicit sensitive capture outside the repository:

```powershell
python scripts/diag-tap.py --listen-port 3210 --target-port 3200 `
  --log "$env:TEMP\diag-metadata.jsonl" `
  --raw-log "$env:TEMP\diag-sensitive.jsonl"
```

Start SAP GUI against `/H/127.0.0.1/S/3210` and enter credentials in its own
window. The raw log contains the complete DIAG payload, including the password
and session token. Keep it local, inspect only the needed frame shape, and
remove it afterward. The relay accepts one connection and waits at most three
minutes for it by default; without `--raw-log`, it records only lengths and
hashes.

To inspect item types and lengths without displaying payload values:

```powershell
.\mcp-sap-diag.exe --summarize-capture "$env:TEMP\diag-sensitive.jsonl" > "$env:TEMP\diag-shapes.jsonl"
```

Pass `-` instead of a filename to read JSONL from stdin. This permits a
protected capture to be decrypted into a pipe without writing a plaintext
copy to disk.

The summary command parsed a two-frame A4H smoke capture, identifying a
200-byte initial dispatcher header, 7 client items, and 141 server items. The
smoke capture was removed after verification.
