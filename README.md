# WhisPrompt DG-01 Host Protocol Notes

Reverse-engineering notes and a Python proof of concept for talking to the WhisPrompt DG-01 USB receiver without the official desktop client.

Scope: **PC ↔ DG-01 receiver** only. The receiver terminates the proprietary handheld radio link, so a replacement host client does not need to reverse the handheld radio firmware.

## Status

Working/proven:

- USB topology identification: CDC ACM serial, vendor HID, standard USB Audio Class microphone
- CDC serial diagnostic command client
- Vendor HID telemetry parser for battery/link/IMU reports
- Vendor HID key-event report parser
- HID output-report framing and Feature-report reply framing
- HID keepalive renewal command capture
- One hardware-validated independent capture of physical button events after replaying the captured initialization transcript

Experimental/incomplete:

- Initialization and key-event activation are not yet reliably repeatable.
- The exact operation/resource/selector enum semantics are only partly decoded.
- Key event kinds `1/3/4/5` are not fully decoded.
- `daemon` is a proof of concept, not yet a stable replacement client.

Read [`PROTOCOL.md`](PROTOCOL.md) before using or modifying the code. It separates confirmed facts from inference and unknowns.

## Quick start

```bash
pip install -r requirements.txt
```

Passive HID telemetry/events:

```bash
python whisprompt_proto.py listen --seconds 5
```

Serial diagnostics, adjusting the COM port as needed:

```bash
python whisprompt_proto.py serial STATUS --port COM8
python whisprompt_proto.py serial "CHANNEL STATUS" --port COM8
python whisprompt_proto.py serial "KEEPALIVE ON" --port COM8
```

Replay the captured HID initialization transcript:

```bash
python whisprompt_proto.py replay-init --base-sequence 30000
```

Experimental listener with initialization and lease renewal:

```bash
python whisprompt_proto.py daemon --seconds 60 --serial-port COM8
```

Tkinter monitor GUI:

```bash
python whisprompt_gui.py
```

The GUI shows battery/link/IMU telemetry, physical button state cards, HID keepalive replies, serial command responses, and a scrolling raw event log. It can also replay the experimental initialization sequence. On Windows it subclasses the visible Tk window for Raw Input, so DG-01 scroll-wheel rotation is displayed as `scroll ↑` / `scroll ↓` without interfering with wheel-click state.

## Repository contents

- `whisprompt_proto.py` — main protocol proof of concept
- `whisprompt_gui.py` — Tkinter telemetry, button-state, wheel, and event-log monitor
- `raw_input_win32.py` — ctypes Windows Raw Input helper used for DG-01 mouse-wheel events
- `PROTOCOL.md` — detailed reverse-engineering notes and byte layouts
- `capture_hid.py` — simple vendor-HID capture utility
- `capture_all_hid.py` — exploratory multi-collection capture utility; keyboard/mouse collection reads are known to fail on Windows in its current form
- `frida_hid_hook.py` — development utility used to observe official-client HID/serial writes
- `captures/` — sanitized evidence captures
- `requirements.txt` — runtime Python dependencies

## Safety and legal notes

- Do not send OTA, factory-mode, pairing-clear, reboot, or firmware-modification commands unless you understand the recovery path.
- The raw proprietary executable strings database and local temporary analysis artifacts are intentionally not included.
- Device MACs/serial numbers in published evidence are redacted.
- This is independent interoperability research. No affiliation with or endorsement by the hardware vendor is implied.
