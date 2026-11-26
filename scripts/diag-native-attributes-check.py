"""Check Program Attributes Save against a protected native SAP GUI trace.

The DPAPI capture is decrypted in memory and piped to an optional Go test.
The script and test print only structural findings, never raw frame data.
"""

import argparse
import os
from pathlib import Path
import subprocess

import win32crypt


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("test_binary", type=Path, help="server binary built with go test -c")
    parser.add_argument("capture", type=Path, help="protected native diag-save JSONL")
    args = parser.parse_args()
    capture = args.capture.resolve(strict=True)
    if not capture.name.endswith(".jsonl.dpapi"):
        parser.error("capture must be a DPAPI-protected .jsonl.dpapi file")
    plaintext = win32crypt.CryptUnprotectData(capture.read_bytes(), None, None, None, 0)[1]
    env = os.environ.copy()
    env["SAP_DIAG_NATIVE_ATTRIBUTES_STDIN"] = "1"
    result = subprocess.run(
        [str(args.test_binary.resolve(strict=True)),
         "-test.run=^TestNativeAttributesStatusAndSaveFromStdin$", "-test.v"],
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
