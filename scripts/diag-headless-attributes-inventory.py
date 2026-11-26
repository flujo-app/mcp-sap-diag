"""Inspect SE38 Program Attributes controls and GUI status via public DIAG tools.

Only summarized metadata is printed. No wire bytes or credentials are stored.
"""

import argparse
import json
import importlib.util
import os
from pathlib import Path
import sys

spec = importlib.util.spec_from_file_location(
    "diag_headless_public_smoke", Path(__file__).with_name("diag-headless-public-smoke.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
MCP, node = module.MCP, module.node


def summarize(client: MCP, label: str, view: dict) -> None:
    controls = [{"id": n.get("id"), "role": n["role"], "name": n.get("name"),
                 "source": n.get("source"), "actions": n.get("actions", []),
                 "limitation": n.get("limitation")}
                for n in view["tree"]["children"]
                if n["role"] in ("button", "function", "menuitem", "combobox", "textbox")]
    regions = []
    for region in view.get("wire_regions", []):
        source, total = region["source"], region["total_bytes"]
        if not source.startswith("mnuentry_"):
            continue
        data = bytearray()
        for offset in range(0, total, 4096):
            page = client.tool("sap_inspect", {"source": source, "offset": offset,
                                               "limit": min(4096, total - offset)})["wire"]
            data.extend(bytes.fromhex(page["hex"]))
        records = []
        zero_codes = []
        offset = 0
        while offset + 20 <= len(data):
            size = int.from_bytes(data[offset:offset + 2], "big")
            if size < 20 or offset + size > len(data):
                break
            record = data[offset:offset + size]
            if record[7] == 0:
                caption = bytes(record[20:]).split(b"\x00", 1)[0].decode("latin-1")
                zero_codes.append({"offset": offset, "flag": record[6],
                                   "caption": caption})
            if b"save" in record.lower():
                records.append({"offset": offset, "size": size,
                                "position": list(record[2:6]),
                                "flag": record[6], "code": record[7]})
            offset += size
        regions.append({"source": source, "bytes": total,
                        "save_records": records, "parsed_bytes": offset,
                        "zero_code_records": zero_codes,
                        "save_ascii_offsets": [i for i in range(len(data))
                                               if data[i:i + 4].lower() == b"save"],
                        "save_okcode_offsets": [i for i in range(len(data))
                                                if data[i:i + 5].upper() == b"=SAVE"]})
    print(json.dumps({"phase": label, "status": view["status"],
                      "layers": view.get("dialog_layers"), "omitted": view.get("omitted_controls"),
                      "limitations": view.get("limitations", []),
                      "controls": controls, "regions": regions}, ensure_ascii=True))


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--program", default="Z_DIAG_MCP_TYPE_PROBE_260926")
    parser.add_argument("--click-save", action="store_true")
    parser.add_argument("--click-local-object", action="store_true")
    args = parser.parse_args()
    for key in ("SAP_DIAG_USER", "SAP_DIAG_PASSWORD"):
        if not os.environ.get(key):
            raise SystemExit(f"{key} is required")
    client = MCP(args.binary.resolve(strict=True))
    try:
        client.tool("sap_screen")
        se38 = client.tool("sap_navigate", {"transaction": "SE38"})
        program = node(se38, role="textbox", name="RS38M-PROGRAMM")
        staged = client.tool("sap_set_value", {"target": {"id": program["id"]},
                                               "value": args.program})
        create = node(staged, role="button", name="Create")
        attributes = client.tool("sap_click", {"target": {"id": create["id"]}})
        summarize(client, "attributes", attributes)
        title = node(attributes, role="textbox", name="RS38M-REPTI")
        staged_title = client.tool("sap_set_value", {"target": {"id": title["id"]},
                                                    "value": "Public attributes inventory"})
        program_type = node(staged_title, role="combobox", name="TRDIR-SUBC")
        selected = client.tool("sap_select", {"target": {"id": program_type["id"]},
                                                 "key": "1"})
        summarize(client, "selected", selected)
        if args.click_save or args.click_local_object:
            save = node(selected, role="function", name="Save")
            saved = client.tool("sap_click", {"target": {"id": save["id"]}})
            summarize(client, "save", saved)
            if args.click_local_object:
                local = node(saved, role="function", name="Local Object")
                created = client.tool("sap_click", {"target": {"id": local["id"]}})
                summarize(client, "local_object", created)
    finally:
        client.close()
    if args.click_local_object:
        reader = MCP(args.binary.resolve(strict=True), public=False)
        try:
            result = reader.tool("diag_read_report_source_direct", {"program": args.program})
            source = result["source"]
            if f"REPORT {args.program}" not in source.upper():
                raise AssertionError("fresh DIAG readback lacks the new report statement")
            print(json.dumps({"phase": "readback", "program": args.program,
                              "source_chars": len(source), "verified": True}))
        finally:
            reader.close()


if __name__ == "__main__":
    main()
