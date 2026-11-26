"""Read a known active classic ABAP list through DIAG, without SAP GUI.

Usage: python scripts/diag-headless-classic-list-smoke.py SERVER PROGRAM MARKER [SELECTED_MARKER]
The report must already be active and WRITE the given marker. Credentials are
read only from the MCP subprocess environment. No wire frames are saved.
"""

import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) not in (4, 5):
        raise SystemExit("usage: diag-headless-classic-list-smoke.py SERVER PROGRAM MARKER [SELECTED_MARKER]")
    for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD"):
        if not os.environ.get(name):
            raise SystemExit(f"{name} is required in the process environment")
    server = Path(sys.argv[1]).resolve(strict=True)
    program, marker = sys.argv[2:4]
    selected_marker = sys.argv[4] if len(sys.argv) == 5 else ""
    if not program or not marker:
        raise SystemExit("PROGRAM and MARKER must be nonempty")
    process = subprocess.Popen(
        [str(server)], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, text=True, encoding="utf-8", env=os.environ.copy(),
    )
    request_id = 0

    def rpc(method: str, params: dict) -> dict:
        nonlocal request_id
        request_id += 1
        process.stdin.write(json.dumps({"jsonrpc": "2.0", "id": request_id,
                                        "method": method, "params": params}) + "\n")
        process.stdin.flush()
        line = process.stdout.readline()
        if not line:
            raise RuntimeError("MCP server closed without a response")
        reply = json.loads(line)
        if "error" in reply or reply.get("result", {}).get("isError"):
            raise RuntimeError(f"MCP {method} failed: " +
                               str(reply.get("error") or reply["result"].get("content")))
        return reply["result"].get("structuredContent", reply["result"])

    def tool(name: str, args: dict | None = None) -> dict:
        return rpc("tools/call", {"name": name, "arguments": args or {}})

    answered_profiles = []

    def respond_pending(expected_profile: str) -> dict:
        inventory = tool("diag_list_controls")
        pending = inventory.get("pending_call") or {}
        if (not inventory.get("control_pending") or not pending.get("supported")
                or pending.get("actions") != ["respond"]
                or pending.get("reply_profile") != expected_profile):
            raise AssertionError(f"expected {expected_profile} callback, got {pending}")
        answered_profiles.append(expected_profile)
        return tool("diag_respond_pending_callback", {
            "expected_revision": inventory["revision"],
        })

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-classic-list-smoke", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()
        tool("diag_open_session")
        tool("diag_logon")
        respond_pending("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE38"})
        respond_pending("a4h_frontend_property")
        tool("diag_send_okcode", {"code": "=STRT",
                                     "fields": {"RS38M-PROGRAMM": program}})
        inventory = tool("diag_list_controls")
        if inventory.get("control_pending"):
            raise AssertionError("execution stopped at an unmodeled frontend callback")
        summary = inventory.get("classic_list")
        if not summary or summary["runs"] < 1 or summary["lines"] < 1:
            raise AssertionError("execution did not produce a recognized classic ABAP list")
        matching = [control for control in inventory["controls"]
                    if control.get("source") == "classic_list" and marker in control.get("text", "")]
        if len(matching) != 1:
            raise AssertionError("expected marker was not one visible list run")
        control = matching[0]
        run_index = int(control["id"].removeprefix("list:"))
        run_page = tool("diag_read_classic_list_runs", {
            "expected_revision": inventory["revision"], "start": run_index, "limit": 1,
        })
        if (run_page["total_runs"] != summary["runs"] or len(run_page["runs"]) != 1
                or run_page["runs"][0] != control):
            raise AssertionError("paged run inventory differed from the current list control")
        control = run_page["runs"][0]
        readback = tool("diag_read_control", {"id": control["id"],
                                               "expected_revision": inventory["revision"]})
        if readback.get("text") != control["text"] or readback.get("actions") != control["actions"]:
            raise AssertionError("list control readback or actions differed from inventory")
        page = tool("diag_read_classic_list_lines", {
            "expected_revision": inventory["revision"], "start": 0,
            "limit": min(summary["lines"], 100),
        })
        if not any(run["text"] == control["text"] and run["column"] == control.get("column", 0)
                   for line in page["lines"] if line["row"] == control.get("row", 0)
                   for run in line["runs"]):
            raise AssertionError("paged list line did not match the control inventory")
        list_selected = False
        if selected_marker:
            if "click" not in control["actions"]:
                raise AssertionError("interactive list run was not offered as clickable")
            secondary = tool("diag_click_control", {"id": control["id"],
                                                    "expected_revision": inventory["revision"]})
            if secondary.get("control_pending") or not secondary.get("classic_list") or not any(
                selected_marker in item.get("text", "")
                for item in secondary["controls"] if item.get("source") == "classic_list"
            ):
                raise AssertionError("Choose did not display the expected secondary list")
            list_selected = True
            secondary_back = next((item for item in secondary["controls"]
                                   if item.get("source") == "function" and item.get("number") == 3), None)
            if not secondary_back or "click" not in secondary_back["actions"]:
                raise AssertionError("secondary list Back was not actionable: " +
                                     str({"layers": secondary.get("dialog_layers"),
                                          "functions": [(item.get("number"), item.get("text"), item.get("actions"))
                                                        for item in secondary["controls"]
                                                        if item.get("source") == "function"]}))
            inventory = tool("diag_click_control", {"id": secondary_back["id"],
                                                    "expected_revision": secondary["revision"]})
            if inventory.get("control_pending") or not inventory.get("classic_list") or not any(
                marker in item.get("text", "")
                for item in inventory["controls"] if item.get("source") == "classic_list"
            ):
                raise AssertionError("secondary list Back did not restore the primary list")
        functions = [item for item in inventory["controls"] if item.get("source") == "function"]
        back = next((item for item in functions if item.get("number") == 3 and item.get("text") == "Back"), None)
        if not back or "click" not in back["actions"]:
            raise AssertionError("native-traced list Back function was not actionable")
        if any("click" in item["actions"] for item in functions if item["id"] != back["id"]):
            raise AssertionError("an untraced classic-list function was offered as clickable")
        returned = tool("diag_click_control", {"id": back["id"],
                                                "expected_revision": inventory["revision"]})
        if returned.get("control_pending"):
            pending = returned.get("pending_call", {}).get("summary", {})
            if pending.get("verb_count") != 0 or pending.get("result_slots") != 1:
                raise AssertionError("list Back reached an unknown frontend callback")
            returned = respond_pending("a4h_classic_list_back_object")
        if returned.get("control_pending") or returned.get("classic_list") or not any(
            item.get("name") == "RS38M-PROGRAMM" and item.get("text") == program
            for item in returned["controls"]
        ):
            raise AssertionError("list Back did not return to the SE38 program field")
        print(json.dumps({"classic_list_read": True, "paged_run_read": True, "program": program,
                          "lines": summary["lines"], "runs": summary["runs"],
                          "marker_row": control.get("row", 0),
                          "marker_column": control.get("column", 0),
                          "list_selected": list_selected,
                          "list_back": True,
                          "discovered_callback_profiles": answered_profiles,
                          "box_run_seen": any(run.get("box") for line in page["lines"]
                                              for run in line["runs"])}))
    finally:
        try:
            tool("diag_close_session")
        except Exception:
            pass
        process.stdin.close()
        process.wait(timeout=5)


if __name__ == "__main__":
    main()
