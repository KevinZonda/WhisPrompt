#!/usr/bin/env python3
"""Capture every WhisPrompt DG-01 HID input collection to JSONL."""
import argparse
import json
import threading
import time

import hid

VID = 0x303A
PID = 0x8001


def reader(path, label, start, end, output, lock, counter):
    dev = hid.device()
    dev.open_path(path)
    dev.set_nonblocking(True)
    while time.monotonic() < end:
        data = dev.read(64)
        if data:
            row = {
                "t": round(time.monotonic() - start, 6),
                "if": label,
                "data": bytes(data).hex(),
            }
            with lock:
                output.write(json.dumps(row, separators=(",", ":")) + "\n")
                output.flush()
                counter[0] += 1
        time.sleep(0.001)
    dev.close()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--seconds", type=float, default=30.0)
    parser.add_argument("--out", required=True)
    args = parser.parse_args()
    infos = []
    for d in hid.enumerate(VID, PID):
        label = f"up{d['usage_page']:04x}_u{d['usage']:04x}"
        infos.append((d["path"], label))
    if not infos:
        raise SystemExit("WhisPrompt HID interfaces not found")
    start = time.monotonic()
    end = start + args.seconds
    counter = [0]
    lock = threading.Lock()
    with open(args.out, "w", encoding="utf-8") as output:
        threads = [threading.Thread(target=reader, args=(p, label, start, end, output, lock, counter)) for p, label in infos]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join()
    print(f"captured {counter[0]} reports from {len(infos)} interfaces to {args.out}")


if __name__ == "__main__":
    main()
