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
- Controlled-experiment key-event kind semantics for single/double/long press
- One hardware-validated independent capture of physical button events after replaying the captured initialization transcript
- Go `wpctl` implementation of the core HID/serial protocol
- Experimental Go `whismon` native Windows monitor GUI

Experimental/incomplete:

- Initialization depends on the handheld RF link being awake; `daemon` is a proof of concept, not yet a stable replacement client.
- The exact operation/resource/selector enum semantics are only partly decoded.
- Raw Input wheel integration is in the experimental `whismon` GUI, not the headless `wpctl` CLI.

Read [`PROTOCOL.md`](PROTOCOL.md) before using or modifying the code. It separates confirmed facts from inference and unknowns.

## Quick start

```bash
pip install -r requirements.txt
```

Passive HID telemetry/events:

```bash
python python/whisprompt_proto.py listen --seconds 5
```

Serial diagnostics, adjusting the COM port as needed:

```bash
python python/whisprompt_proto.py serial STATUS --port COM8
python python/whisprompt_proto.py serial "CHANNEL STATUS" --port COM8
python python/whisprompt_proto.py serial "KEEPALIVE ON" --port COM8
```

Replay the captured HID initialization transcript:

```bash
python python/whisprompt_proto.py replay-init --base-sequence 30000
```

Experimental listener with initialization and lease renewal:

```bash
python python/whisprompt_proto.py daemon --seconds 60 --serial-port COM8
```

Tkinter monitor GUI:

```bash
python python/whisprompt_gui.py
```

The GUI shows battery/link/IMU telemetry, physical button state cards, HID keepalive replies, serial command responses, and a scrolling raw event log. It can also replay the experimental initialization sequence. On Windows it subclasses the visible Tk window for Raw Input, so DG-01 scroll-wheel rotation is displayed as `scroll ↑` / `scroll ↓` without interfering with wheel-click state.

## Go implementation

Build the headless CLI:

```bash
go build -o wpctl.exe ./cmd/wpctl
```

Useful commands:

```bash
./wpctl.exe status --seconds 2
./wpctl.exe listen --seconds 5
./wpctl.exe serial STATUS --port COM8
./wpctl.exe keepalive --sequence 30000
./wpctl.exe replay-init --base-sequence 30000
./wpctl.exe daemon --seconds 60 --serial-port COM8
```

The reusable `protocol` package implements report 2/3/4 parsing, the official input-frame validation constraints, feature-reply validation, initialization writes, HID keepalive renewal, and CDC serial exchange. `protocol/protocol_test.go` contains byte-level regression tests derived from hardware captures.

## Repository contents

- `python/whisprompt_proto.py` — main Python protocol proof of concept
- `protocol/` — reusable Go protocol package
- `cmd/wpctl/` — headless Go CLI for status/listen/serial/init/keepalive/daemon operations
- `cmd/whismon/` — experimental walk-based Go Windows monitor GUI (debug tool)
- `cmd/whiskey/` — key remapping client: JSON-configured gesture-to-action daemon (keystroke/hold/text/launch/media)
- `go.mod` / `go.sum` — Go module definition
- `python/whisprompt_gui.py` — Tkinter telemetry, button-state, wheel, and event-log monitor
- `python/raw_input_win32.py` — ctypes Windows Raw Input helper used for DG-01 mouse-wheel events
- `PROTOCOL.md` — detailed reverse-engineering notes and byte layouts
- `python/capture_hid.py` — simple vendor-HID capture utility
- `python/capture_all_hid.py` — exploratory multi-collection capture utility; keyboard/mouse collection reads are known to fail on Windows in its current form
- `python/frida_hid_hook.py` — development utility used to observe official-client HID/serial writes
- `captures/` — sanitized evidence captures
- `reverse/` — RE tooling: xref hunter, capstone disassembler, pyghidra decompile script and outputs
- `python/requirements.txt` — runtime Python dependencies

## Safety and legal notes

- Do not send OTA, factory-mode, pairing-clear, reboot, or firmware-modification commands unless you understand the recovery path.
- The raw proprietary executable strings database and local temporary analysis artifacts are intentionally not included.
- Device MACs/serial numbers in published evidence are redacted.
- This is independent interoperability research. No affiliation with or endorsement by the hardware vendor is implied.
