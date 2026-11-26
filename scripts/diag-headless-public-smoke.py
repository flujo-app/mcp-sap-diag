"""Exercise the simple SAP MCP interface against local A4H without SAP GUI.

Run with SAP_DIAG_USER and SAP_DIAG_PASSWORD in the process environment:
    python scripts/diag-headless-public-smoke.py PATH_TO_SERVER

The script prints only control names, statuses, and source length. It neither
stores raw DIAG frames nor changes an SAP object.
"""

import json
import os
from pathlib import Path
import subprocess
import sys


class MCP:
    def __init__(self, binary: Path, public: bool = True):
        self.process = subprocess.Popen(
            [str(binary), *(["--public"] if public else [])],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL, text=True, env=os.environ.copy(),
        )
        self.request_id = 0
        self.rpc("initialize", {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "diag-public-smoke", "version": "0.1"},
        })
        self.process.stdin.write(json.dumps({
            "jsonrpc": "2.0", "method": "notifications/initialized",
        }) + "\n")
        self.process.stdin.flush()

    def rpc(self, method: str, params: dict) -> dict:
        self.request_id += 1
        self.process.stdin.write(json.dumps({
            "jsonrpc": "2.0", "id": self.request_id,
            "method": method, "params": params,
        }) + "\n")
        self.process.stdin.flush()
        line = self.process.stdout.readline()
        if not line:
            raise RuntimeError("MCP server closed without a response")
        reply = json.loads(line)
        if "error" in reply or reply.get("result", {}).get("isError"):
            detail = reply.get("error") or reply["result"].get("content")
            raise RuntimeError(f"MCP {method} failed: {detail}")
        return reply["result"].get("structuredContent", reply["result"])

    def tool(self, name: str, args: dict | None = None) -> dict:
        return self.rpc("tools/call", {"name": name, "arguments": args or {}})

    def close(self) -> None:
        self.process.stdin.close()
        self.process.wait(timeout=5)


def node(view: dict, *, role: str | None = None, name: str | None = None) -> dict:
    found = [item for item in view["tree"]["children"]
             if (role is None or item["role"] == role)
             and (name is None or item.get("name") == name)]
    if len(found) != 1:
        raise AssertionError(f"expected one {role} {name} node, found {len(found)}")
    return found[0]


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("usage: diag-headless-public-smoke.py PATH_TO_SERVER")
    for name in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD"):
        if not os.environ.get(name):
            raise SystemExit(f"{name} is required in the process environment")
    binary = Path(sys.argv[1]).resolve(strict=True)

    client = MCP(binary)
    try:
        tools = client.rpc("tools/list", {})["tools"]
        names = {tool["name"] for tool in tools}
        expected = {"sap_screen", "sap_reset", "sap_navigate", "sap_click",
                    "sap_set_value", "sap_select", "sap_window_menu",
                    "sap_read", "sap_inspect"}
        if names != expected:
            raise AssertionError(f"public tool inventory mismatch: {sorted(names)}")

        home = client.tool("sap_screen")
        if home["status"] != "ready":
            raise AssertionError(f"automatic logon did not reach a ready screen: {home['status']}")
        if any(item.get("name") == "RSYST-BCODE" and item.get("value")
               for item in home["tree"]["children"]):
            raise AssertionError("password is visible in screen tree")

        se38 = client.tool("sap_navigate", {"transaction": "SE38"})
        if not any(item.get("name") == "RS38M-PROGRAMM"
                   for item in se38["tree"]["children"]):
            raise AssertionError(json.dumps({
                "status": se38["status"], "title": se38["tree"].get("name"),
                "pending": se38.get("pending"), "message": se38.get("message"),
                "roles": [item["role"] for item in se38["tree"]["children"][:20]],
            }))
        field = node(se38, role="textbox", name="RS38M-PROGRAMM")
        staged = client.tool("sap_set_value", {
            "target": {"id": field["id"]}, "value": "RSPARAM",
        })
        staged_field = node(staged, role="textbox", name="RS38M-PROGRAMM")
        if (staged["status"] != "staged" or staged["revision"] != se38["revision"]
                or not staged_field.get("pending") or staged_field.get("value") != "RSPARAM"):
            raise AssertionError("set_value changed SAP screen or failed to stage input")
        same = client.tool("sap_screen")
        if same["revision"] != se38["revision"] or same["status"] != "staged":
            raise AssertionError("staged input was lost before submission")

        display = node(staged, role="button", name="Display")
        editor = client.tool("sap_click", {"target": {"id": display["id"]}})
        if not any(item["role"] == "editor" for item in editor["tree"]["children"]):
            raise AssertionError(json.dumps({
                "status": editor["status"], "message": editor.get("message"),
                "title": editor["tree"].get("name"),
                "pending": editor.get("pending"),
                "program": next((item.get("value") for item in editor["tree"]["children"]
                                 if item.get("name") == "RS38M-PROGRAMM"), None),
                "display_id": display["id"],
                "buttons": [(item.get("id"), item.get("name"))
                            for item in editor["tree"]["children"] if item["role"] == "button"],
                "roles": [item["role"] for item in editor["tree"]["children"][:20]],
            }))
        source_node = node(editor, role="editor", name="RSPARAM")
        if editor["status"] != "ready" or editor.get("staged_fields"):
            raise AssertionError(f"Display did not settle to an editor: {editor['status']}")
        read = client.tool("sap_read", {"target": {"id": source_node["id"]}})
        source = read["control"].get("text", "")
        if not source or "REPORT" not in source.upper():
            raise AssertionError("editor source readback is empty or unexpected")
        source_chars = len(source)
    finally:
        client.close()

    client = MCP(binary)
    try:
        client.tool("sap_screen")
        se09 = client.tool("sap_navigate", {"transaction": "SE09"})
        menu = client.tool("sap_window_menu", {"path": ["Request/Task"]})
        create = [item for item in menu["tree"]["children"]
                  if item.get("path") == "Request/Task > Create..."
                  and "click" in item.get("actions", [])]
        if len(create) != 1:
            raise AssertionError(f"expected one actionable Request/Task > Create... menu, found {len(create)}")
        popup = client.tool("sap_window_menu", {"path": ["Request/Task", "Create..."]})
        radios = [item for item in popup["tree"]["children"]
                  if item["role"] == "radio" and "KO042-REQ_CONS_K" in item.get("id", "")]
        if len(radios) != 1 or "select" not in radios[0].get("actions", []):
            raise AssertionError("Workbench Request radio is not exposed as a selectable control")
        details = client.tool("sap_select", {"target": {"id": radios[0]["id"]}})
        if details["status"] != "ready" or not any(
                item.get("name") == "Workbench Request"
                for item in details["tree"]["children"]):
            raise AssertionError("Workbench radio selection did not reach the request details dialog")
    finally:
        client.close()

    client = MCP(binary)
    try:
        client.tool("sap_screen")
        se38 = client.tool("sap_navigate", {"transaction": "SE38"})
        program = node(se38, role="textbox", name="RS38M-PROGRAMM")
        staged = client.tool("sap_set_value", {
            "target": {"id": program["id"]}, "value": "RSPARAMS",
        })
        display = node(staged, role="button", name="Display")
        rejected = client.tool("sap_click", {"target": {"id": display["id"]}})
        if (rejected["status"] != "sap_error" or rejected.get("message") !=
                "E: Program RSPARAMS does not exist"):
            raise AssertionError("A4H Display error lacked its English T100 message")
        sap_message = rejected.get("sap_message") or {}
        if (sap_message.get("type") != "E" or sap_message.get("text") != "RSPARAMS"
                or sap_message.get("full_text") != "Program RSPARAMS does not exist"):
            raise AssertionError("A4H error message lost its observed DIAG fields")
        help_function = node(rejected, role="function", name="Help")
        helped = client.tool("sap_click", {"target": {"id": help_function["id"]}})
        if helped["status"] != "ready" or helped.get("pending"):
            raise AssertionError("Help callback did not return a usable SE38 screen")
        program = node(helped, role="textbox", name="RS38M-PROGRAMM")
        corrected = client.tool("sap_set_value", {
            "target": {"id": program["id"]}, "value": "RSPARAM",
        })
        display = node(corrected, role="button", name="Display")
        resumed = client.tool("sap_click", {"target": {"id": display["id"]}})
        if resumed["status"] != "ready" or not any(
                item["role"] == "editor" for item in resumed["tree"]["children"]):
            raise AssertionError("session could not display the corrected report after Help")
        recovered = client.tool("sap_reset")
        if recovered["status"] != "ready" or recovered.get("pending"):
            raise AssertionError("sap_reset did not restore a ready session")
    finally:
        client.close()

    client = MCP(binary)
    try:
        client.tool("sap_screen")
        se38 = client.tool("sap_navigate", {"transaction": "SE38"})
        program = node(se38, role="textbox", name="RS38M-PROGRAMM")
        staged = client.tool("sap_set_value", {
            "target": {"id": program["id"]}, "value": "Z_DIAG_MCP_TYPE_PROBE_260926",
        })
        create = node(staged, role="button", name="Create")
        attributes = client.tool("sap_click", {"target": {"id": create["id"]}})
        program_type = node(attributes, role="combobox", name="TRDIR-SUBC")
        if "select" not in program_type.get("actions", []):
            raise AssertionError("program type dropdown did not advertise selection")
        title = node(attributes, role="textbox", name="RS38M-REPTI")
        staged_title = client.tool("sap_set_value", {
            "target": {"id": title["id"]}, "value": "Public dropdown probe",
        })
        program_type = node(staged_title, role="combobox", name="TRDIR-SUBC")
        selected = client.tool("sap_select", {
            "target": {"id": program_type["id"]}, "key": "1",
        })
        selected_type = node(selected, role="combobox", name="TRDIR-SUBC")
        if (selected["status"] != "ready" or selected_type.get("state") != "selected"
                or selected_type.get("value") != "1" or selected.get("staged_fields")):
            raise AssertionError("dropdown selection did not submit the staged title and key")
        if node(selected, role="textbox", name="RS38M-REPTI").get("value") != "Public dropdown probe":
            raise AssertionError("the title was lost while selecting the program type")
        save = node(selected, role="function", name="Save")
        if "click" not in save.get("actions", []):
            raise AssertionError("selected Program Attributes lost its Save action")
        directory = client.tool("sap_click", {"target": {"id": save["id"]}})
        node(directory, role="textbox", name="KO007-L_OBJ_NAME")
        local_object = node(directory, role="function", name="Local Object")
        if "click" not in local_object.get("actions", []):
            raise AssertionError("Object Directory Entry lacks its Local Object action")
    finally:
        client.close()

    print(json.dumps({"public_tools": len(tools), "auto_logon": home["status"],
                      "editor": editor["status"], "program": source_node["name"],
                      "source_chars": source_chars, "menu": popup["status"],
                      "radio": details["status"], "sap_error": rejected["status"],
                      "help": helped["status"], "corrected_display": resumed["status"],
                      "sap_message_class": sap_message.get("class"),
                      "sap_message_number": sap_message.get("number"),
                      "recovered": recovered["status"],
                      "program_type": selected_type.get("value"),
                      "attributes_save": directory["status"],
                      "local_object_advertised": True}))


if __name__ == "__main__":
    main()
