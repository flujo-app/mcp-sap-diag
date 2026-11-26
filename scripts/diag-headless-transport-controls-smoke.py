"""Create one A4H Workbench request through general DIAG controls, then verify it.

Usage: python scripts/diag-headless-transport-controls-smoke.py SERVER [UNIQUE_DESCRIPTION]
Credentials stay in the MCP subprocess environment. No wire capture is saved.
The final Save uses a revision-bound OK-code because the modal inventory does
not advertise a Save control. Run only with a new description.
"""

from datetime import datetime, timezone
import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) not in (2, 3):
        raise SystemExit("usage: diag-headless-transport-controls-smoke.py SERVER [UNIQUE_DESCRIPTION]")
    for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD"):
        if not os.environ.get(name):
            raise SystemExit(f"{name} is required in the process environment")
    server = Path(sys.argv[1]).resolve(strict=True)
    description = (sys.argv[2] if len(sys.argv) == 3 else
                   "DIAG general controls " + datetime.now(timezone.utc).strftime("%Y%m%d%H%M%S") +
                   f" {os.getpid()}")
    if not 8 <= len(description) <= 60 or not description.isascii() or not description.isprintable():
        raise SystemExit("description must be 8–60 printable ASCII characters")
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

    def named(snapshot: dict, name: str) -> dict:
        return next(control for control in snapshot["controls"]
                    if control.get("name") == name)

    def respond(expected_profile: str) -> dict:
        snapshot = tool("diag_list_controls")
        pending = snapshot.get("pending_call") or {}
        if (not snapshot.get("control_pending") or pending.get("actions") != ["respond"]
                or pending.get("reply_profile") != expected_profile):
            raise AssertionError(f"expected {expected_profile} callback, got {pending}")
        return tool("diag_respond_pending_callback", {
            "expected_revision": snapshot["revision"],
        })

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-transport-controls-smoke", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()

        before = tool("diag_list_transport_requests_research")
        if any(request["description"] == description for request in before["requests"]):
            raise AssertionError("description already exists; choose a new one before Save")

        tool("diag_open_session")
        tool("diag_logon")
        respond("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE09"})
        respond("a4h_frontend_property")
        inventory = tool("diag_list_controls")
        create_menu = next(control for control in inventory["controls"]
                           if control.get("source") == "menu"
                           and control.get("menu") == "Request/Task"
                           and control.get("item") == "Create..."
                           and "click" in control["actions"])
        popup = tool("diag_click_control", {
            "id": create_menu["id"], "expected_revision": inventory["revision"],
        })
        radio = named(popup, "KO042-REQ_CONS_K")
        if "click" not in radio["actions"]:
            raise AssertionError("Workbench Request radio is not actionable")
        tool("diag_click_control", {"id": radio["id"],
                                    "expected_revision": popup["revision"]})
        details = respond("a4h_transport_create_object")
        if named(details, "KO013-TRFUNCTN_L").get("text") != "Workbench Request":
            raise AssertionError("details dialog is not a Workbench Request")
        description_control = named(details, "KO013-AS4TEXT")
        if "set_text" not in description_control["actions"]:
            raise AssertionError("request description is not editable")
        edited = tool("diag_set_control_text", {
            "id": description_control["id"], "expected_revision": details["revision"],
            "text": description,
        })
        if named(edited, "KO013-AS4TEXT").get("text") != description:
            raise AssertionError("request description was not retained on the next dynpro")
        if any((control.get("function") == "=SAVE" or control.get("text") == "Save")
               and "click" in control["actions"] for control in edited["controls"]):
            raise AssertionError("Save is now advertised; update this smoke to click its control")

        save_response_missing = False
        try:
            tool("diag_send_okcode", {"code": "=SAVE",
                                      "expected_revision": edited["revision"]})
        except RuntimeError:
            save_response_missing = True
        try:
            tool("diag_close_session")
        except RuntimeError:
            pass

        after = tool("diag_list_transport_requests_research")
        found = [request for request in after["requests"]
                 if request["description"] == description]
        if len(found) != 1:
            raise AssertionError("fresh SE09 list did not contain exactly one created request")
        request = found[0]
        if request["owner"] != os.environ["SAP_DIAG_USER"].upper():
            raise AssertionError("fresh SE09 request owner differs from the logon user")

        tool("diag_open_session")
        tool("diag_logon")
        respond("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE09"})
        respond("a4h_frontend_property")
        inventory = tool("diag_list_controls")
        display_menu = next(control for control in inventory["controls"]
                            if control.get("source") == "menu"
                            and control.get("menu") == "Request/Task"
                            and control.get("item") == "Display Selection"
                            and "click" in control["actions"])
        tool("diag_click_control", {"id": display_menu["id"],
                                    "expected_revision": inventory["revision"]})
        listed = respond("a4h_transport_display_object")
        fragments = [control.get("text", "") for control in listed["controls"]
                     if control.get("source") == "wire_text"]
        if (not listed.get("bulk_only") or description not in fragments
                or request["id"] not in fragments):
            raise AssertionError("generic bulk inventory did not expose the new ID and description")
        print(json.dumps({"transport_created": True, "verified_fresh_session": True,
                          "generic_bulk_readback": True, "id": request["id"],
                          "description": description, "owner": request["owner"],
                          "save_response_missing": save_response_missing,
                          "list_partial": after.get("partial", False)}))
    finally:
        try:
            tool("diag_close_session")
        except Exception:
            pass
        try:
            process.stdin.close()
        except Exception:
            pass
        process.wait(timeout=5)


if __name__ == "__main__":
    main()
