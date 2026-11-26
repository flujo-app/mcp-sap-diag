"""Verify nested DIAG menu clicks on A4H without native SAP GUI.

Run with SAP_DIAG_USER/PASSWORD in the process environment:
    python scripts/diag-headless-nested-menu-smoke.py PATH_TO_SERVER

The script writes no captures or credentials. It checks one child and one
grandchild menu path through the general control inventory and click action.
"""

import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("usage: diag-headless-nested-menu-smoke.py PATH_TO_SERVER")
    if not all(os.environ.get(name) for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD")):
        raise SystemExit("SAP_DIAG_USER and SAP_DIAG_PASSWORD are required")
    server = Path(sys.argv[1]).resolve(strict=True)
    process = subprocess.Popen([str(server)], stdin=subprocess.PIPE,
                               stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                               text=True, env=os.environ.copy())
    request_id = 0

    def rpc(method: str, params: dict) -> dict:
        nonlocal request_id
        request_id += 1
        process.stdin.write(json.dumps({"jsonrpc": "2.0", "id": request_id,
                                        "method": method, "params": params}) + "\n")
        process.stdin.flush()
        line = process.stdout.readline()
        if not line:
            raise RuntimeError("DIAG MCP server closed without a response")
        reply = json.loads(line)
        if "error" in reply or reply.get("result", {}).get("isError"):
            raise RuntimeError(str(reply.get("error") or reply["result"].get("content")))
        return reply["result"].get("structuredContent", reply["result"])

    def tool(name: str, args: dict | None = None) -> dict:
        return rpc("tools/call", {"name": name, "arguments": args or {}})

    def respond(profile: str) -> None:
        inventory = tool("diag_list_controls")
        pending = inventory.get("pending_call") or {}
        if pending.get("reply_profile") != profile or pending.get("actions") != ["respond"]:
            raise AssertionError(f"expected {profile} callback")
        tool("diag_respond_pending_callback", {"expected_revision": inventory["revision"]})

    def open_se09() -> dict:
        tool("diag_open_session")
        tool("diag_logon")
        respond("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE09"})
        respond("a4h_frontend_property")
        return tool("diag_list_controls")

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-nested-menu-smoke", "version": "0.1"}})
        process.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        process.stdin.flush()
        results = []
        scenarios = [
            ("Reporting", [6, 4, 1], "RS38M-PROGRAMM", "Program"),
            ("View Cluster Maintenance", [6, 4, 4, 2], "VCLDIR-VCLNAME", "View Cluster"),
        ]
        for title, path, expected_field, expected_label in scenarios:
            before = open_se09()
            controls = {control["id"]: control for control in before["controls"]}
            target = next((control for control in before["controls"]
                           if control.get("source") == "menu_tree"
                           and control.get("text") == title
                           and control.get("menu_path") == path), None)
            if (target is None or "click" not in target["actions"]
                    or target.get("parent_id") not in controls
                    or controls[target["parent_id"]].get("menu_path") != path[:-1]):
                raise AssertionError(f"{title} has no actionable observed menu path")
            for blocked_title in ("Hold Data", "Table Maintenance"):
                blocked = next((control for control in before["controls"]
                                if control.get("source") == "menu_tree"
                                and control.get("text") == blocked_title), None)
                if blocked is None or "click" in blocked["actions"]:
                    raise AssertionError(f"{blocked_title} was incorrectly actionable")
            try:
                tool("diag_click_control", {"id": target["id"],
                                            "expected_revision": "stale"})
            except RuntimeError as error:
                if "screen revision changed" not in str(error):
                    raise
            else:
                raise AssertionError("stale nested-menu click was accepted")
            if tool("diag_list_controls")["revision"] != before["revision"]:
                raise AssertionError("rejected nested-menu click changed the screen")
            after = tool("diag_click_control", {
                "id": target["id"], "expected_revision": before["revision"],
            })
            field = next((control for control in after["controls"]
                          if control.get("name") == expected_field), None)
            label = next((control for control in after["controls"]
                          if control.get("text") == expected_label
                          and control.get("source") == "dynpro"), None)
            if (after["revision"] == before["revision"] or after["control_pending"]
                    or field is None or label is None):
                raise AssertionError(f"A4H did not open the expected screen for {title}")
            readback = tool("diag_read_control", {
                "id": field["id"], "expected_revision": after["revision"],
            })
            if readback != field:
                raise AssertionError(f"{title} destination field was not readable")
            results.append({"entry": title, "path_depth": len(path) - 1,
                            "destination_field": expected_field})
            tool("diag_close_session")
        print(json.dumps({"scenario": "A4H nested menu path actions",
                          "headless_checks_passed": True, "actions": results}, sort_keys=True))
    finally:
        process.terminate()
        process.wait(timeout=5)


if __name__ == "__main__":
    main()
