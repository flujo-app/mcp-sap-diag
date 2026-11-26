"""Create, edit, activate, and independently read a disposable A4H report.

Run with process-environment SAP_DIAG credentials and a unique Z report name.
Only a compact result summary is printed; no wire frames or credentials are saved.
"""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def main() -> None:
    if len(sys.argv) not in (3, 4) or (len(sys.argv) == 4 and sys.argv[3] != "--resume"):
        raise SystemExit("usage: diag-headless-source-smoke.py PATH_TO_SERVER UNIQUE_Z_REPORT [--resume]")
    if not all(os.environ.get(name) for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD")):
        raise SystemExit("SAP_DIAG_USER and SAP_DIAG_PASSWORD are required")
    server = Path(sys.argv[1]).resolve(strict=True)
    program = sys.argv[2].upper()
    resume = len(sys.argv) == 4
    if (not program.startswith("Z") or not program.isascii()
            or not program.replace("_", "").isalnum() or len(program) > 30):
        raise SystemExit("use a unique Z report name of at most 30 ASCII characters")
    marker = "DIAG_SOURCE_SMOKE_" + program
    source = f"REPORT {program}.\nWRITE: / '{marker}'."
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
            detail = reply.get("error") or reply["result"].get("content")
            raise RuntimeError(f"MCP {method} failed: {detail}")
        return reply["result"].get("structuredContent", reply["result"])

    def tool(name: str, args: dict) -> dict:
        return rpc("tools/call", {"name": name, "arguments": args})

    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                           "clientInfo": {"name": "diag-source-smoke", "version": "0.1"}})
        process.stdin.write(json.dumps({"jsonrpc": "2.0",
                                        "method": "notifications/initialized"}) + "\n")
        process.stdin.flush()
        if not resume:
            created = tool("diag_create_local_report_direct", {
                "program": program, "title": "Disposable DIAG source smoke",
            })
            if not created.get("verified") or created.get("package") != "$TMP":
                raise AssertionError("new report was not verified in local package")
        original = tool("diag_read_report_source_direct", {"program": program})
        original_hash = hashlib.sha256(original["source"].encode("utf-8")).hexdigest()
        wanted_hash = hashlib.sha256(source.encode("utf-8")).hexdigest()
        if original["source"] != source:
            written = tool("diag_write_report_source_direct", {
                "program": program, "source": source, "expected_sha256": original_hash,
            })
            if not written.get("verified") or written.get("after_sha256") != wanted_hash:
                raise AssertionError("source replacement was not independently verified")
        activated = tool("diag_activate_local_report_direct", {
            "program": program, "expected_sha256": wanted_hash,
        })
        if not activated.get("verified") or activated.get("after_status") != "Active":
            raise AssertionError("activation was not independently verified")
        final = tool("diag_read_report_source_direct", {"program": program})
        if final.get("source") != source:
            raise AssertionError("fresh DIAG source readback differs from requested source")
        print(json.dumps({
            "scenario": "A4H headless report create, edit, activate, readback",
            "program": program, "created": not resume, "resumed": resume,
            "source_write_verified": True,
            "activated": True, "fresh_readback": True, "source_sha256": wanted_hash,
        }, sort_keys=True))
    finally:
        process.terminate()
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


if __name__ == "__main__":
    main()
