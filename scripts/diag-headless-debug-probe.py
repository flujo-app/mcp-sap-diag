"""Probe the A4H debugger entry boundary using only DIAG MCP calls.

By default this is a read-only research probe. An explicit
--try-version-reply runs the native-derived GUI 7.40 research reply and prints
the next headless state. --try-followup-reply also answers the seven-verb
callback. --try-data-provider-reply then returns the declared frontend
version table. --try-discovered-replies uses the inventory's advertised
respond action for all three calls. --try-debugger-step uses those discovered
replies, steps once through a general function control, and reads SY-SUBRC
through general dynpro controls. --try-debugger-breakpoint also tries the
advertised breakpoint function and opens its view; it reports the breakpoint
effect as unverified until a marker or later stop proves it, and checks the
read-only positioned source rows through the general dynpro row tool.
--try-debugger-breakpoint-first and --try-debugger-line-focus check two
cursor-order variants. None of these options stores a wire capture.
--try-debugger-run tries the advertised Run (to Cursor) status function after
one verified step and checks whether the active source-smoke report reaches
its expected classic-list output, returns through Back, and reopens the report
in the general editor control.
"""

import json
import hashlib
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) not in (3, 4) or (len(sys.argv) == 4 and sys.argv[3] not in ("--try-version-reply", "--try-followup-reply", "--try-data-provider-reply", "--try-discovered-replies", "--try-debugger-step", "--try-debugger-breakpoint", "--try-debugger-breakpoint-first", "--try-debugger-line-focus", "--try-debugger-run")):
        raise SystemExit("usage: diag-headless-debug-probe.py PATH_TO_SERVER ACTIVE_REPORT [--try-version-reply|--try-followup-reply|--try-data-provider-reply|--try-discovered-replies|--try-debugger-step|--try-debugger-breakpoint|--try-debugger-breakpoint-first|--try-debugger-line-focus|--try-debugger-run]")
    if not all(os.environ.get(name) for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD")):
        raise SystemExit("SAP_DIAG_USER and SAP_DIAG_PASSWORD are required")
    server = Path(sys.argv[1]).resolve(strict=True)
    program = sys.argv[2].upper()
    process = subprocess.Popen(
        [str(server)], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        stderr=subprocess.PIPE, text=True, env=os.environ.copy(),
    )
    request_id = 0

    def rpc(method: str, params: dict) -> dict:
        nonlocal request_id
        request_id += 1
        process.stdin.write(json.dumps({
            "jsonrpc": "2.0", "id": request_id, "method": method, "params": params,
        }) + "\n")
        process.stdin.flush()
        line = process.stdout.readline()
        if not line:
            error = process.stderr.read()[-1200:]
            raise RuntimeError("DIAG MCP server closed without a response: " + error)
        reply = json.loads(line)
        if "error" in reply or reply.get("result", {}).get("isError"):
            detail = reply.get("error") or reply["result"].get("content")
            raise RuntimeError(f"MCP {method} failed: {detail}")
        return reply["result"].get("structuredContent", reply["result"])

    def tool(name: str, args: dict | None = None) -> dict:
        return rpc("tools/call", {"name": name, "arguments": args or {}})

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-debug-probe", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()
        tool("diag_open_session")
        tool("diag_logon")
        tool("diag_rebuild_first_control_research")
        tool("diag_send_okcode", {"code": "/nSE38"})
        tool("diag_answer_second_control_research")
        debug_toggle = tool("diag_send_okcode", {
            "code": "/h", "fields": {"RS38M-PROGRAMM": program},
        })
        before_execute = tool("diag_list_controls")
        execute = next((control for control in before_execute["controls"]
                        if control.get("source") == "function"
                        and control.get("number") == 8
                        and control.get("text", "").strip().lower() == "execute"
                        and "click" in control.get("actions", [])), None)
        if execute is None:
            function_eight = next((control for control in before_execute["controls"]
                                   if control.get("source") == "function"
                                   and control.get("number") == 8), None)
            raise AssertionError("SE38 did not advertise a clickable Execute function 8: "
                                 + json.dumps({"title": before_execute.get("title"),
                                               "control_pending": before_execute.get("control_pending"),
                                               "function_8": function_eight}))
        inventory = tool("diag_click_control", {
            "id": execute["id"], "expected_revision": before_execute["revision"],
        })
        if not inventory.get("control_pending"):
            raise AssertionError("debugger entry did not expose the expected callback boundary")
        summary = inventory["pending_call"]["summary"]
        operations = tool("diag_read_callback_operations", {
            "expected_revision": inventory["revision"], "start": 0, "limit": 50,
        })
        verbs = [operation["verb"] for operation in operations["operations"]]
        if operations["total"] != summary["verb_count"] or len(verbs) != summary["verb_count"]:
            raise AssertionError("debugger callback verb table did not match the pending summary")
        created_classes = []
        for operation in operations["operations"][:3]:
            parameter = tool("diag_read_callback_parameter", {
                "expected_revision": inventory["revision"],
                "operation": operation["index"], "parameter": 0,
            })
            value = parameter.get("value_text", "")
            created_classes.append(value if len(value) <= 80 and "SAPR3://" not in value
                                   else "<omitted>")
        queue = tool("diag_list_callback_queue_objects", {
            "expected_revision": inventory["revision"], "start": 0, "limit": 50,
        })
        plan = tool("diag_probe_callback_handle_plan_research", {
            "expected_revision": inventory["revision"],
        })
        output = {
            "scenario": "A4H headless debugger entry probe",
            "program": program, "control_pending": True,
            "debug_toggle_diagnostic": debug_toggle.get("diagnostic"),
            "execute_action": "advertised function 8; native SES 50 08",
            "callback_verbs": verbs,
            "callback_operations": operations["operations"],
            "callback_summary": summary,
            "created_class_parameters": created_classes,
            "queue_object_count": queue.get("total"),
            "result_plan": {
                "logical_result_pool_ready": plan.get("logical_result_pool_ready"),
                "predicted_handle_values": plan.get("predicted_handle_values"),
                "derived_gui_version_results": plan.get("derived_gui_version_results"),
                "unmodeled_result_slots": plan.get("unmodeled_result_slots"),
            },
            "unsupported_result_verbs": summary.get("unknown_result_type_verbs", []),
            "status": "callback_unanswered; debugger interaction unvalidated",
        }
        if len(sys.argv) == 4:
            discovered = sys.argv[3] in ("--try-discovered-replies", "--try-debugger-step", "--try-debugger-breakpoint", "--try-debugger-breakpoint-first", "--try-debugger-line-focus", "--try-debugger-run")

            def respond(current_inventory: dict, named_tool: str) -> dict:
                if not discovered:
                    return tool(named_tool)
                pending = current_inventory.get("pending_call") or {}
                if not pending.get("supported") or "respond" not in pending.get("actions", []):
                    raise AssertionError("pending callback did not advertise its validated respond action")
                output.setdefault("discovered_reply_profiles", []).append(pending.get("reply_profile"))
                return tool("diag_respond_pending_callback", {
                    "expected_revision": current_inventory["revision"],
                })

            try:
                if discovered:
                    try:
                        tool("diag_respond_pending_callback", {"expected_revision": "stale"})
                    except RuntimeError:
                        output["discovered_stale_revision_rejected"] = True
                    else:
                        raise AssertionError("callback responder accepted a stale revision")
                next_screen = respond(inventory, "diag_answer_observed_gui_version_research")
                next_inventory = tool("diag_list_controls")
                next_call = next_inventory.get("pending_call") or {}
                next_summary = next_call.get("summary") or {}
                next_verbs = []
                if next_inventory.get("control_pending"):
                    next_operations = tool("diag_read_callback_operations", {
                        "expected_revision": next_inventory["revision"],
                        "start": 0, "limit": 50,
                    })
                    next_verbs = [operation["verb"] for operation in next_operations["operations"]]
                output["version_reply_trial"] = {
                    "accepted_next_response": True,
                    "control_pending": next_inventory.get("control_pending"),
                    "diagnostic": next_screen.get("diagnostic"),
                    "next_verb_count": next_summary.get("verb_count"),
                    "next_verbs": next_verbs,
                    "next_unknown_result_verbs": next_summary.get("unknown_result_type_verbs", []),
                    "screen_title": next_screen.get("title"),
                }
                output["status"] = "GUI version reply advanced; debugger interaction unvalidated"
                if sys.argv[3] in ("--try-followup-reply", "--try-data-provider-reply", "--try-discovered-replies", "--try-debugger-step", "--try-debugger-breakpoint", "--try-debugger-breakpoint-first", "--try-debugger-line-focus", "--try-debugger-run"):
                    try:
                        followup_screen = respond(next_inventory, "diag_answer_observed_mode_one_followup_research")
                        followup_inventory = tool("diag_list_controls")
                        followup_call = followup_inventory.get("pending_call") or {}
                        followup_summary = followup_call.get("summary") or {}
                        wire_markers = {}
                        if followup_inventory.get("control_pending") and followup_inventory.get("wire_regions"):
                            page = tool("diag_read_wire_region", {
                                "expected_revision": followup_inventory["revision"],
                                "source": "pending_call", "offset": 0,
                                "limit": min(4096, followup_inventory["wire_regions"][0]["total_bytes"]),
                            })
                            observed = bytes.fromhex(page["hex"])
                            wire_sha256 = page["sha256"]
                            wire_markers = {marker: marker.encode("ascii") in observed for marker in (
                                "DP_GET_CLIENT_TABLE", "DP_GET_CLIENT_TABLE45A", "SAPLCNDP",
                                "ABAP_SOURCE", "FORMAT", "DATABIN", "RFC_QUEUE",
                            )}
                        followup_verbs = []
                        if followup_inventory.get("control_pending") and followup_summary.get("verb_count", 0) > 0:
                            try:
                                followup_operations = tool("diag_read_callback_operations", {
                                    "expected_revision": followup_inventory["revision"],
                                    "start": 0, "limit": 50,
                                })
                                followup_verbs = [operation["verb"] for operation in followup_operations["operations"]]
                            except RuntimeError:
                                pass
                        output["followup_reply_trial"] = {
                            "accepted_next_response": True,
                            "control_pending": followup_inventory.get("control_pending"),
                            "diagnostic": followup_screen.get("diagnostic"),
                            "next_verb_count": followup_summary.get("verb_count"),
                            "next_verbs": followup_verbs,
                            "next_missing_pieces": followup_summary.get("missing_pieces", []),
                            "next_streams": followup_summary.get("streams", []),
                            "next_control_item_bytes": followup_summary.get("control_item_bytes"),
                            "next_wire_regions": followup_inventory.get("wire_regions", []),
                            "next_wire_markers": wire_markers,
                            "next_wire_sha256": wire_sha256 if wire_markers else None,
                            "next_data_provider": followup_call.get("data_provider"),
                            "next_decode_error": followup_call.get("decode_error"),
                            "next_reason": followup_call.get("reason"),
                            "screen_title": followup_screen.get("title"),
                        }
                        output["status"] = "seven-verb callback reply advanced; debugger interaction unvalidated"
                        scalar = tool("diag_read_data_provider_scalar", {
                            "expected_revision": followup_inventory["revision"], "name": "INTREP",
                        })
                        format_row = tool("diag_read_data_provider_row", {
                            "expected_revision": followup_inventory["revision"], "name": "FORMAT", "row": 1,
                        })
                        output["data_provider_reads"] = {
                            "intrep_bytes": scalar["bytes"],
                            "format_row_bytes": format_row["bytes"],
                            "format_row_sha256": hashlib.sha256(bytes.fromhex(format_row["hex"])).hexdigest(),
                        }
                        try:
                            tool("diag_read_data_provider_scalar", {
                                "expected_revision": "stale", "name": "INTREP",
                            })
                        except RuntimeError:
                            output["data_provider_reads"]["stale_revision_rejected"] = True
                        else:
                            raise AssertionError("DataProvider scalar read accepted a stale revision")
                        if sys.argv[3] in ("--try-data-provider-reply", "--try-discovered-replies", "--try-debugger-step", "--try-debugger-breakpoint", "--try-debugger-breakpoint-first", "--try-debugger-line-focus", "--try-debugger-run"):
                            try:
                                provider_screen = respond(followup_inventory, "diag_answer_observed_version_data_provider_research")
                                provider_inventory = tool("diag_list_controls")
                                provider_call = provider_inventory.get("pending_call") or {}
                                provider_summary = provider_call.get("summary") or {}
                                visible_controls = [
                                    {"id": control.get("id"), "kind": control.get("kind"),
                                     "name": control.get("name"), "text": (control.get("text") or "")[:80],
                                     "actions": control.get("actions", [])}
                                    for control in provider_inventory.get("controls", [])
                                    if control.get("kind") not in ("text_fragment",) and
                                    (control.get("text") or control.get("actions"))
                                ][:40]
                                clickable_controls = [
                                    {"id": control.get("id"), "source": control.get("source"),
                                     "kind": control.get("kind"), "text": control.get("text"),
                                     "function": control.get("function"),
                                     "number": control.get("number"),
                                     "actions": control.get("actions", [])}
                                    for control in provider_inventory.get("controls", [])
                                    if "click" in control.get("actions", [])
                                ][:80]
                                output["data_provider_reply_trial"] = {
                                    "accepted_next_response": True,
                                    "control_pending": provider_inventory.get("control_pending"),
                                    "diagnostic": provider_screen.get("diagnostic"),
                                    "next_verb_count": provider_summary.get("verb_count"),
                                    "next_call_kind": provider_call.get("kind"),
                                    "next_data_provider": provider_call.get("data_provider"),
                                    "screen_title": provider_screen.get("title"),
                                    "control_count": len(provider_inventory.get("controls", [])),
                                    "visible_controls": visible_controls,
                                    "clickable_controls": clickable_controls,
                                    "dialog_layers": provider_inventory.get("dialog_layers"),
                                    "limitations": provider_inventory.get("limitations", []),
                                    "coverage": provider_inventory.get("coverage"),
                                    "classic_list": provider_inventory.get("classic_list"),
                                }
                                output["status"] = "GUI version DataProvider reply advanced; debugger interaction unvalidated"
                                if sys.argv[3] in ("--try-debugger-step", "--try-debugger-breakpoint", "--try-debugger-breakpoint-first", "--try-debugger-line-focus", "--try-debugger-run"):
                                    current_line = next((control.get("text") for control in provider_inventory.get("controls", [])
                                                         if control.get("name") == "ABDBG-CURRLINE"), None)
                                    step = next((control for control in provider_inventory.get("controls", [])
                                                 if control.get("source") == "function" and control.get("number") == 5
                                                 and "click" in control.get("actions", [])), None)
                                    if step is None:
                                        output["debugger_step_trial"] = {"attempted": False, "reason": "Single Step function 5 is not advertised as clickable"}
                                    else:
                                        try:
                                            line_control = next((control for control in provider_inventory.get("controls", [])
                                                                 if control.get("name") == "ABDBG-CURRLINE" and
                                                                 "read" in control.get("actions", [])), None)
                                            line_read = tool("diag_read_control", {
                                                "id": line_control["id"], "expected_revision": provider_inventory["revision"],
                                            }) if line_control else None
                                            step_screen = tool("diag_click_control", {
                                                "id": step["id"], "expected_revision": provider_inventory["revision"],
                                            })
                                            step_inventory = tool("diag_list_controls")
                                            next_line = next((control.get("text") for control in step_inventory.get("controls", [])
                                                              if control.get("name") == "ABDBG-CURRLINE"), None)
                                            before_debug_fields = {control.get("name"): control.get("text")
                                                                   for control in provider_inventory.get("controls", [])
                                                                   if (control.get("name") or "").startswith("ABDBG-")}
                                            after_debug_fields = {control.get("name"): control.get("text")
                                                                  for control in step_inventory.get("controls", [])
                                                                  if (control.get("name") or "").startswith("ABDBG-")}
                                            if not next_line or next_line == current_line:
                                                raise AssertionError("Single Step did not move the debugger current line")
                                            if not line_read or line_read.get("text") != current_line:
                                                raise AssertionError("general control read disagrees with the debugger inventory")
                                            output["debugger_step_trial"] = {
                                                "attempted": True, "control_id": step["id"],
                                                "diagnostic": step_screen.get("diagnostic"),
                                                "control_pending": step_inventory.get("control_pending"),
                                                "screen_title": step_inventory.get("title"),
                                                "control_count": len(step_inventory.get("controls", [])),
                                                "current_line_before": current_line,
                                                "current_line_after": next_line,
                                                "current_line_read_matches_inventory": line_read.get("text") == current_line if line_read else None,
                                                "revision_changed": step_inventory.get("revision") != provider_inventory.get("revision"),
                                                "changed_debug_fields": sorted(name for name in before_debug_fields.keys() | after_debug_fields.keys()
                                                                               if before_debug_fields.get(name) != after_debug_fields.get(name)),
                                                "function_5_advertised_after": any(
                                                    control.get("source") == "function" and control.get("number") == 5
                                                    for control in step_inventory.get("controls", [])),
                                                "limitations": step_inventory.get("limitations", []),
                                            }
                                            output["debugger_status_functions"] = [
                                                {"id": control.get("id"), "number": control.get("number"),
                                                 "text": control.get("text"), "actions": control.get("actions", [])}
                                                for control in step_inventory.get("controls", [])
                                                if control.get("source") == "function"
                                            ]
                                            output["status"] = "debugger Single Step moved the current line"
                                            if sys.argv[3] in ("--try-debugger-breakpoint-first", "--try-debugger-line-focus"):
                                                if sys.argv[3] == "--try-debugger-line-focus":
                                                    line_field = next((control for control in step_inventory.get("controls", [])
                                                                       if control.get("name") == "ABDBG-FLINE" and
                                                                       "set_text" in control.get("actions", [])), None)
                                                    if not line_field:
                                                        raise AssertionError("A4H debugger did not advertise an editable source line field")
                                                    focus_screen = tool("diag_set_control_text", {
                                                        "id": line_field["id"],
                                                        "expected_revision": step_inventory["revision"],
                                                        "text": line_field.get("text"),
                                                    })
                                                    focused_inventory = tool("diag_list_controls")
                                                    output["line_focus_trial"] = {
                                                        "control_id": line_field["id"],
                                                        "line_value": line_field.get("text"),
                                                        "diagnostic": focus_screen.get("diagnostic"),
                                                        "revision_changed": focused_inventory.get("revision") != step_inventory.get("revision"),
                                                        "current_line_after": next((control.get("text") for control in focused_inventory.get("controls", [])
                                                                                    if control.get("name") == "ABDBG-CURRLINE"), None),
                                                    }
                                                    step_inventory = focused_inventory
                                                breakpoint_control = next((control for control in step_inventory.get("controls", [])
                                                                           if control.get("source") == "function" and
                                                                           control.get("number") == 16 and
                                                                           "click" in control.get("actions", [])), None)
                                                if not breakpoint_control:
                                                    raise AssertionError("A4H debugger did not advertise clickable breakpoint function 16")
                                                before_marker = next((control.get("text") for control in step_inventory.get("controls", [])
                                                                      if control.get("name") == "ABDBG-BREAKP"), None)
                                                early_screen = tool("diag_click_control", {
                                                    "id": breakpoint_control["id"],
                                                    "expected_revision": step_inventory["revision"],
                                                })
                                                early_inventory = tool("diag_list_controls")
                                                after_marker = next((control.get("text") for control in early_inventory.get("controls", [])
                                                                     if control.get("name") == "ABDBG-BREAKP"), None)
                                                output["early_breakpoint_trial"] = {
                                                    "control_id": breakpoint_control["id"],
                                                    "diagnostic": early_screen.get("diagnostic"),
                                                    "revision_changed": early_inventory.get("revision") != step_inventory.get("revision"),
                                                    "control_count": len(early_inventory.get("controls", [])),
                                                    "marker_before": before_marker,
                                                    "marker_after": after_marker,
                                                    "marker_changed": before_marker != after_marker,
                                                    "limitation": "A success-status prefix and a new revision do not prove a breakpoint was set",
                                                    "current_line_after": next((control.get("text") for control in early_inventory.get("controls", [])
                                                                                if control.get("name") == "ABDBG-CURRLINE"), None),
                                                    "control_pending": early_inventory.get("control_pending"),
                                                    "bulk_only": early_inventory.get("bulk_only"),
                                                    "dialog_layers": early_inventory.get("dialog_layers"),
                                                    "incomplete": early_inventory.get("incomplete"),
                                                    "clickable_count": sum("click" in control.get("actions", [])
                                                                           for control in early_inventory.get("controls", [])),
                                                    "wire_region_sources": [region.get("source") for region in early_inventory.get("wire_regions", [])],
                                                    "screen_title": early_inventory.get("title"),
                                                    "classic_list": early_inventory.get("classic_list"),
                                                    "coverage": early_inventory.get("coverage"),
                                                    "control_kind_counts": {
                                                        kind: sum(control.get("kind") == kind for control in early_inventory.get("controls", []))
                                                        for kind in sorted({control.get("kind") for control in early_inventory.get("controls", [])})
                                                    },
                                                    "visible_controls": [
                                                        {"id": control.get("id"), "name": control.get("name"),
                                                         "kind": control.get("kind"), "text": (control.get("text") or "")[:90],
                                                         "actions": control.get("actions", [])}
                                                        for control in early_inventory.get("controls", [])
                                                        if control.get("name") or control.get("kind") in ("button", "label")
                                                    ][:80],
                                                    "limitations": early_inventory.get("limitations", []),
                                                }
                                                output["status"] = "breakpoint function sent before variable entry; effect unverified"
                                                step_inventory = early_inventory
                                            variable_name = next((control for control in step_inventory.get("controls", [])
                                                                  if control.get("name") == "ABDBG-VNAME1" and
                                                                  "set_text" in control.get("actions", [])), None)
                                            if variable_name:
                                                variable_screen = tool("diag_set_control_text", {
                                                    "id": variable_name["id"],
                                                    "expected_revision": step_inventory["revision"],
                                                    "text": "SY-SUBRC",
                                                })
                                                variable_inventory = tool("diag_list_controls")
                                                value = next((control for control in variable_inventory.get("controls", [])
                                                              if control.get("name") == "ABDBG-V1VALUE"), None)
                                                value_read = tool("diag_read_control", {
                                                    "id": value["id"],
                                                    "expected_revision": variable_inventory["revision"],
                                                }) if value and "read" in value.get("actions", []) else None
                                                output["debugger_variable_trial"] = {
                                                    "input_control_id": variable_name["id"],
                                                    "diagnostic": variable_screen.get("diagnostic"),
                                                    "control_pending": variable_inventory.get("control_pending"),
                                                    "variable_name_after": next((control.get("text") for control in variable_inventory.get("controls", [])
                                                                                 if control.get("name") == "ABDBG-VNAME1"), None),
                                                    "value_inventory": value.get("text") if value else None,
                                                    "value_read": value_read.get("text") if value_read else None,
                                                }
                                                if (output["debugger_variable_trial"]["variable_name_after"] != "SY-SUBRC" or
                                                        value_read is None or value_read.get("text") != value.get("text")):
                                                    raise AssertionError("debugger variable entry or general control readback failed")
                                                output["status"] = "debugger step and variable readback verified"
                                                if sys.argv[3] == "--try-debugger-run":
                                                    if program != "Z_DIAG_MCP_260925R":
                                                        raise AssertionError("debugger Run output check requires the active source-smoke report Z_DIAG_MCP_260925R")
                                                    run_control = next((control for control in variable_inventory.get("controls", [])
                                                                        if control.get("source") == "function"
                                                                        and control.get("text") == "Run (to Cursor)"
                                                                        and "click" in control.get("actions", [])), None)
                                                    if run_control is None:
                                                        raise AssertionError("debugger did not advertise a clickable Run (to Cursor) control")
                                                    try:
                                                        tool("diag_click_control", {
                                                            "id": run_control["id"], "expected_revision": "stale",
                                                        })
                                                    except RuntimeError as error:
                                                        if "screen revision changed" not in str(error):
                                                            raise
                                                    else:
                                                        raise AssertionError("stale debugger Run click was accepted")
                                                    run_screen = tool("diag_click_control", {
                                                        "id": run_control["id"],
                                                        "expected_revision": variable_inventory["revision"],
                                                    })
                                                    run_inventory = tool("diag_list_controls")
                                                    classic = run_inventory.get("classic_list")
                                                    marker = "DIAG_SOURCE_SMOKE_" + program
                                                    marker_observed = False
                                                    if classic:
                                                        lines = tool("diag_read_classic_list_lines", {
                                                            "expected_revision": run_inventory["revision"],
                                                            "start": 0, "limit": min(100, classic["lines"]),
                                                        })
                                                        marker_observed = any(
                                                            marker in run.get("text", "")
                                                            for line in lines.get("lines", [])
                                                            for run in line.get("runs", [])
                                                        )
                                                    output["debugger_run_trial"] = {
                                                        "attempted": True, "control_id": run_control["id"],
                                                        "diagnostic": run_screen.get("diagnostic"),
                                                        "revision_changed": run_inventory["revision"] != variable_inventory["revision"],
                                                        "control_pending": run_inventory.get("control_pending"),
                                                        "classic_list": classic,
                                                        "expected_marker_observed": marker_observed,
                                                        "current_line_after": next((control.get("text")
                                                                                    for control in run_inventory.get("controls", [])
                                                                                    if control.get("name") == "ABDBG-CURRLINE"), None),
                                                        "limitations": run_inventory.get("limitations", []),
                                                    }
                                                    if marker_observed:
                                                        back = next((control for control in run_inventory.get("controls", [])
                                                                     if control.get("source") == "function"
                                                                     and control.get("number") == 3
                                                                     and control.get("text") == "Back"
                                                                     and "click" in control.get("actions", [])), None)
                                                        if back is None:
                                                            raise AssertionError("classic list did not advertise Back after debugger Run")
                                                        returned = tool("diag_click_control", {
                                                            "id": back["id"],
                                                            "expected_revision": run_inventory["revision"],
                                                        })
                                                        if returned.get("control_pending"):
                                                            pending = returned.get("pending_call") or {}
                                                            output["debugger_run_trial"]["back_pending"] = {
                                                                "reply_profile": pending.get("reply_profile"),
                                                                "supported": pending.get("supported"),
                                                                "summary": pending.get("summary"),
                                                            }
                                                            if pending.get("supported") and "respond" in pending.get("actions", []):
                                                                returned = tool("diag_respond_pending_callback", {
                                                                    "expected_revision": returned["revision"],
                                                                })
                                                        if not returned.get("control_pending"):
                                                            program_field = next((control for control in returned.get("controls", [])
                                                                                  if control.get("name") == "RS38M-PROGRAMM"), None)
                                                            output["debugger_run_trial"]["returned_to_se38"] = (
                                                                not returned.get("classic_list")
                                                                and program_field is not None
                                                                and program_field.get("text") == program
                                                            )
                                                    if not marker_observed:
                                                        raise AssertionError("debugger Run did not reach the expected classic-list marker")
                                                    if (output["debugger_run_trial"].get("back_pending", {}).get("reply_profile")
                                                            != "a4h_classic_list_back_object"):
                                                        raise AssertionError("Back did not advertise the validated compact object callback")
                                                    if not output["debugger_run_trial"].get("returned_to_se38"):
                                                        raise AssertionError("Back did not return to SE38 with the active report field")
                                                    display = next((control for control in returned.get("controls", [])
                                                                    if control.get("kind") == "button"
                                                                    and control.get("function") == "=SHOP"
                                                                    and "click" in control.get("actions", [])), None)
                                                    if display is None:
                                                        raise AssertionError("SE38 did not advertise Display after debugger return")
                                                    editor_entry = tool("diag_click_control", {
                                                        "id": display["id"],
                                                        "expected_revision": returned["revision"],
                                                    })
                                                    editor_pending = editor_entry.get("pending_call") or {}
                                                    output["debugger_run_trial"]["editor_revisit"] = {
                                                        "pending": editor_entry.get("control_pending"),
                                                        "reply_profile": editor_pending.get("reply_profile"),
                                                        "supported": editor_pending.get("supported"),
                                                        "summary": editor_pending.get("summary"),
                                                    }
                                                    if editor_entry.get("control_pending"):
                                                        if editor_pending.get("reply_profile") == "a4h_editor_features":
                                                            editor_after = tool("diag_respond_pending_callback", {
                                                                "expected_revision": editor_entry["revision"],
                                                            })
                                                            next_pending = editor_after.get("pending_call") or {}
                                                            output["debugger_run_trial"]["editor_revisit"]["after_reply"] = {
                                                                "control_pending": editor_after.get("control_pending"),
                                                                "reply_profile": next_pending.get("reply_profile"),
                                                                "summary": next_pending.get("summary"),
                                                                "source_id_visible": any(control.get("name") == "SOURCE_ID"
                                                                                         for control in editor_after.get("controls", [])),
                                                                "diagnostic": editor_after.get("diagnostic"),
                                                            }
                                                            if next_pending.get("reply_profile") == "a4h_editor_setup":
                                                                setup_after = tool("diag_respond_pending_callback", {
                                                                    "expected_revision": editor_after["revision"],
                                                                })
                                                                following = setup_after.get("pending_call") or {}
                                                                output["debugger_run_trial"]["editor_revisit"]["after_setup"] = {
                                                                    "control_pending": setup_after.get("control_pending"),
                                                                    "reply_profile": following.get("reply_profile"),
                                                                    "summary": following.get("summary"),
                                                                    "source_id_visible": any(control.get("name") == "SOURCE_ID"
                                                                                             for control in setup_after.get("controls", [])),
                                                                    "diagnostic": setup_after.get("diagnostic"),
                                                                }
                                                                if following.get("reply_profile") == "a4h_editor_no_table":
                                                                    no_table_after = tool("diag_respond_pending_callback", {
                                                                        "expected_revision": setup_after["revision"],
                                                                    })
                                                                    next_call = no_table_after.get("pending_call") or {}
                                                                    output["debugger_run_trial"]["editor_revisit"]["after_no_table"] = {
                                                                        "control_pending": no_table_after.get("control_pending"),
                                                                        "reply_profile": next_call.get("reply_profile"),
                                                                        "summary": next_call.get("summary"),
                                                                        "source_id_visible": any(control.get("name") == "SOURCE_ID"
                                                                                                 for control in no_table_after.get("controls", [])),
                                                                        "diagnostic": no_table_after.get("diagnostic"),
                                                                    }
                                                                    if next_call.get("reply_profile") == "a4h_editor_document":
                                                                        revisited_source = tool("diag_read_report_source", {
                                                                            "program": program,
                                                                        })
                                                                        document_after = tool("diag_respond_pending_callback", {
                                                                            "expected_revision": no_table_after["revision"],
                                                                            "program": program,
                                                                        })
                                                                        editor_control = next((control for control in document_after.get("controls", [])
                                                                                               if control.get("kind") == "editor"
                                                                                               and control.get("name") == program), None)
                                                                        editor_read_matches = False
                                                                        if editor_control:
                                                                            editor_read = tool("diag_read_control", {
                                                                                "id": editor_control["id"],
                                                                                "expected_revision": document_after["revision"],
                                                                            })
                                                                            editor_read_matches = editor_read.get("text") == revisited_source.get("source")
                                                                        output["debugger_run_trial"]["editor_revisit"]["after_document"] = {
                                                                            "control_pending": document_after.get("control_pending"),
                                                                            "editor_visible": editor_control is not None,
                                                                            "editor_read_matches_pending_source": editor_read_matches,
                                                                            "diagnostic": document_after.get("diagnostic"),
                                                                        }
                                                    revisit = output["debugger_run_trial"].get("editor_revisit", {})
                                                    if (revisit.get("reply_profile") != "a4h_editor_features"
                                                            or revisit.get("after_reply", {}).get("reply_profile") != "a4h_editor_setup"
                                                            or revisit.get("after_setup", {}).get("reply_profile") != "a4h_editor_no_table"
                                                            or revisit.get("after_no_table", {}).get("reply_profile") != "a4h_editor_document"
                                                            or revisit.get("after_document", {}).get("control_pending")
                                                            or not revisit.get("after_document", {}).get("editor_read_matches_pending_source")):
                                                        raise AssertionError("editor revisit did not complete through general callback actions")
                                                    output["status"] = "debugger Run, list Back, and editor revisit verified"
                                                if sys.argv[3] in ("--try-debugger-breakpoint-first", "--try-debugger-line-focus"):
                                                    output["status"] += "; breakpoint effect unverified"
                                                if sys.argv[3] == "--try-debugger-breakpoint":
                                                    breakpoint_control = next((control for control in variable_inventory.get("controls", [])
                                                                               if control.get("source") == "function" and
                                                                               control.get("number") == 16 and
                                                                               "click" in control.get("actions", [])), None)
                                                    if not breakpoint_control:
                                                        raise AssertionError("A4H debugger did not advertise clickable breakpoint function 16")
                                                    else:
                                                        breakpoint_screen = tool("diag_click_control", {
                                                            "id": breakpoint_control["id"],
                                                            "expected_revision": variable_inventory["revision"],
                                                        })
                                                        breakpoint_inventory = tool("diag_list_controls")
                                                        prior_debug_fields = {control.get("name"): control.get("text")
                                                                              for control in variable_inventory.get("controls", [])
                                                                              if (control.get("name") or "").startswith("ABDBG-")}
                                                        new_debug_fields = {control.get("name"): control.get("text")
                                                                            for control in breakpoint_inventory.get("controls", [])
                                                                            if (control.get("name") or "").startswith("ABDBG-")}
                                                        output["debugger_breakpoint_trial"] = {
                                                            "attempted": True,
                                                            "control_id": breakpoint_control["id"],
                                                            "control_text": breakpoint_control.get("text"),
                                                            "diagnostic": breakpoint_screen.get("diagnostic"),
                                                            "control_pending": breakpoint_inventory.get("control_pending"),
                                                            "screen_title": breakpoint_inventory.get("title"),
                                                            "control_count": len(breakpoint_inventory.get("controls", [])),
                                                            "dialog_layers": breakpoint_inventory.get("dialog_layers"),
                                                            "revision_changed": breakpoint_inventory.get("revision") != variable_inventory.get("revision"),
                                                            "changed_debug_fields": sorted(name for name in prior_debug_fields.keys() | new_debug_fields.keys()
                                                                                           if prior_debug_fields.get(name) != new_debug_fields.get(name)),
                                                            "breakpoint_field_before": next((control for control in variable_inventory.get("controls", [])
                                                                                             if control.get("name") == "ABDBG-BREAKP"), None),
                                                            "breakpoint_field_after": next((control for control in breakpoint_inventory.get("controls", [])
                                                                                            if control.get("name") == "ABDBG-BREAKP"), None),
                                                            "debugger_field_names": sorted(new_debug_fields),
                                                            "limitations": breakpoint_inventory.get("limitations", []),
                                                        }
                                                        output["status"] = "debugger breakpoint function sent; effect unverified"
                                                        overview = next((control for control in breakpoint_inventory.get("controls", [])
                                                                         if control.get("kind") == "button" and
                                                                         control.get("function") == "=BREK" and
                                                                         "click" in control.get("actions", [])), None)
                                                        if not overview:
                                                            raise AssertionError("A4H debugger did not advertise a clickable Breakpoints button")
                                                        if overview:
                                                            overview_screen = tool("diag_click_control", {
                                                                "id": overview["id"],
                                                                "expected_revision": breakpoint_inventory["revision"],
                                                            })
                                                            overview_inventory = tool("diag_list_controls")
                                                            overview_label = next((control for control in overview_inventory.get("controls", [])
                                                                                   if control.get("kind") == "label" and
                                                                                   control.get("text") == "Breakpoints" and
                                                                                   "read" in control.get("actions", [])), None)
                                                            if (not overview_label or
                                                                    overview_inventory.get("revision") == breakpoint_inventory.get("revision")):
                                                                raise AssertionError("Breakpoints button did not show its view on a new screen revision")
                                                            label_read = tool("diag_read_control", {
                                                                "id": overview_label["id"],
                                                                "expected_revision": overview_inventory["revision"],
                                                            })
                                                            if label_read.get("text") != "Breakpoints":
                                                                raise AssertionError("general control read did not return the Breakpoints view label")
                                                            output["debugger_breakpoints_view"] = {
                                                                "control_id": overview["id"],
                                                                "diagnostic": overview_screen.get("diagnostic"),
                                                                "control_pending": overview_inventory.get("control_pending"),
                                                                "control_count": len(overview_inventory.get("controls", [])),
                                                                "dialog_layers": overview_inventory.get("dialog_layers"),
                                                                "screen_title": overview_inventory.get("title"),
                                                                "label_read_matches_inventory": True,
                                                                "coverage": overview_inventory.get("coverage"),
                                                                "control_kind_counts": {
                                                                    kind: sum(control.get("kind") == kind for control in overview_inventory.get("controls", []))
                                                                    for kind in sorted({control.get("kind") for control in overview_inventory.get("controls", [])})
                                                                },
                                                                "breakpoint_texts": [
                                                                    {"id": control.get("id"), "text": (control.get("text") or "")[:100]}
                                                                    for control in overview_inventory.get("controls", [])
                                                                    if "break" in (control.get("text") or "").lower()
                                                                ][:30],
                                                                "input_fields": [
                                                                    {"id": control.get("id"), "name": control.get("name"),
                                                                     "text": (control.get("text") or "")[:100],
                                                                     "row": control.get("row"), "column": control.get("column"),
                                                                     "actions": control.get("actions", [])}
                                                                    for control in overview_inventory.get("controls", [])
                                                                    if control.get("kind") in ("input", "output")
                                                                ],
                                                                "fields": [
                                                                    {"id": control.get("id"), "name": control.get("name"),
                                                                     "kind": control.get("kind"), "text": (control.get("text") or "")[:80],
                                                                     "actions": control.get("actions", [])}
                                                                    for control in overview_inventory.get("controls", [])
                                                                    if control.get("name") or control.get("kind") == "button"
                                                                ][:60],
                                                                "limitations": overview_inventory.get("limitations", []),
                                                            }
                                                            row_group = next((control for control in overview_inventory.get("controls", [])
                                                                              if control.get("kind") == "positioned_rows" and
                                                                              "read_rows" in control.get("actions", [])), None)
                                                            if not row_group or "click" in row_group.get("actions", []):
                                                                raise AssertionError("repeated debugger source rows were not exposed as read-only geometry")
                                                            row_page = tool("diag_read_dynpro_rows", {
                                                                    "id": row_group["id"],
                                                                    "expected_revision": overview_inventory["revision"],
                                                                    "start": 0,
                                                                    "limit": min(20, row_group["row_count"]),
                                                            })
                                                            if (row_group["row_count"] != 3 or row_group["column_count"] != 3 or
                                                                    len(row_page.get("rows", [])) != 3 or
                                                                    any([cell.get("column") for cell in row.get("cells", [])] != [1, 4, 7]
                                                                        for row in row_page["rows"])):
                                                                raise AssertionError("A4H debugger source row geometry differed from the observed three-by-three layout")
                                                            current_line_cell = row_page["rows"][0]["cells"][2]
                                                            current_line_read = tool("diag_read_control", {
                                                                "id": current_line_cell["id"],
                                                                "expected_revision": overview_inventory["revision"],
                                                            })
                                                            if current_line_read.get("text") != current_line_cell.get("text"):
                                                                raise AssertionError("paged row text differed from the individual control read")
                                                            try:
                                                                tool("diag_read_dynpro_rows", {
                                                                    "id": row_group["id"], "expected_revision": "stale",
                                                                    "start": 0, "limit": 1,
                                                                })
                                                            except RuntimeError:
                                                                stale_rejected = True
                                                            else:
                                                                raise AssertionError("positioned row read accepted a stale revision")
                                                            output["debugger_positioned_rows"] = {
                                                                    "control_id": row_group["id"],
                                                                    "row_count": row_group["row_count"],
                                                                    "column_count": row_group["column_count"],
                                                                    "returned_rows": len(row_page.get("rows", [])),
                                                                    "first_line_read_matches": True,
                                                                    "stale_revision_rejected": stale_rejected,
                                                                    "rows": [
                                                                        {"row": row.get("row"), "cells": [
                                                                            {"id": cell.get("id"), "column": cell.get("column"),
                                                                             "text": (cell.get("text") or "")[:100],
                                                                             "redacted": cell.get("redacted", False)}
                                                                            for cell in row.get("cells", [])]}
                                                                        for row in row_page.get("rows", [])
                                                                    ],
                                                                    "limitation": row_page.get("limitation"),
                                                            }
                                                            output["status"] = "Breakpoints view opened; breakpoint toggle effect unverified"
                                        except RuntimeError as exc:
                                            output["debugger_step_trial"] = {"attempted": True, "error": str(exc)[:500]}
                                if discovered:
                                    try:
                                        tool("diag_respond_pending_callback", {
                                            "expected_revision": provider_inventory["revision"],
                                        })
                                    except RuntimeError:
                                        output["discovered_no_pending_rejected"] = True
                                    else:
                                        raise AssertionError("callback responder ran with no pending callback")
                            except RuntimeError as exc:
                                output["data_provider_reply_trial"] = {
                                    "accepted_next_response": False, "error": str(exc)[:500],
                                }
                                output["status"] = "GUI version DataProvider reply did not establish acceptance"
                    except RuntimeError as exc:
                        output["followup_reply_trial"] = {
                            "accepted_next_response": False, "error": str(exc)[:500],
                        }
                        output["status"] = "seven-verb callback reply did not establish acceptance"
            except RuntimeError as exc:
                output["version_reply_trial"] = {
                    "accepted_next_response": False, "error": str(exc)[:500],
                }
                output["status"] = "GUI version reply did not establish acceptance"
        print(json.dumps(output, sort_keys=True))
    finally:
        process.terminate()
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


if __name__ == "__main__":
    main()
