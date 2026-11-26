"""Audit an accepted, DPAPI-protected SE09 DIAG bulk transfer in memory.

Usage: python scripts/diag-accepted-se09-geometry-check.py TEST_BINARY CAPTURE.dpapi
The Go test prints counts, offsets, and token classes only. No raw transfer is
written or returned.
"""

import os
from pathlib import Path
import subprocess
import sys

import win32crypt


def main() -> None:
    if len(sys.argv) != 3:
        raise SystemExit("usage: diag-accepted-se09-geometry-check.py TEST_BINARY CAPTURE.dpapi")
    test_binary = Path(sys.argv[1]).resolve(strict=True)
    capture = Path(sys.argv[2]).resolve(strict=True)
    if not capture.name.endswith(".jsonl.dpapi"):
        raise SystemExit("capture must be a DPAPI-protected .jsonl.dpapi file")
    plaintext = win32crypt.CryptUnprotectData(capture.read_bytes(), None, None, None, 0)[1]
    env = os.environ.copy()
    env["SAP_DIAG_ACCEPTED_SE09_BULK_SCAN"] = "1"
    result = subprocess.run(
        [str(test_binary), "-test.run=^TestAcceptedSE09BulkGeometryFromStdin$", "-test.v"],
        input=plaintext, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        env=env, check=False,
    )
    del plaintext
    print(result.stdout.decode("utf-8", errors="replace"), end="")
    if result.stderr:
        print(result.stderr.decode("utf-8", errors="replace"), end="")
    raise SystemExit(result.returncode)


if __name__ == "__main__":
    main()
