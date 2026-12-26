#!/usr/bin/env python3
"""WhisPrompt DG-01 host-protocol proof of concept.

Read-only telemetry/event decoding is the stable part of this module.  The
`write-command` and `replay-init` subcommands are included for protocol
experimentation and are based on observed official-client writes, not on a
vendor specification.
"""
from __future__ import annotations

import argparse
import json
import time
from dataclasses import asdict, dataclass
from typing import Optional

import hid

VID = 0x303A
PID = 0x8001
VENDOR_USAGE_PAGE = 0xFF00
VENDOR_USAGE = 1

SOURCE_NAMES = {
    0: "btn_a/internal0 (physical C, F19) [inferred]",
    1: "btn_b/internal1 (physical B, F18) [inferred]",
    2: "btn_c/internal2 (physical A, F17) [inferred]",
    3: "wheel/internal3 (F20) [inferred]",
}

# Key-event kind semantics.  The valid range 1..5 is pinned by the input
# report validator in WhisPrompt.exe (byte3-1 must be < 5); the names are
# inference from controlled press tests correlated with the client voice logs:
#   kind5 fires at the press-down edge, kind4 at release (voice capture
#   draining aligns with it), kind1 appears ~500ms after a lone tap,
#   kind2 only in double-click rounds, kind3 at a fixed ~360-390ms while held.
# Pinned by controlled gesture experiments 2026-12-25 (captures/gesture-clean.jsonl):
# kind5 = gesture sequence start (first press down only; the 2nd press of a
# double-click emits no kind5). kind3 = long-press threshold crossing at a
# fixed ~380ms while still held. kind4 = release of a long press only (short
# clicks emit no release event). kind1 = single-click commit at ~500ms (double
# window expiry). kind2 = double-click commit after the second press completes
# (338-500ms after the first down). No triple-click kind exists: a triple
# parses as double-commit + new single sequence. Flags stay 0 for physical
# events; there is no click-count field in the frame.
KIND_NAMES = {
    1: "single_click",
    2: "double_click",
    3: "long_press_threshold",
    4: "long_release",
    5: "press_down",
}
# The validator additionally requires flags == 0 for kinds 1,2,3,5 (bitmask
# 0x17); kind4 (release) may carry flags=1, plausibly a synthetic release
# (lease lapse / held-keys-cleanup paths mention synthesized releases).

TELEMETRY_NAMES = {
    # The report-3 validator in WhisPrompt.exe accepts exactly these three
    # event types; anything else is a malformed notify.
    0x01: "imu_direction",
    0x08: "battery",
    0x09: "link",
}


@dataclass
class TelemetryEvent:
    report_id: int
    protocol_version: int
    event_type: int
    event_name: str
    declared_length: int
    header_u32: int
    payload_hex: str
    wireless_sequence: int
    tail_hex: str
    decoded: dict


@dataclass
class KeyEvent:
    report_id: int
    protocol_version: int
    source: int
    source_name: str
    kind: int
    kind_name: str
    event_sequence: int
    device_ms: int
    flags: int
    wireless_sequence: int
    tail: int
    raw_hex: str


def u32le(data: bytes, offset: int) -> int:
    return int.from_bytes(data[offset:offset + 4], "little")


def find_vendor_interface() -> bytes:
    matches = [
        d for d in hid.enumerate(VID, PID)
        if d.get("usage_page") == VENDOR_USAGE_PAGE and d.get("usage") == VENDOR_USAGE
    ]
    if not matches:
        raise RuntimeError("WhisPrompt DG-01 vendor HID interface not found")
    if len(matches) != 1:
        raise RuntimeError(f"ambiguous DG-01 vendor HID interfaces: {matches!r}")
    return matches[0]["path"]


def open_vendor_hid() -> hid.device:
    dev = hid.device()
    dev.open_path(find_vendor_interface())
    dev.set_nonblocking(True)
    return dev


def _signed8(value: int) -> int:
    return value - 256 if value >= 128 else value


def _parse_mouse_report(b: bytes) -> dict:
    # Report ID 2 is the standard mouse/touchpad collection, not a vendor
    # status frame. Wire format: buttons, x/i16le, y/i16le, wheel/i8, pan/i8.
    return {
        "type": "mouse",
        "report_id": b[0],
        "buttons_raw": b[1],
        "primary_button": bool(b[1] & 1),
        "x": int.from_bytes(b[2:4], "little", signed=True),
        "y": int.from_bytes(b[4:6], "little", signed=True),
        "wheel": _signed8(b[6]),
        "pan": _signed8(b[7]),
        "neutral": (b[1] & 0x1F) == 0 and all(x == 0 for x in b[2:8]),
        "raw_hex": b[:8].hex(),
    }


def parse_report(data: bytes | list[int]) -> Optional[TelemetryEvent | KeyEvent | dict]:
    b = bytes(data)
    if len(b) < 19:
        # The client validator accepts mouse report 2 as an 8-byte frame and
        # report 4 key events in both 13-byte and 19-byte frames.
        if len(b) >= 8 and b[0] == 0x02:
            return _parse_mouse_report(b)
        if len(b) >= 13 and b[0] == 0x04:
            return _parse_key_event(b)
        return {"type": "short_report", "raw_hex": b.hex()}
    report_id, version = b[0], b[1]
    if report_id == 0x02:
        return _parse_mouse_report(b)
    if report_id == 0x03:
        event_type = b[2]
        payload = b[8:13]
        decoded: dict = {"payload_bytes": list(payload)}
        name = TELEMETRY_NAMES.get(event_type, f"unknown_0x{event_type:02x}")
        if event_type == 0x08:
            decoded.update({
                # Empirical mapping. p0 is 0x09 in all observed samples; p1 is zero.
                "state_flags_raw": payload[2],
                "battery_percent_raw": payload[3],
                "charging_flag_raw": payload[4],
            })
        elif event_type == 0x09:
            if b[4] == 2:
                decoded.update({
                    "link_subtype2_u16": b[5] | (b[6] << 8),
                    "link_subtype2_code": payload[2],
                })
            else:
                decoded.update({
                    "link_active": payload[2] == 1,
                    "link_active_raw": payload[2],
                    "link_quality": payload[3],
                    "link_byte12_raw": payload[4],
                })
        elif event_type == 0x01:
            decoded.update({
                "imu_state_raw": payload[2],
            })
        return TelemetryEvent(
            report_id=report_id,
            protocol_version=version,
            event_type=event_type,
            event_name=name,
            declared_length=b[3],
            header_u32=u32le(b, 4),
            payload_hex=payload.hex(),
            wireless_sequence=u32le(b, 13),
            tail_hex=b[17:19].hex(),
            decoded=decoded,
        )
    if report_id == 0x04:
        return _parse_key_event(b)
    return {"type": "unknown_report", "report_id": report_id, "raw_hex": b[:19].hex()}


def _parse_key_event(b: bytes) -> KeyEvent:
    source = b[2]
    # A 13-byte frame carries no wireless sequence/tail; the validator in
    # WhisPrompt.exe accepts both 13-byte and 19-byte key reports.
    wireless_sequence = u32le(b, 13) if len(b) >= 17 else 0
    tail = int.from_bytes(b[17:19], "little") if len(b) >= 19 else 0
    return KeyEvent(
        report_id=b[0],
        protocol_version=b[1],
        source=source,
        source_name=SOURCE_NAMES.get(source, f"unknown_{source}"),
        kind=b[3],
        kind_name=KIND_NAMES.get(b[3], f"unknown_{b[3]}"),
        event_sequence=u32le(b, 4),
        device_ms=u32le(b, 8),
        flags=b[12],
        wireless_sequence=wireless_sequence,
        tail=tail,
        raw_hex=b[:19].hex(),
    )


def listen(seconds: float) -> None:
    dev = open_vendor_hid()
    start = time.monotonic()
    end = start + seconds
    try:
        while time.monotonic() < end:
            data = dev.read(64)
            if data:
                parsed = parse_report(data)
                row = asdict(parsed) if hasattr(parsed, "__dataclass_fields__") else parsed
                row["t"] = round(time.monotonic() - start, 6)
                print(json.dumps(row, ensure_ascii=False, separators=(",", ":")), flush=True)
            time.sleep(0.001)
    finally:
        dev.close()


def make_output_report(op: int, resource: int, selector: int, sequence: int, payload: bytes = b"") -> bytes:
    """Build the 19-byte vendor HID output report observed from the client.

    Layout confirmed from captured writes:
      report-id, protocol-version, op, resource, selector, seq16le, payload[12]
    """
    payload = payload[:12].ljust(12, b"\0")
    return bytes((0x03, 0x02, op & 0xFF, resource & 0xFF, selector & 0xFF,
                  sequence & 0xFF, (sequence >> 8) & 0xFF)) + payload


def write_command(op: int, resource: int, selector: int, sequence: int, payload_hex: str) -> None:
    payload = bytes.fromhex(payload_hex) if payload_hex else b""
    report = make_output_report(op, resource, selector, sequence, payload)
    dev = open_vendor_hid()
    try:
        written = dev.write(report)
        print(json.dumps({"written": written, "hex": report.hex()}, separators=(",", ":")))
    finally:
        dev.close()


# Exact initialization write order and relative timing observed from the
# official client while the handheld was connected.  One independent run that
# replayed this sequence was followed by report-ID-4 key events, but later
# repetitions were not reliable enough to prove causality.  Treat this as the
# best currently captured initialization transcript, not a fully decoded or
# proven state machine.
STARTUP_WRITE_SEQUENCE = [
    (2, 1, 2, '000000000000000000000000'),
    (1, 2, 2, '000200010000000000000000'),
    (2, 1, 1, '000200020100000000000000'),
    (2, 1, 1, '000200020200000000000000'),
    (2, 1, 1, '000200020300000000000000'),
    (2, 1, 3, '000100020000000000000000'),
    (2, 1, 4, '000100020000000000000000'),
    (2, 1, 1, '000200030100000000000000'),
    (2, 1, 1, '000200030200000000000000'),
    (2, 1, 1, '000200030300000000000000'),
    (2, 1, 3, '000100030000000000000000'),
    (2, 1, 4, '000100030000000000000000'),
    (2, 1, 1, '000200010100000000000000'),
    (2, 1, 1, '000200010200000000000000'),
    (2, 1, 1, '000200010300000000000000'),
    (2, 1, 3, '000100010000000000000000'),
    (2, 1, 4, '000100010000000000000000'),
    (2, 1, 1, '000200000100000000000000'),
    (2, 1, 1, '000200000200000000000000'),
    (2, 1, 1, '000200000300000000000000'),
    (2, 1, 3, '000100000000000000000000'),
    (2, 1, 4, '000100000000000000000000'),
]

# NOTE: the op4/op5/selector-9 "post-binding" writes previously included here
# were removed on 2026-12-25 capture evidence: frida recordings of two full
# official-client sessions (captures/frida-full-reinit.jsonl) show the client
# never sends them.  They originated from manual probing, and op4 replying
# with status=1 simply means the operation is unsupported.
INIT_WRITE_SEQUENCE = STARTUP_WRITE_SEQUENCE

# Delay after each corresponding write, copied from the successful capture.
# Several commands are asynchronous; the long pauses are intentional.
INIT_WRITE_DELAYS = [
    0.060, 0.113, 0.262, 0.016, 0.012, 0.018, 0.046,
    0.016, 0.015, 0.015, 0.015, 0.046, 0.015, 0.016,
    0.015, 0.016, 0.045, 0.015, 0.016, 0.016, 0.015,
    0.036,
]


def hid_request(dev: hid.device, op: int, resource: int, selector: int,
                sequence: int, payload: bytes = b"", reply_delay: float = 0.025) -> bytes:
    """Write one command and fetch its report-3 feature reply.

    Reply framing observed on hardware:
      byte 7: status/result class (zero is success in observed replies)
      byte 8: reply payload length
      byte 9...: reply payload
    """
    report = make_output_report(op, resource, selector, sequence, payload)
    written = dev.write(report)
    if written != len(report):
        raise IOError(f"short HID write: {written} != {len(report)}")
    deadline = time.monotonic() + max(0.5, reply_delay)
    time.sleep(reply_delay)
    last_reply = b""
    while time.monotonic() < deadline:
        reply = bytes(dev.get_feature_report(0x03, 64))
        last_reply = reply
        if len(reply) >= 10 and reply[:5] == report[:5] and reply[5:7] == report[5:7]:
            return reply
        time.sleep(0.02)
    raise IOError(f"reply header mismatch: request={report.hex()} reply={last_reply.hex()}")


def parse_reply(reply: bytes) -> dict:
    length = reply[8] if len(reply) > 8 else 0
    end = min(len(reply), 9 + length)
    return {
        "length": length,
        "status": reply[7] if len(reply) > 7 else None,
        "payload_hex": reply[9:end].hex(),
        "raw_hex": reply[:19].hex(),
    }


def initialize_device(dev: hid.device, base_sequence: int = 1,
                      delay: float | None = None, verbose: bool = False) -> int:
    """Replay the validated initialization writes.

    These commands are asynchronous and some do not produce a prompt matching
    feature reply.  Therefore initialization deliberately mirrors the captured
    write timing instead of treating every write as a synchronous RPC.
    """
    sequence = base_sequence
    for index, (op, resource, selector, payload_hex) in enumerate(INIT_WRITE_SEQUENCE):
        report = make_output_report(op, resource, selector, sequence,
                                    bytes.fromhex(payload_hex))
        written = dev.write(report)
        if written != len(report):
            raise IOError(f"short HID write: {written} != {len(report)}")
        if verbose:
            print(json.dumps({"type": "init_write", "index": index,
                              "hex": report.hex()}, separators=(",", ":")), flush=True)
        wait = INIT_WRITE_DELAYS[index] if delay is None else delay
        if wait:
            time.sleep(wait)
        sequence += 1
    return sequence


def renew_keepalive(dev: hid.device, sequence: int, verbose: bool = False) -> tuple[int, dict]:
    # This exact request was captured at client startup.  Its reply payload is
    # observed as active(1), remaining_ms(u24le=89999), wake_pending(0).
    reply = hid_request(dev, 1, 2, 2, sequence,
                        bytes.fromhex('000100010000000000000000'))
    parsed = parse_reply(reply)
    payload = bytes.fromhex(parsed["payload_hex"])
    if len(payload) >= 5:
        parsed["source_or_padding"] = payload[0]
        parsed["active"] = payload[1]
        parsed["remaining_ms"] = int.from_bytes(payload[2:5], "little")
    if verbose:
        print(json.dumps({"type": "keepalive", **parsed}, separators=(",", ":")), flush=True)
    return sequence + 1, parsed


def serial_exchange(port: str, command: str, baud: int = 115200, wait: float = 0.35) -> str:
    import serial
    ser = serial.Serial(port, baudrate=baud, timeout=wait)
    try:
        ser.reset_input_buffer()
        ser.write((command + "\n").encode("ascii"))
        ser.flush()
        end = time.monotonic() + wait
        lines = []
        while time.monotonic() < end:
            chunk = ser.read(512)
            if chunk:
                lines.append(chunk.decode("utf-8", "replace"))
        return "".join(lines)
    finally:
        ser.close()


def daemon(seconds: float, renew_seconds: float = 20.0, verbose_init: bool = False,
           serial_port: str | None = "COM8") -> None:
    """Initialize, listen, and keep the input-event lease alive."""
    if serial_port:
        try:
            serial_exchange(serial_port, "KEEPALIVE ON")
        except Exception as exc:
            print(json.dumps({"type": "serial_keepalive_error", "error": str(exc)},
                             separators=(",", ":")), flush=True)
    dev = open_vendor_hid()
    # The validated independent run used 30000.  Official clients use varying
    # positive 15-bit-looking process-local values and increment them.
    sequence = 30000
    start = time.monotonic()
    end = start + seconds
    next_renew = start + renew_seconds
    try:
        sequence = initialize_device(dev, sequence, verbose=verbose_init)
        # Match the validated independent path: initialization and the event
        # listener use separate HID open handles.
        dev.close()
        dev = open_vendor_hid()
        while time.monotonic() < end:
            now = time.monotonic()
            if now >= next_renew:
                sequence, _ = renew_keepalive(dev, sequence, verbose=True)
                next_renew = now + renew_seconds
            data = dev.read(64)
            if data:
                parsed = parse_report(data)
                row = asdict(parsed) if hasattr(parsed, "__dataclass_fields__") else parsed
                row["t"] = round(time.monotonic() - start, 6)
                print(json.dumps(row, ensure_ascii=False, separators=(",", ":")), flush=True)
            time.sleep(0.001)
    finally:
        dev.close()


def replay_init(base_sequence: int = 1, delay: float | None = None) -> None:
    dev = open_vendor_hid()
    try:
        sequence = initialize_device(dev, base_sequence, delay=delay, verbose=True)
        print(json.dumps({"type": "init_complete", "commands": len(INIT_WRITE_SEQUENCE),
                          "next_sequence": sequence}, separators=(",", ":")), flush=True)
    finally:
        dev.close()


def serial_command(port: str, command: str, baud: int = 115200, wait: float = 0.5) -> None:
    import serial

    ser = serial.Serial(port, baud, bytesize=8, parity="N", stopbits=1,
                        timeout=0.15, write_timeout=1)
    try:
        ser.reset_input_buffer()
        ser.write(command.encode("ascii") + b"\n")
        ser.flush()
        end = time.monotonic() + wait
        out = bytearray()
        while time.monotonic() < end:
            out += ser.read(8192)
            time.sleep(0.02)
        print(out.decode("utf-8", "replace"), end="")
    finally:
        ser.close()


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__)
    sub = ap.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("listen", help="decode vendor HID input reports")
    p.add_argument("--seconds", type=float, default=10)

    p = sub.add_parser("serial", help="send one benign ASCII serial command")
    p.add_argument("command", help="for example: STATUS, INFO, 'PAIR INFO', 'CHANNEL STATUS', 'KEYMAP GET'")
    p.add_argument("--port", default="COM8")
    p.add_argument("--baud", type=int, default=115200)
    p.add_argument("--wait", type=float, default=0.5)

    p = sub.add_parser("write-command", help="experimental: write one raw vendor HID command")
    p.add_argument("op", type=lambda x: int(x, 0))
    p.add_argument("resource", type=lambda x: int(x, 0))
    p.add_argument("selector", type=lambda x: int(x, 0))
    p.add_argument("sequence", type=lambda x: int(x, 0))
    p.add_argument("payload_hex", nargs="?", default="")

    p = sub.add_parser("replay-init", help="experimental: replay observed client initialization writes")
    p.add_argument("--base-sequence", type=lambda x: int(x, 0), default=1)
    p.add_argument("--delay", type=float, default=None,
                   help="override every captured inter-write delay; omit to use official timing")

    p = sub.add_parser("daemon", help="initialize, listen, and renew the input lease")
    p.add_argument("--seconds", type=float, default=60)
    p.add_argument("--renew-seconds", type=float, default=20)
    p.add_argument("--serial-port", default="COM8")
    p.add_argument("--no-serial-keepalive", action="store_true")
    p.add_argument("--verbose-init", action="store_true")

    args = ap.parse_args()
    if args.cmd == "listen":
        listen(args.seconds)
    elif args.cmd == "serial":
        serial_command(args.port, args.command, args.baud, args.wait)
    elif args.cmd == "write-command":
        write_command(args.op, args.resource, args.selector, args.sequence, args.payload_hex)
    elif args.cmd == "replay-init":
        replay_init(args.base_sequence, args.delay)
    elif args.cmd == "daemon":
        daemon(args.seconds, args.renew_seconds, args.verbose_init,
               None if args.no_serial_keepalive else args.serial_port)


if __name__ == "__main__":
    main()
