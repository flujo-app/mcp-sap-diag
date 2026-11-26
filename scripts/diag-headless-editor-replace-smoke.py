"""Create a disposable A4H report, replace text through its editor control, verify.

Requires SAP_DIAG credentials in the process environment. Use a new Z report
name, or --resume after a partial run. Prints hashes and status only; no wire
capture, credential, or source body is written.
"""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) not in (3, 4) or (len(sys.argv) == 4 and sys.argv[3] != "--resume"):
        raise SystemExit("usage: diag-headless-editor-replace-smoke.py SERVER UNIQUE_Z_REPORT [--resume]")
    if not os.environ.get("SAP_DIAG_USER") or not os.environ.get("SAP_DIAG_PASSWORD"):
        raise SystemExit("SAP_DIAG_USER and SAP_DIAG_PASSWORD are required")
    server = Path(sys.argv[1]).resolve(strict=True)
    program = sys.argv[2].upper()
    resume = len(sys.argv) == 4
    if (not program.startswith("Z") or len(program) > 30 or
            not program.replace("_", "").isalnum() or not program.isascii()):
        raise SystemExit("use a unique ASCII Z report name of at most 30 characters")
    source = f"REPORT {program}.\nWRITE: / 'DIAG_EDITOR_CONTROL_{program}'."
    desired_hash = hashlib.sha256(source.encode("utf-8")).hexdigest()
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
            raise RuntimeError("DIAG MCP server closed without a response")
        reply = json.loads(line)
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
            raise AssertionError(f"expected {expected} callback profile")
        if pending.get("required_arguments", []) != list(arguments):
            raise AssertionError(f"{expected} argument requirements changed")
        profiles.append(expected)
        return tool("diag_respond_pending_callback", {
            "expected_revision": inventory["revision"], **arguments,
        })

    def expect_rejected(name: str, args: dict, reason: str) -> None:
        try:
            tool(name, args)
        except RuntimeError as error:
            if reason in str(error):
                return
            raise AssertionError(f"{name} rejected for an unexpected reason: {error}") from error
        raise AssertionError(f"{name} unexpectedly accepted invalid arguments")

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-editor-replace-smoke", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()
        if not resume:
            created = tool("diag_create_local_report_direct", {
                "program": program, "title": "Disposable DIAG editor control smoke",
            })
            if not created.get("verified") or created.get("package") != "$TMP":
                raise AssertionError("disposable report creation was not verified")
        original = tool("diag_read_report_source_direct", {"program": program})
        original_hash = hashlib.sha256(original["source"].encode("utf-8")).hexdigest()
        if original_hash == desired_hash:
            if not resume:
                raise AssertionError("report already has the target source; use --resume")
            activated = tool("diag_activate_local_report_direct", {
                "program": program, "expected_sha256": desired_hash,
            })
            if not activated.get("verified") or activated.get("after_status") != "Active":
                raise AssertionError("resumed report activation was not verified")
            print(json.dumps({
                "scenario": "A4H general editor control replace, fresh readback, activation",
                "program": program, "resumed_after_save": True,
                "source_write_verified": True, "fresh_readback": True,
                "activated": True, "source_sha256": desired_hash,
            }, sort_keys=True))
            return
        tool("diag_open_session")
        tool("diag_logon")
        respond("a4h_frontend_initial")
        tool("diag_send_okcode", {"code": "/nSE38"})
        respond("a4h_frontend_property")
        tool("diag_send_okcode", {
            "code": "=CHAP", "fields": {"RS38M-PROGRAMM": program},
        })
        respond("a4h_editor_features")
        respond("a4h_editor_setup")
        respond("a4h_editor_no_table")
        pending_source = tool("diag_read_report_source", {"program": program})
        if pending_source["source"] != original["source"]:
            raise AssertionError("open editor source differs from fresh DIAG read")
        respond("a4h_editor_document", program=program)
        inventory = tool("diag_list_controls")
        editor = next((item for item in inventory["controls"]
                       if item.get("kind") == "editor" and item.get("name") == program), None)
        if not editor or editor.get("actions") != ["read", "replace_text"]:
            raise AssertionError("Change editor did not advertise replace_text")
        current = tool("diag_read_control", {
            "id": editor["id"], "expected_revision": inventory["revision"],
        })
        if current.get("text") != original["source"]:
            raise AssertionError("editor control source differs from pending source")
        replace_args = {
            "id": editor["id"], "expected_revision": inventory["revision"],
            "text": source, "expected_sha256": original_hash,
        }
        expect_rejected("diag_replace_editor_text", {
            **replace_args, "expected_revision": "stale",
        }, "screen revision changed")
        expect_rejected("diag_replace_editor_text", {
            **replace_args, "expected_sha256": "0" * 64,
        }, "editor source does not match expected_sha256")
        if tool("diag_list_controls")["revision"] != inventory["revision"]:
            raise AssertionError("rejected editor edit changed the screen")
        result = tool("diag_replace_editor_text", replace_args)
        if (not result.get("verified") or result.get("before_sha256") != original_hash
                or result.get("after_sha256") != desired_hash):
            raise AssertionError("editor control replacement lacked fresh readback verification")
        final = tool("diag_read_report_source_direct", {"program": program})
        if final.get("source") != source:
            raise AssertionError("independent tool call did not read the replacement source")
        activated = tool("diag_activate_local_report_direct", {
            "program": program, "expected_sha256": desired_hash,
        })
        if not activated.get("verified") or activated.get("after_status") != "Active":
            raise AssertionError("edited report activation was not verified")
        print(json.dumps({
            "scenario": "A4H general editor control replace, fresh readback, activation",
            "program": program, "created": not resume,
            "discovered_profiles": profiles,
            "stale_revision_rejected": True,
            "wrong_hash_rejected": True,
            "source_write_verified": True,
            "fresh_readback": True,
            "activated": True,
            "source_sha256": desired_hash,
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
