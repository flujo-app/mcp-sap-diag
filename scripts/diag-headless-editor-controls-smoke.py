"""Exercise the A4H SE38 editor callback chain without a native GUI.

Uses a known report, prints only callback profiles and source length/digest,
and never saves a DIAG capture. Requires SAP_DIAG credentials in the process
environment. The editor remains read-only throughout this check.
"""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) not in (3, 4) or (len(sys.argv) == 4 and sys.argv[3] != "--change"):
        raise SystemExit("usage: diag-headless-editor-controls-smoke.py SERVER REPORT [--change]")
    if not os.environ.get("SAP_DIAG_USER") or not os.environ.get("SAP_DIAG_PASSWORD"):
        raise SystemExit("SAP_DIAG_USER and SAP_DIAG_PASSWORD are required")
    server = Path(sys.argv[1]).resolve(strict=True)
    program = sys.argv[2].upper()
    change = len(sys.argv) == 4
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
        reply = json.loads(process.stdout.readline())
        if "error" in reply or reply.get("result", {}).get("isError"):
            raise RuntimeError(f"MCP {method} failed: "
                               f"{reply.get('error') or reply['result'].get('content')}")
        return reply["result"].get("structuredContent", reply["result"])

    def tool(name: str, args: dict | None = None) -> dict:
        return rpc("tools/call", {"name": name, "arguments": args or {}})

    profiles = []

    def respond(expected: str, **arguments: str) -> dict:
        inventory = tool("diag_list_controls")
        pending = inventory.get("pending_call") or {}
        if pending.get("actions") != ["respond"] or pending.get("reply_profile") != expected:
            names = [(control.get("name"), control.get("text"), control.get("layer"))
                     for control in inventory["controls"]
                     if control.get("name") in ("SOURCE_ID", "RS38M-PROGRAMM")]
            summary = pending.get("summary") or {}
            raise AssertionError(f"expected {expected} reply action; "
                                 f"got {pending.get('reply_profile')} with program fields {names}; "
                                 f"pending={inventory.get('control_pending')} "
                                 f"bytes={summary.get('control_item_bytes')} "
                                 f"verbs={summary.get('verb_count')} "
                                 f"diagnostic={inventory.get('diagnostic')}")
        profiles.append(expected)
        if pending.get("required_arguments", []) != list(arguments):
            raise AssertionError("pending callback argument requirements changed")
        return tool("diag_respond_pending_callback", {
            "expected_revision": inventory["revision"], **arguments,
        })

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-editor-controls-smoke", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()
        tool("diag_open_session")
        tool("diag_logon")
        respond("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE38"})
        respond("a4h_frontend_property")
        tool("diag_send_okcode", {
            "code": "=CHAP" if change else "=SHOP",
            "fields": {"RS38M-PROGRAMM": program},
        })
        respond("a4h_editor_features")
        respond("a4h_editor_setup")
        fifth = tool("diag_list_controls")
        fifth_summary = (fifth.get("pending_call") or {}).get("summary") or {}
        fifth_fields = [control.get("name") for control in fifth["controls"]
                        if control.get("name") in ("SOURCE_ID", "RS38M-PROGRAMM")]
        respond("a4h_editor_no_table")
        source = tool("diag_read_report_source", {"program": program})
        sixth = tool("diag_list_controls")
        sixth_summary = (sixth.get("pending_call") or {}).get("summary") or {}
        sixth_fields = [control.get("name") for control in sixth["controls"]
                        if control.get("name") in ("SOURCE_ID", "RS38M-PROGRAMM")]
        try:
            tool("diag_respond_pending_callback", {
                "expected_revision": sixth["revision"], "program": "Z_DIAG_WRONG",
            })
        except RuntimeError:
            pass
        else:
            raise AssertionError("editor document reply accepted an unrelated report name")
        unchanged = tool("diag_list_controls")
        if not unchanged.get("control_pending") or unchanged["revision"] != sixth["revision"]:
            raise AssertionError("rejected document name changed the pending callback")
        respond("a4h_editor_document", program=program)
        final = tool("diag_list_controls")
        if final.get("control_pending") or not any(
                control.get("name") == "SOURCE_ID" for control in final["controls"]):
            raise AssertionError("SE38 Display did not reach the source editor")
        editor = next((control for control in final["controls"]
                       if control.get("kind") == "editor"
                       and control.get("source") == "control_framework"), None)
        expected_editor_actions = ["read", "replace_text"] if change else ["read"]
        if (not editor or editor.get("actions") != expected_editor_actions
                or editor.get("name") != program):
            raise AssertionError("accepted editor source is not in the control inventory")
        full_editor = tool("diag_read_control", {
            "id": editor["id"], "expected_revision": final["revision"],
        })
        if full_editor.get("text") != source["source"] or full_editor.get("truncated"):
            raise AssertionError("generic editor read differs from pending source")
        save_functions = [control for control in final["controls"]
                          if control.get("kind") == "function"
                          and control.get("text") == "Save"]
        if (len(save_functions) != (1 if change else 0)
                or any("click" in item["actions"] for item in save_functions)):
            raise AssertionError(f"unvalidated editor Save event was advertised as clickable: "
                                 f"{[(item.get('id'), item.get('actions')) for item in save_functions]}")
        print(json.dumps({
            "program": program,
            "mode": "change" if change else "display",
            "discovered_profiles": profiles,
            "fifth_callback_bytes": fifth_summary.get("control_item_bytes"),
            "fifth_callback_verbs": fifth_summary.get("verb_count"),
            "fifth_visible_program_fields": fifth_fields,
            "sixth_callback_bytes": sixth_summary.get("control_item_bytes"),
            "sixth_callback_verbs": sixth_summary.get("verb_count"),
            "sixth_visible_program_fields": sixth_fields,
            "source_chars": len(source["source"]),
            "source_sha256": hashlib.sha256(source["source"].encode("utf-8")).hexdigest(),
            "editor_reached": True,
            "editor_control_read": True,
            "editor_save_function": ({"number": save_functions[0].get("number"),
                                      "actions": save_functions[0]["actions"]}
                                     if save_functions else None),
            "wrong_program_rejected": True,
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
