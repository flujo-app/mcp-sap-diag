"""Check the DIAG grid decoder against a locally protected native SAP GUI trace.

The capture is decrypted only in memory and passed to the optional Go test on
stdin. Neither this script nor the Go test writes plaintext capture data.
"""

import argparse
import os
from pathlib import Path
import subprocess

import win32crypt


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("test_binary", type=Path, help="binary built with go test -c")
    parser.add_argument("capture", type=Path, help="local .jsonl.dpapi native trace")
    parser.add_argument("frame", type=int, help="one-based server-to-GUI hex frame index")
    args = parser.parse_args()
    capture = args.capture.resolve(strict=True)
    if not capture.name.endswith(".jsonl.dpapi"):
        parser.error("capture must be a DPAPI-protected .jsonl.dpapi file")
    if args.frame < 1:
        parser.error("frame must be positive")

    plaintext = win32crypt.CryptUnprotectData(capture.read_bytes(), None, None, None, 0)[1]
    env = os.environ.copy()
    env["SAP_DIAG_NATIVE_STDIN"] = "1"
    env["SAP_DIAG_NATIVE_FRAME"] = str(args.frame)
    test_name = ({28: "TestNativeA4HGridFollowupFromStdin",
                  30: "TestNativeA4HGridRegistryFromStdin",
                  32: "TestNativeA4HGridRegistryFromStdin"}
                 .get(args.frame, "TestNativeA4HCallbackGridFromStdin"))
    result = subprocess.run(
        [str(args.test_binary.resolve(strict=True)), f"-test.run=^{test_name}$", "-test.v"],
        input=plaintext,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
        check=False,
    )
    del plaintext
    print(result.stdout.decode("utf-8", errors="replace"), end="")
    if result.stderr:
        print(result.stderr.decode("utf-8", errors="replace"), end="")
    raise SystemExit(result.returncode)


if __name__ == "__main__":
    main()
