"""Record SAP GUI <-> dispatcher NI frame metadata without storing payloads.

Run this local TCP relay, then connect SAP GUI to 127.0.0.1:3210. The relay
forwards bytes unchanged to 127.0.0.1:3200. Its JSONL output contains only
timestamps, directions, NI payload lengths, and SHA-256 digests. DIAG can carry
credentials and source code, so payloads are deliberately never written.
"""

import argparse
from contextlib import ExitStack
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import socket
import struct
import threading


MAX_NI_FRAME = 32 * 1024 * 1024


def recv_exact(connection: socket.socket, count: int) -> bytes | None:
    chunks = []
    remaining = count
    while remaining:
        chunk = connection.recv(remaining)
        if not chunk:
            if remaining == count:
                return None
            raise ConnectionError("truncated NI frame")
        chunks.append(chunk)
        remaining -= len(chunk)
    return b"".join(chunks)


def relay(source, destination, direction, record, stop):
    try:
        while not stop.is_set():
            header = recv_exact(source, 4)
            if header is None:
                return
            size = struct.unpack(">I", header)[0]
            if size > MAX_NI_FRAME:
                raise ValueError("NI frame exceeds safety limit")
            payload = recv_exact(source, size)
            if payload is None:
                raise ConnectionError("truncated NI payload")
            destination.sendall(header + payload)
            record(
                {
                    "utc": datetime.now(timezone.utc).isoformat(),
                    "direction": direction,
                    "ni_payload_bytes": size,
                    "sha256": hashlib.sha256(payload).hexdigest(),
                },
                payload,
            )
    except (ConnectionError, OSError, ValueError) as error:
        record({"utc": datetime.now(timezone.utc).isoformat(), "direction": direction,
                "event": type(error).__name__})
    finally:
        stop.set()
        for connection in (source, destination):
            try:
                connection.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--listen-port", type=int, default=3210)
    parser.add_argument("--target-host", default="127.0.0.1")
    parser.add_argument("--target-port", type=int, default=3200)
    parser.add_argument("--log", required=True, help="JSONL metadata output; no payloads")
    parser.add_argument("--raw-log", help="optional sensitive JSONL capture with hex payloads; must be outside this repository")
    parser.add_argument("--accept-timeout", type=int, default=180, help="seconds to wait for one GUI connection")
    parser.add_argument("--idle-timeout", type=int, default=600, help="seconds of inactivity before closing the relayed connection")
    args = parser.parse_args()

    raw_path = Path(args.raw_log).resolve() if args.raw_log else None
    repo_root = Path(__file__).resolve().parent.parent
    if raw_path and (not Path(args.raw_log).is_absolute() or raw_path.is_relative_to(repo_root)):
        parser.error("--raw-log must be an absolute path outside this repository")

    lock = threading.Lock()
    with ExitStack() as stack:
        output = stack.enter_context(open(args.log, "x", encoding="utf-8", buffering=1))
        raw_output = None
        if raw_path:
            raw_output = stack.enter_context(open(raw_path, "x", encoding="utf-8", buffering=1))
            os.chmod(raw_path, 0o600)

        def record(item, payload=None):
            with lock:
                output.write(json.dumps(item) + "\n")
                if raw_output is not None and payload is not None:
                    raw_output.write(json.dumps({**item, "hex": payload.hex()}) + "\n")

        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            listener.bind(("127.0.0.1", args.listen_port))
            listener.listen(1)
            listener.settimeout(args.accept_timeout)
            print(f"DIAG metadata relay listening on 127.0.0.1:{args.listen_port}", flush=True)
            client, _ = listener.accept()
            with client, socket.create_connection((args.target_host, args.target_port), timeout=10) as server:
                client.settimeout(args.idle_timeout)
                server.settimeout(args.idle_timeout)
                stop = threading.Event()
                threads = [
                    threading.Thread(target=relay, args=(client, server, "gui_to_sap", record, stop)),
                    threading.Thread(target=relay, args=(server, client, "sap_to_gui", record, stop)),
                ]
                for thread in threads:
                    thread.start()
                for thread in threads:
                    thread.join()


if __name__ == "__main__":
    main()
