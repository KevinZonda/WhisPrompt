#!/usr/bin/env python3
"""Capture WhisPrompt DG-01 vendor-defined HID input reports to JSONL."""
import argparse
import json
import time

import hid

VID = 0x303A
PID = 0x8001
USAGE_PAGE = 0xFF00
USAGE = 1


def find_vendor_interface():
    matches = [
        d for d in hid.enumerate(VID, PID)
        if d.get("usage_page") == USAGE_PAGE and d.get("usage") == USAGE
    ]
    if not matches:
        raise SystemExit("WhisPrompt vendor-defined HID interface not found")
    if len(matches) > 1:
        raise SystemExit(f"ambiguous WhisPrompt HID interfaces: {matches!r}")
    return matches[0]["path"]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--seconds", type=float, default=30.0)
    parser.add_argument("--out", required=True)
    args = parser.parse_args()

    dev = hid.device()
    dev.open_path(find_vendor_interface())
    dev.set_nonblocking(True)
    start = time.monotonic()
    end = start + args.seconds
    count = 0
    with open(args.out, "w", encoding="utf-8") as output:
        while time.monotonic() < end:
            data = dev.read(64)
            if data:
                count += 1
                output.write(json.dumps({
                    "t": round(time.monotonic() - start, 6),
                    "data": bytes(data).hex(),
                }, separators=(",", ":")) + "\n")
                output.flush()
            time.sleep(0.001)
    dev.close()
    print(f"captured {count} reports to {args.out}")


if __name__ == "__main__":
    main()
