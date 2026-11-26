"""Headless A4H control smoke test. Requires SAP_DIAG_USER/PASSWORD in env.

Run with: python scripts/diag-headless-controls-smoke.py PATH_TO_SERVER
The output is a small, reproducible result summary; no DIAG frames or secrets
are written. The SE09 request description is edited in an unsaved dialog.
Validated grid callbacks are answered through the inventory's general action.
"""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("usage: diag-headless-controls-smoke.py PATH_TO_SERVER")
    for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD"):
        if not os.environ.get(name):
            raise SystemExit(f"{name} is required in the process environment")
    server = Path(sys.argv[1]).resolve(strict=True)
    process = subprocess.Popen(
        [str(server)], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, text=True, env=os.environ.copy(),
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
            raise RuntimeError("MCP server closed without a response")
        reply = json.loads(line)
        if "error" in reply or reply.get("result", {}).get("isError"):
            detail = reply.get("error") or reply["result"].get("content")
            raise RuntimeError(f"MCP {method} failed: {detail}")
        return reply["result"].get("structuredContent", reply["result"])

    def tool(name: str, args: dict | None = None) -> dict:
        return rpc("tools/call", {"name": name, "arguments": args or {}})

    def named(snapshot: dict, name: str) -> dict:
        return next(control for control in snapshot["controls"]
                    if control.get("name") == name)

    answered_profiles = []

    def respond_pending(expected_profile: str) -> dict:
        inventory = tool("diag_list_controls")
        pending = inventory.get("pending_call") or {}
        if (not pending.get("supported") or pending.get("actions") != ["respond"]
                or pending.get("reply_profile") != expected_profile):
            raise AssertionError(
                f"expected discovered {expected_profile} callback action, got {pending}"
            )
        answered_profiles.append(expected_profile)
        return tool("diag_respond_pending_callback", {
            "expected_revision": inventory["revision"],
        })

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-controls-smoke", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()
        tool("diag_open_session")
        logon_controls = tool("diag_list_controls")
        password_control = named(logon_controls, "RSYST-BCODE")
        if (not password_control.get("redacted") or password_control.get("text")
                or "read_wire" in password_control["actions"]):
            raise AssertionError("live logon password atom was not redacted")
        tool("diag_logon")
        respond_pending("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE09"})
        respond_pending("a4h_frontend_property")
        inventory = tool("diag_list_controls")
        submenu_entries = [control for control in inventory["controls"]
                           if control.get("source") == "menu_tree"]
        menu_tree_only_functions = [control for control in inventory["controls"]
                                    if control.get("source") == "function"
                                    and "only in the menu tree" in control.get("limitation", "")]
        if (not submenu_entries
                or any("read" not in control.get("actions", []) or not control.get("limitation")
                       for control in submenu_entries)):
            raise AssertionError("SE09 submenu wire entries were not safely inventoried")
        clickable_submenu_entries = [control for control in submenu_entries
                                     if "click" in control["actions"]]
        if not clickable_submenu_entries:
            raise AssertionError("SE09 enabled nested menu leaves were not advertised")
        controls_by_id = {control["id"]: control for control in inventory["controls"]}
        hierarchy_entries = [control for control in submenu_entries
                             if control.get("parent_id") and control.get("menu_path")]
        if (not hierarchy_entries
                or not any(len(control["menu_path"]) == 4 for control in hierarchy_entries)
                or any(control["parent_id"] not in controls_by_id
                       or control["menu_path"][:-1]
                       != controls_by_id[control["parent_id"]].get("menu_path")
                       for control in hierarchy_entries)):
            raise AssertionError("SE09 repeated menu positions did not form a readable hierarchy")
        submenu_readback = tool("diag_read_control", {
            "id": submenu_entries[0]["id"], "expected_revision": inventory["revision"],
        })
        if submenu_readback != submenu_entries[0]:
            raise AssertionError("SE09 submenu readback differed from the inventory")
        menu_tree_region = next((region for region in inventory["wire_regions"]
                                 if region["source"] == "mnuentry_02"), None)
        if menu_tree_region is None:
            raise AssertionError("SE09 submenu wire region is unavailable")
        menu_tree_page = tool("diag_read_wire_region", {
            "expected_revision": inventory["revision"], "source": "mnuentry_02",
            "offset": 0, "limit": min(menu_tree_region["total_bytes"], 64),
        })
        if (menu_tree_page["total_bytes"] != menu_tree_region["total_bytes"]
                or len(menu_tree_page["hex"]) != 2 * min(menu_tree_region["total_bytes"], 64)):
            raise AssertionError("SE09 submenu wire page did not match its region")
        first_submenu = submenu_entries[0]
        if (first_submenu.get("wire_source") != "mnuentry_02"
                or first_submenu.get("wire_offset", -1) < 0
                or not 20 <= first_submenu.get("wire_bytes", 0) <= 4096):
            raise AssertionError("SE09 submenu entry has no bounded wire span")
        submenu_wire = tool("diag_read_wire_region", {
            "expected_revision": inventory["revision"],
            "source": first_submenu["wire_source"],
            "offset": first_submenu["wire_offset"],
            "limit": first_submenu["wire_bytes"],
        })
        submenu_raw = bytes.fromhex(submenu_wire["hex"])
        if (len(submenu_raw) != first_submenu["wire_bytes"]
                or int.from_bytes(submenu_raw[:2], "big") != first_submenu["wire_bytes"]):
            raise AssertionError("SE09 submenu wire span did not match its entry length")
        try:
            tool("diag_send_okcode", {"code": "=REFR", "expected_revision": "stale"})
        except RuntimeError as error:
            if "screen revision changed" not in str(error):
                raise
        else:
            raise AssertionError("stale revision was accepted for an OK-code")
        if tool("diag_list_controls")["revision"] != inventory["revision"]:
            raise AssertionError("rejected OK-code changed the current screen")
        refresh = next(control for control in inventory["controls"]
                       if control.get("kind") == "button"
                       and control.get("function") == "=REFR"
                       and "click" in control["actions"])
        inventory = tool("diag_submit_controls", {
            "expected_revision": inventory["revision"], "action_id": refresh["id"],
        })
        tool("diag_close_session")
        tool("diag_open_session")
        tool("diag_logon")
        respond_pending("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE09"})
        respond_pending("a4h_frontend_property")
        inventory = tool("diag_list_controls")
        menu = next(control for control in inventory["controls"]
                    if control.get("menu") == "Request/Task"
                    and control.get("item") == "Create...")
        popup = tool("diag_click_control", {
            "id": menu["id"], "expected_revision": inventory["revision"],
        })
        if popup["dialog_layers"] < 2:
            raise AssertionError("SE09 Create dialog did not expose stacked dynpros")
        if any("click" in control["actions"] or "set_text" in control["actions"]
               for control in popup["controls"]
               if control["source"] == "dynpro"
               and control.get("layer", 0) < popup["active_layer"]):
            raise AssertionError("background dynpro remained actionable under modal dialog")
        radio = named(popup, "KO042-REQ_CONS_K")
        pending = tool("diag_click_control", {
            "id": radio["id"], "expected_revision": popup["revision"],
        })
        if not pending["control_pending"]:
            raise AssertionError("expected a Control Framework callback")
        region = next(region for region in pending["wire_regions"]
                      if region["source"] == "pending_call")
        wire = tool("diag_read_wire_region", {
            "expected_revision": pending["revision"],
            "source": "pending_call", "offset": 0, "limit": 64,
        })
        if wire["total_bytes"] != region["total_bytes"] or len(wire["hex"]) != 128:
            raise AssertionError("bounded pending wire read did not match the inventory")
        details = respond_pending("a4h_transport_create_object")
        description = named(details, "KO013-AS4TEXT")
        project = named(details, "KO013-PROJECT")
        marker = "DIAG headless unsaved control smoke"
        project_marker = "DIAGMCP"
        edited = tool("diag_submit_controls", {
            "expected_revision": details["revision"],
            "fields": {description["id"]: marker, project["id"]: project_marker},
        })
        observed = named(edited, "KO013-AS4TEXT")
        observed_project = named(edited, "KO013-PROJECT")
        if (observed.get("text") != marker or observed_project.get("text") != project_marker
                or edited["control_pending"]):
            raise AssertionError("submitted fields were not visible on the next dynpro")
        status_regions = [region for region in edited["wire_regions"]
                          if region["source"].startswith("mnuentry_")]
        if not status_regions:
            raise AssertionError("modal GUI-status wire data was not inventoried")
        status_region = status_regions[0]
        status_page = tool("diag_read_wire_region", {
            "expected_revision": edited["revision"], "source": status_region["source"],
            "offset": 0, "limit": min(64, status_region["total_bytes"]),
        })
        if (status_page["total_bytes"] != status_region["total_bytes"]
                or len(status_page["hex"]) != 2 * min(64, status_region["total_bytes"])):
            raise AssertionError("bounded modal GUI-status read differed from inventory")
        atom_page = tool("diag_read_control_wire", {
            "id": observed["id"], "expected_revision": edited["revision"],
            "offset": 0, "limit": 4096,
        })
        if (atom_page["total_bytes"] != observed["wire_bytes"]
                or atom_page["parser_status"] != "confirmed"
                or marker.encode("ascii") not in bytes.fromhex(atom_page["hex"])):
            raise AssertionError("dynpro atom wire page did not match live A4H field state")
        cancel = next(control for control in edited["controls"]
                      if control.get("source") == "function"
                      and control.get("number") == 12
                      and control.get("text") == "Cancel")
        if "click" not in cancel["actions"]:
            raise AssertionError("native-validated modal Cancel was not actionable")
        first_cancel = tool("diag_click_control", {
            "id": cancel["id"], "expected_revision": edited["revision"],
        })
        if first_cancel["dialog_layers"] != edited["dialog_layers"] - 1:
            raise AssertionError("Cancel did not close the active details dialog")
        cancel = next(control for control in first_cancel["controls"]
                      if control.get("source") == "function"
                      and control.get("number") == 12
                      and "click" in control["actions"])
        second_cancel = tool("diag_click_control", {
            "id": cancel["id"], "expected_revision": first_cancel["revision"],
        })
        if second_cancel["dialog_layers"] != 1:
            raise AssertionError("Cancel did not close the remaining modal dialog")
        tool("diag_close_session")
        tool("diag_open_session")
        tool("diag_logon")
        respond_pending("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE09"})
        respond_pending("a4h_frontend_property")
        transport_menu_inventory = tool("diag_list_controls")
        transport_menu = next(control for control in transport_menu_inventory["controls"]
                              if control.get("menu") == "Request/Task"
                              and control.get("item") == "Display Selection")
        if "click" not in transport_menu["actions"]:
            raise AssertionError("SE09 Display Selection menu was not actionable")
        tool("diag_click_control", {
            "id": transport_menu["id"],
            "expected_revision": transport_menu_inventory["revision"],
        })
        transport_pending = tool("diag_list_controls")
        if not transport_pending.get("control_pending"):
            raise AssertionError("SE09 Display Selection did not reach its frontend callback")
        if ((transport_pending.get("pending_call") or {}).get("reply_profile")
                != "a4h_transport_display_object"):
            raise AssertionError("SE09 callback was not routed to its accepted compact reply")
        listed = respond_pending("a4h_transport_display_object")
        if not listed.get("bulk_only") or listed.get("control_pending"):
            raise AssertionError("SE09 bulk reply did not reach its no-dynpro completion")
        if any(region["source"].startswith("mnuentry_") for region in listed["wire_regions"]):
            raise AssertionError("stale GUI status was offered after bulk-only completion")
        try:
            tool("diag_read_wire_region", {
                "expected_revision": listed["revision"], "source": "mnuentry_04",
                "offset": 0, "limit": 1,
            })
        except RuntimeError as error:
            if "previous GUI status is stale" not in str(error):
                raise
        else:
            raise AssertionError("stale GUI-status bytes were readable after bulk completion")
        if any("click" in control.get("actions", []) or "set_text" in control.get("actions", [])
               for control in listed["controls"]):
            raise AssertionError("stale dynpro actions remained after SE09 bulk completion")
        candidate = listed.get("wire_record_candidate")
        if not candidate or candidate.get("phase_known") or candidate.get("groups", 0) < 5:
            raise AssertionError("SE09 bulk did not retain its unphased structural groups")
        profiles = candidate.get("field_profiles") or []
        if (len(profiles) != candidate["fields_per_group"]
                or any(profile["digits"] + profile["identifiers"] + profile["text"]
                       != candidate["groups"] for profile in profiles)
                or [profile["offset_bytes"] for profile in profiles]
                != sorted(profile["offset_bytes"] for profile in profiles)):
            raise AssertionError("SE09 structural field profiles did not cover each group")
        candidate_control = next((control for control in listed["controls"]
                                  if control["id"] == candidate["id"]), None)
        if (not candidate_control or candidate_control.get("source") != "wire_record"
                or candidate_control.get("state") != "structural_only"
                or candidate_control.get("actions") != ["read", "read_rows"]
                or not candidate_control.get("limitation")):
            raise AssertionError("SE09 wire groups were not exposed as a limited read-only control")
        candidate_readback = tool("diag_read_control", {
            "id": candidate["id"], "expected_revision": listed["revision"],
        })
        if candidate_readback != candidate_control:
            raise AssertionError("SE09 wire group control readback differed from inventory")
        groups = tool("diag_read_wire_record_groups", {
            "id": candidate["id"], "expected_revision": listed["revision"],
            "start": 0, "limit": 1,
        })
        if len(groups["groups"]) != 1 or len(groups["groups"][0]) != candidate["fields_per_group"]:
            raise AssertionError("SE09 structural group page did not match its inventory")
        bulk = next(region for region in listed["wire_regions"]
                    if region["source"] == "bulk")
        bulk_page = tool("diag_read_wire_region", {
            "expected_revision": listed["revision"],
            "source": "bulk", "offset": 0, "limit": 64,
        })
        if bulk_page["total_bytes"] != bulk["total_bytes"] or len(bulk_page["hex"]) != 128:
            raise AssertionError("bounded bulk wire read did not match the inventory")
        tool("diag_close_session")
        tool("diag_open_session")
        tool("diag_logon")
        respond_pending("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE38"})
        respond_pending("a4h_frontend_property")
        report_entry = tool("diag_list_controls")
        program_input = named(report_entry, "RS38M-PROGRAMM")
        wire_program = f"Z_DIAG_WIRE_{os.getpid():X}"
        pending_name = tool("diag_set_control_text", {
            "id": program_input["id"], "expected_revision": report_entry["revision"],
            "text": wire_program,
        })
        if not pending_name["control_pending"]:
            raise AssertionError("new report name did not reach its frontend callback")
        respond_pending("a4h_frontend_create_object")
        tool("diag_send_okcode", {"code": "=NEW"})
        attributes = tool("diag_list_controls")
        dropdowns = [control for control in attributes["controls"]
                     if control.get("kind") == "dropdown"]
        if not dropdowns:
            raise AssertionError("Program Attributes exposed no dropdown atoms")
        for dropdown in dropdowns:
            page = tool("diag_read_control_wire", {
                "id": dropdown["id"], "expected_revision": attributes["revision"],
                "offset": 0, "limit": 4096,
            })
            if (dropdown.get("parser_status") != "raw"
                    or not dropdown.get("limitation")
                    or page["total_bytes"] != dropdown["wire_bytes"]
                    or len(bytes.fromhex(page["hex"])) != page["total_bytes"]):
                raise AssertionError("undecoded dropdown did not expose bounded wire evidence")
        if [control.get("name") for control in dropdowns
                if "select_key" in control["actions"]] != ["TRDIR-SUBC"]:
            raise AssertionError("unvalidated A4H dropdown selection events were advertised")
        program_type = named(attributes, "TRDIR-SUBC")
        selected_type = tool("diag_select_control_key", {
            "id": program_type["id"], "expected_revision": attributes["revision"],
            "key": "1",
        })
        selected_type_control = next((control for control in selected_type["controls"]
                                      if control.get("name") == "TRDIR-SUBC"), None)
        if (selected_type.get("control_pending") or not selected_type_control
                or selected_type_control.get("state") != "selected"
                or selected_type_control.get("selected_key") != "1"):
            raise AssertionError("A4H did not accept and redraw the selected dropdown key")
        dropdown_selection_observed = {
            "control_pending": selected_type.get("control_pending"),
            "state": selected_type_control.get("state") if selected_type_control else None,
            "selected_key": selected_type_control.get("selected_key") if selected_type_control else None,
            "screen_diagnostic": selected_type.get("diagnostic"),
        }
        tool("diag_close_session")
        source = tool("diag_read_report_source_direct", {"program": "RSPARAM"})
        if source.get("program") != "RSPARAM" or len(source.get("source", "")) < 100:
            raise AssertionError("read-only SE38 source flow regressed")
        tool("diag_open_session")
        tool("diag_logon")
        respond_pending("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE38"})
        respond_pending("a4h_frontend_property")
        tool("diag_send_okcode", {
            "code": "=STRT", "fields": {"RS38M-PROGRAMM": "RSPARAM"},
        })
        tool("diag_send_okcode", {"code": "=ONLI"})
        report_probe = tool("diag_list_controls")
        grid_setup_accepted = False
        grid_data_accepted = False
        client_table_trace_match = False
        client_table_reply_accepted = False
        next_grid_callback_matches_native = False
        grid_followup_reply_accepted = False
        registry_reply_accepted = False
        properties_reply_accepted = False
        rendered_grid_readable = False
        pending_result_descriptors = 0
        pending_distinct_handle_slots = 0
        if report_probe["control_pending"]:
            first_verbs = report_probe["pending_call"]["summary"]["verb_count"]
            if first_verbs != 50:
                raise AssertionError("pending grid callback does not match the observed A4H shape")
            operations = tool("diag_read_callback_operations", {
                "expected_revision": report_probe["revision"], "start": 0,
                "limit": 50,
            })
            if operations["total"] != first_verbs or not any(
                    operation["verb"] == "GetGuiFeatures"
                    for operation in operations["operations"]):
                raise AssertionError("pending callback operations did not match A4H wire structure")
            respond_pending("a4h_grid_setup")
            report_probe = tool("diag_list_controls")
            grid_setup_accepted = True
            if report_probe["control_pending"]:
                report_status = "blocked_by_next_callback"
                pending_verbs = report_probe["pending_call"]["summary"]["verb_count"]
                if pending_verbs <= first_verbs:
                    raise AssertionError("grid setup reply did not advance the A4H callback sequence")
                pending_summary = report_probe["pending_call"]["summary"]
                if (pending_summary["result_slots"] != pending_summary["native_a4h_result_type_descriptors"]
                        or pending_summary.get("unknown_result_type_verbs")):
                    raise AssertionError("pending callback has result types absent from native A4H evidence")
                handle_plan = tool("diag_probe_callback_handle_plan_research", {
                    "expected_revision": report_probe["revision"],
                })
                if (handle_plan["result_descriptors"] != pending_summary["result_slots"]
                        or handle_plan["predicted_handle_results"]
                        != handle_plan["distinct_type_9_value_slots"]
                        or handle_plan["derived_save_data_url_results"] != 1
                        or handle_plan["derived_row_height_results"] != 1
                        or not handle_plan["logical_result_pool_ready"]
                        or handle_plan["logical_result_slots"] != 22):
                    raise AssertionError("read-only frontend result plan did not cover observed value slots: "
                                         f"ready={handle_plan['logical_result_pool_ready']} "
                                         f"slots={handle_plan['logical_result_slots']} "
                                         f"url={handle_plan['derived_save_data_url_results']} "
                                         f"row_height={handle_plan['derived_row_height_results']} "
                                         f"unmodeled={handle_plan.get('unmodeled_result_slots', [])} "
                                         f"refs={handle_plan.get('unmodeled_result_references', [])} "
                                         f"reason={handle_plan.get('logical_result_limitation', '')}")
                pending_result_descriptors = pending_summary["result_slots"]
                pending_distinct_handle_slots = handle_plan["distinct_type_9_value_slots"]
                last_page = tool("diag_read_callback_operations", {
                    "expected_revision": report_probe["revision"],
                    "start": pending_verbs - 5, "limit": 5,
                })
                if last_page["total"] != pending_verbs or len(last_page["operations"]) != 5:
                    raise AssertionError("next callback verb page was not readable")
                last_operation = last_page["operations"][-1]
                if not last_operation["parameters"]:
                    raise AssertionError("last pending operation had no VARS reference to verify")
                parameter = last_operation["parameters"][0]
                value = tool("diag_read_callback_parameter", {
                    "expected_revision": report_probe["revision"],
                    "operation": last_operation["index"], "parameter": 0,
                })
                if (value["operation"] != last_operation["index"]
                        or value["name"] != parameter["name"]
                        or value["value_slot"] != parameter["value_slot"]
                        or value["descriptor_index"] != parameter["descriptor_index"]
                        or len(value["descriptor_hex"]) != 88
                        or len(value["value_record_hex"]) != 674):
                    raise AssertionError("callback parameter did not preserve its descriptor/VARS binding")
                streams = report_probe["pending_call"]["summary"]["streams"]
                queue_index = next((index for index, stream in enumerate(streams)
                                    if stream.get("table") == "RFC_QUEUE"), None)
                if queue_index is None:
                    raise AssertionError("live callback did not expose its RFC_QUEUE table")
                queue = tool("diag_read_callback_stream", {
                    "expected_revision": report_probe["revision"],
                    "stream": queue_index, "offset": 0, "limit": 64,
                })
                if (queue["table"] != "RFC_QUEUE" or queue["role"] != "rfc_queue"
                        or queue["total_bytes"] != streams[queue_index]["plain_bytes"]
                        or len(queue["hex"]) != 128):
                    raise AssertionError("decompressed RFC_QUEUE page did not match callback inventory")
                queue_objects = tool("diag_list_callback_queue_objects", {
                    "expected_revision": report_probe["revision"],
                    "start": 0, "limit": 50,
                })
                if queue_objects["total"] != 10 or len(queue_objects["objects"]) != 10 or not all(
                    item["sap_r3_reference_count"] == 1
                    and item["sap_r3_reference"].startswith("SAPR3://")
                    and len(item["referenced_by"]) == 1
                    and item["referenced_by"][0]["verb"] == "SetDataFromUrl"
                    and item["referenced_by"][0]["parameter"] == "#3"
                    for item in queue_objects["objects"]
                ):
                    raise AssertionError("A4H RFC_QUEUE objects did not link uniquely to their URL inputs")
                first_object = tool("diag_read_callback_queue_object", {
                    "expected_revision": report_probe["revision"],
                    "object": 0, "offset": 0, "limit": 64,
                })
                if (first_object["total_bytes"] != queue_objects["objects"][0]["row_count"] * 1785
                        or len(first_object["hex"]) != 128):
                    raise AssertionError("joined queue payload page did not match the observed row framing")
                grids = tool("diag_list_callback_grids", {
                    "expected_revision": report_probe["revision"],
                })
                if len(grids["grids"]) != 1:
                    raise AssertionError("A4H callback did not yield one validated grid preview")
                grid = grids["grids"][0]
                if ([column["name"] for column in grid["columns"]] != [
                    "NAME", "USER_VALUE", "DEFAULT_VALUE", "DEFAULT_USUBS_VALUE", "DESCR"
                ] or grid["catalog_record_bytes"] != 576 or grid["cell_slot_bytes"] != 192
                        or grid["complete_rows"] != 136 or grid["total_rows"] != 137
                        or grid["partial_trailing_cells"] != 2):
                    raise AssertionError("A4H grid catalog or adaptive row geometry changed")
                grid_rows = tool("diag_read_callback_grid_rows", {
                    "expected_revision": report_probe["revision"],
                    "grid": grid["index"], "start": 0, "limit": 3,
                })
                first_three = [[cell.get("text", "") for cell in row["cells"]]
                               for row in grid_rows["rows"]]
                if (first_three[0][:4] != ["Autostart", "", "0", "0"]
                        or first_three[1][:4] != ["CPU_CORES", "", "8", "8"]
                        or first_three[2][0] != "DIR_ATRA"
                        or first_three[2][1] != first_three[2][2]
                        or not all(row["complete"] for row in grid_rows["rows"])):
                    raise AssertionError("headless grid cells did not match the native GUI A4H rows")
                partial_row = tool("diag_read_callback_grid_rows", {
                    "expected_revision": report_probe["revision"],
                    "grid": grid["index"], "start": grid["total_rows"] - 1, "limit": 1,
                })["rows"][0]
                if (partial_row["complete"] or sum(cell.get("missing", False)
                    for cell in partial_row["cells"]) != 3):
                    raise AssertionError("trailing partial grid row was represented as complete")
                all_rows = []
                for start in range(0, grid["total_rows"], 20):
                    page = tool("diag_read_callback_grid_rows", {
                        "expected_revision": report_probe["revision"],
                        "grid": grid["index"], "start": start, "limit": 20,
                    })
                    if (page["total"] != grid["total_rows"] or page["start"] != start
                            or page["has_more"] != (start + len(page["rows"]) < grid["total_rows"])):
                        raise AssertionError("pending grid pagination changed during the live read")
                    all_rows.extend(page["rows"])
                if (len(all_rows) != grid["total_rows"] or
                        any(row["row_number"] != index + 1 or len(row["cells"]) != 5 or
                            row["complete"] != (index < grid["complete_rows"])
                            for index, row in enumerate(all_rows))):
                    raise AssertionError("paged grid rows lost their wire order or completeness")
                unsupported_cells = sum(
                    not cell["text_supported"] for row in all_rows for cell in row["cells"]
                    if not cell.get("missing", False)
                )
                respond_pending("a4h_grid_data")
                next_screen = tool("diag_list_controls")
                next_summary = next_screen.get("pending_call", {}).get("summary", {})
                if (next_screen.get("classic_list") or not next_screen.get("control_pending")
                        or next_summary.get("verb_count") != 0
                        or next_summary.get("control_item_bytes") != 1698
                        or len(next_summary.get("streams", [])) != 1
                        or next_summary["streams"][0].get("plain_bytes") != 320):
                    raise AssertionError("grid data reply did not reach the native A4H client-table callback")
                client_table = tool("diag_read_callback_stream", {
                    "expected_revision": next_screen["revision"],
                    "stream": 0, "offset": 0, "limit": 320,
                })
                if hashlib.sha256(bytes.fromhex(client_table["hex"])).hexdigest()[:12] != "9765d52f9d04":
                    raise AssertionError("next headless callback differs from the native A4H trace")
                grid_data_accepted = True
                client_table_trace_match = True
                respond_pending("a4h_grid_client_table")
                followup = tool("diag_list_controls")
                followup_summary = followup.get("pending_call", {}).get("summary", {})
                if (followup.get("classic_list") or not followup.get("control_pending")
                        or followup_summary.get("verb_count") != 17
                        or followup_summary.get("control_item_bytes") != 3318
                        or [stream["plain_bytes"] for stream in followup_summary.get("streams", [])]
                        != [1628, 7412, 14154, 901]):
                    raise AssertionError("client-table reply did not reach the native A4H 17-verb follow-up")
                followup_params = tool("diag_read_callback_stream", {
                    "expected_revision": followup["revision"],
                    "stream": 0, "offset": 0, "limit": 1628,
                })
                if hashlib.sha256(bytes.fromhex(followup_params["hex"])).hexdigest()[:12] != "120aaed07e5c":
                    raise AssertionError("headless 17-verb follow-up differs from the native A4H trace")
                client_table_reply_accepted = True
                next_grid_callback_matches_native = True
                followup_plan = tool("diag_probe_callback_handle_plan_research", {
                    "expected_revision": followup["revision"],
                })
                if (not followup_plan["logical_result_pool_ready"]
                        or followup_plan["logical_result_slots"] != 4
                        or followup_plan["derived_current_cell_results"] != 2):
                    raise AssertionError("native-validated current-cell results are incomplete")
                respond_pending("a4h_grid_followup")
                registry_call = tool("diag_list_controls")
                registry_summary = registry_call.get("pending_call", {}).get("summary", {})
                if (not registry_call.get("control_pending")
                        or registry_summary.get("control_item_bytes") != 2288
                        or registry_summary.get("verb_count") != 5
                        or [stream["plain_bytes"] for stream in registry_summary.get("streams", [])]
                        != [836, 8088, 265]):
                    raise AssertionError("grid follow-up did not reach native-matching registry callback")
                registry_params = tool("diag_read_callback_stream", {
                    "expected_revision": registry_call["revision"],
                    "stream": 0, "offset": 0, "limit": 836,
                })
                if hashlib.sha256(bytes.fromhex(registry_params["hex"])).hexdigest()[:12] != "8399cc2a88e0":
                    raise AssertionError("headless registry callback differs from native A4H trace")
                grid_followup_reply_accepted = True
                respond_pending("a4h_grid_registry")
                property_call = tool("diag_list_controls")
                property_summary = property_call.get("pending_call", {}).get("summary", {})
                if (not property_call.get("control_pending")
                        or property_summary.get("control_item_bytes") != 2032
                        or property_summary.get("verb_count") != 5
                        or property_summary.get("verbs") != [{"count": 5, "name": "SetProperty"}]
                        or [stream["plain_bytes"] for stream in property_summary.get("streams", [])]
                        != [660, 6740, 265]):
                    raise AssertionError("registry reply did not reach native-matching property callback")
                property_params = tool("diag_read_callback_stream", {
                    "expected_revision": property_call["revision"],
                    "stream": 0, "offset": 0, "limit": 660,
                })
                if hashlib.sha256(bytes.fromhex(property_params["hex"])).hexdigest()[:12] != "854783ddf5cc":
                    raise AssertionError("headless property callback differs from native A4H trace")
                registry_reply_accepted = True
                respond_pending("a4h_grid_properties")
                rendered = tool("diag_list_controls")
                grid_control = next((control for control in rendered["controls"]
                                     if control.get("kind") == "grid"
                                     and control.get("source") == "control_framework"), None)
                if (rendered.get("control_pending") or rendered.get("classic_list")
                        or not grid_control or rendered.get("grid", {}).get("total_rows") != 137
                        or grid_control.get("row_count") != 137
                        or grid_control.get("column_count") != 5
                        or "read_rows" not in grid_control["actions"]):
                    raise AssertionError("A4H did not expose the rendered grid as a readable control")
                if any("click" in control["actions"] for control in rendered["controls"]
                       if control.get("source") in ("function", "menu")):
                    raise AssertionError("unvalidated grid status event was advertised as clickable")
                rendered_rows = tool("diag_read_grid_rows", {
                    "id": grid_control["id"], "expected_revision": rendered["revision"],
                    "start": 0, "limit": 3,
                })
                if (rendered_rows["total"] != 137
                        or rendered_rows["rows"][0]["cells"][0]["text"] != "Autostart"
                        or rendered_rows["rows"][1]["cells"][0]["text"] != "CPU_CORES"):
                    raise AssertionError("retained grid rows changed after the accepted callback sequence")
                properties_reply_accepted = True
                rendered_grid_readable = True
                report_status = "grid_readable_actions_unvalidated"
            else:
                report_status = "screen_returned"
                pending_verbs = 0
        elif report_probe.get("classic_list"):
            report_status = "classic_list_readable"
            first_verbs = pending_verbs = 0
            tool("diag_read_classic_list_lines", {
                "expected_revision": report_probe["revision"], "start": 0, "limit": 1,
            })
        else:
            raise AssertionError("report execution produced neither a list nor a callback")
        print(json.dumps({
            "scenario": "A4H generic controls and ALV callback boundary",
            "headless_checks_passed": True,
            "menu_click": True,
            "unresolved_submenu_entries": len(submenu_entries),
            "submenu_hierarchy_entries": len(hierarchy_entries),
            "clickable_submenu_entries": len(clickable_submenu_entries),
            "menu_tree_only_functions": len(menu_tree_only_functions),
            "submenu_readback_and_wire": True,
            "popup_dynpro_groups": sorted({control["id"].split(":")[1]
                                           for control in popup["controls"]
                                           if control["source"] == "dynpro"}),
            "modal_background_blocked": True,
            "modal_cancel": True,
            "modal_status_wire_read": True,
            "transport_save_advertised": any(
                (control.get("function") == "=SAVE" or control.get("text") == "Save")
                and "click" in control["actions"] for control in edited["controls"]),
            "radio_click": True,
            "pending_callback_reported": True,
            "pending_wire_read": True,
            "bulk_wire_read": True,
            "transport_pending_title": transport_pending.get("title"),
            "transport_pending_profile": (transport_pending.get("pending_call") or {}).get("reply_profile"),
            "transport_pending_verbs": (transport_pending.get("pending_call") or {}).get("summary", {}).get("verb_count"),
            "transport_wire_candidate": {
                key: candidate.get(key) for key in
                ("groups", "fields_per_group", "stride_bytes", "phase_known", "field_profiles")},
            "transport_compact_request_shape": {
                key: (transport_pending.get("pending_call") or {}).get("summary", {}).get(key)
                for key in ("control_item_bytes", "input_slots", "result_slots", "value_records")},
            "se38_compact_request_shape": {
                key: (pending_name.get("pending_call") or {}).get("summary", {}).get(key)
                for key in ("control_item_bytes", "input_slots", "result_slots", "value_records")},
            "dynpro_atom_wire_read": True,
            "live_password_atom_redacted": True,
            "raw_dropdown_wire_read": len(dropdowns),
            "raw_dropdown_states": {control.get("name", control["id"]): {
                "state": control.get("state"), "selected_key": control.get("selected_key")}
                for control in dropdowns},
            "dropdown_select_probe": dropdown_selection_observed,
            "dropdown_select_key_accepted": True,
            "se38_source_read": True,
            "report_output_status": report_status,
            "discovered_callback_profiles": answered_profiles,
            "first_callback_verbs": first_verbs,
            "pending_callback_verbs": pending_verbs,
            "pending_result_descriptors": pending_result_descriptors,
            "pending_distinct_handle_slots": pending_distinct_handle_slots,
            "pending_save_data_url_derived": handle_plan["derived_save_data_url_results"] if grid_setup_accepted and pending_verbs > first_verbs else 0,
            "pending_row_height_derived": handle_plan["derived_row_height_results"] if grid_setup_accepted and pending_verbs > first_verbs else 0,
            "pending_logical_result_pool_ready": handle_plan["logical_result_pool_ready"] if grid_setup_accepted and pending_verbs > first_verbs else False,
            "callback_operations_read": grid_setup_accepted,
            "grid_setup_reply_accepted": grid_setup_accepted,
            "grid_data_reply_accepted": grid_data_accepted,
            "next_client_table_matches_native": client_table_trace_match,
            "client_table_reply_accepted": client_table_reply_accepted,
            "next_grid_callback_matches_native": next_grid_callback_matches_native,
            "grid_followup_reply_accepted": grid_followup_reply_accepted,
            "registry_reply_accepted": registry_reply_accepted,
            "properties_reply_accepted": properties_reply_accepted,
            "rendered_grid_readable": rendered_grid_readable,
            "next_callback_page_read": grid_setup_accepted and pending_verbs > first_verbs,
            "callback_parameter_read": grid_setup_accepted and pending_verbs > first_verbs,
            "callback_queue_read": grid_setup_accepted and pending_verbs > first_verbs,
            "callback_queue_objects_read": grid_setup_accepted and pending_verbs > first_verbs,
            "pending_queue_objects": queue_objects["total"] if grid_setup_accepted and pending_verbs > first_verbs else 0,
            "alv_grid_preview_read": grid_setup_accepted and pending_verbs > first_verbs,
            "alv_complete_rows": grid["complete_rows"] if grid_setup_accepted and pending_verbs > first_verbs else 0,
            "alv_rows_paged": len(all_rows) if grid_setup_accepted and pending_verbs > first_verbs else 0,
            "alv_unsupported_text_cells": unsupported_cells if grid_setup_accepted and pending_verbs > first_verbs else 0,
            "native_result_type_coverage": grid_setup_accepted and pending_verbs > first_verbs,
            "callback_handle_plan_read": grid_setup_accepted and pending_verbs > first_verbs,
            "batched_pai_readback": True,
            "button_activation": True,
            "saved": False,
        }, sort_keys=True))
    finally:
        try:
            tool("diag_close_session")
        except Exception:
            pass
        process.stdin.close()
        process.wait(timeout=5)


if __name__ == "__main__":
    main()
