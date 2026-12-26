#!/usr/bin/env python3
"""Tkinter GUI for the WhisPrompt DG-01 protocol proof of concept."""

from __future__ import annotations

import ctypes
import json
import queue
import threading
import time
import tkinter as tk
from dataclasses import asdict
from tkinter import filedialog, ttk

import raw_input_win32 as raw_input
import whisprompt_proto as proto


class DeviceWorker(threading.Thread):
    """Owns the HID handle outside the Tk event loop."""

    def __init__(self, out_queue: queue.Queue):
        super().__init__(daemon=True, name="dg01-device-worker")
        self.out_queue = out_queue
        self.command_queue: queue.Queue[tuple[str, object]] = queue.Queue()
        self.stop_event = threading.Event()
        self.dev = None
        self.connected = False
        self.sequence = 30000
        self.auto_renew = True
        self.renew_seconds = 20.0
        self.next_renew = 0.0
        self.serial_port = "COM8"

    def emit(self, kind: str, **payload) -> None:
        self.out_queue.put((kind, payload))

    def command(self, name: str, payload: object = None) -> None:
        self.command_queue.put((name, payload))

    def stop(self) -> None:
        self.stop_event.set()
        self.command_queue.put(("stop", None))

    def _close_device(self) -> None:
        if self.dev is not None:
            try:
                self.dev.close()
            except Exception:
                pass
        self.dev = None
        self.connected = False

    def _open_device(self) -> bool:
        if self.dev is not None:
            return True
        try:
            self.dev = proto.open_vendor_hid()
            self.connected = True
            self.next_renew = time.monotonic() + self.renew_seconds
            self.emit("status", text="HID connected")
            return True
        except Exception as exc:
            self.emit("error", text=f"HID open failed: {exc}")
            return False

    def _disconnect(self) -> None:
        self._close_device()
        self.emit("status", text="HID disconnected")

    def _initialize(self, use_serial_keepalive: bool = True) -> None:
        if not self._open_device():
            return
        try:
            if use_serial_keepalive:
                self.emit("log", level="info", text=f"serial {self.serial_port}: KEEPALIVE ON")
                try:
                    response = proto.serial_exchange(self.serial_port, "KEEPALIVE ON")
                    for line in response.splitlines():
                        if line.strip():
                            self.emit("log", level="serial", text=line.strip())
                except Exception as exc:
                    self.emit("error", text=f"serial keepalive failed: {exc}")

            self.emit("log", level="info", text=f"writing initialization sequence ({len(proto.INIT_WRITE_SEQUENCE)} commands)")
            self.sequence = proto.initialize_device(self.dev, self.sequence, verbose=False)
            # Match the independently validated path: initialize and listen on separate handles.
            self._close_device()
            if self._open_device():
                self.next_renew = time.monotonic() + self.renew_seconds
                self.emit("log", level="ok", text=f"initialization writes completed; next sequence={self.sequence}")
        except Exception as exc:
            self.emit("error", text=f"initialization failed: {exc}")

    def _serial_command(self, command: str) -> None:
        try:
            self.emit("log", level="info", text=f"serial {self.serial_port}: {command}")
            response = proto.serial_exchange(self.serial_port, command, wait=0.6)
            if response.strip():
                for line in response.splitlines():
                    if line.strip():
                        self.emit("log", level="serial", text=line.strip())
            else:
                self.emit("log", level="warn", text="serial command returned no data")
        except Exception as exc:
            self.emit("error", text=f"serial command failed: {exc}")

    def _renew_now(self) -> None:
        if self.dev is None:
            return
        try:
            self.sequence, parsed = proto.renew_keepalive(self.dev, self.sequence)
            self.emit("keepalive", parsed=parsed)
        except Exception as exc:
            self.emit("error", text=f"HID keepalive renewal failed: {exc}")

    def _handle_command(self, name: str, payload: object) -> None:
        if name == "connect":
            self._open_device()
        elif name == "disconnect":
            self._disconnect()
        elif name == "initialize":
            self._initialize(bool(payload))
        elif name == "serial":
            self._serial_command(str(payload))
        elif name == "renew":
            self._renew_now()
        elif name == "auto_renew":
            self.auto_renew = bool(payload)
            self.next_renew = time.monotonic() + self.renew_seconds
        elif name == "serial_port":
            self.serial_port = str(payload).strip() or "COM8"

    def run(self) -> None:
        while not self.stop_event.is_set():
            while True:
                try:
                    name, payload = self.command_queue.get_nowait()
                except queue.Empty:
                    break
                if name == "stop":
                    break
                self._handle_command(name, payload)

            if self.dev is not None:
                try:
                    data = self.dev.read(64)
                except Exception as exc:
                    self.emit("error", text=f"HID read failed: {exc}")
                    self._close_device()
                    data = None
                if data:
                    parsed = proto.parse_report(data)
                    row = asdict(parsed) if hasattr(parsed, "__dataclass_fields__") else parsed
                    row["host_time"] = time.strftime("%H:%M:%S")
                    if row.get("report_id") == 4:
                        self.emit("key", row=row)
                    elif row.get("report_id") == 3:
                        self.emit("telemetry", row=row)
                    else:
                        self.emit("raw", row=row)

                now = time.monotonic()
                if self.auto_renew and now >= self.next_renew:
                    self._renew_now()
                    self.next_renew = now + self.renew_seconds
            time.sleep(0.002)
        self._close_device()


class WhisPromptGUI(tk.Tk):
    def __init__(self):
        super().__init__()
        self.title("WhisPrompt DG-01 Monitor")
        self.geometry("980x680")
        self.minsize(860, 560)

        self.ui_queue: queue.Queue = queue.Queue()
        self.worker = DeviceWorker(self.ui_queue)
        self.worker.start()

        self.auto_scroll = tk.BooleanVar(value=True)
        self.auto_renew = tk.BooleanVar(value=True)
        self.serial_keepalive_on_init = tk.BooleanVar(value=True)
        self.serial_port = tk.StringVar(value="COM8")
        self.serial_command = tk.StringVar(value="STATUS")
        self.connection_text = tk.StringVar(value="disconnected")
        self.keepalive_text = tk.StringVar(value="keepalive: no reply yet")

        self.key_state_rows = {
            2: ("A / 拇指", "F17"),
            1: ("B / 食指", "F18"),
            0: ("C / 中指", "F19"),
            3: ("Wheel / 滚轮", "F20"),
        }
        self.key_cards: dict[int, dict[str, object]] = {}
        self.telemetry_vars: dict[str, tk.StringVar] = {}
        self.telemetry_signatures: dict[str, tuple] = {}
        self._old_wndproc = None
        self._raw_wndproc = None
        self._raw_input_error = None

        self._build_ui()
        self._install_raw_input_hook()
        self.protocol("WM_DELETE_WINDOW", self.on_close)
        self.after(50, self.poll_worker)
        self.worker.command("connect")

    def _install_raw_input_hook(self) -> None:
        """Subclass this visible Tk window and register it for mouse Raw Input.

        A hidden/zero-size listener window is not reliable for hardware input on
        Windows. Subclassing the real GUI window keeps WM_INPUT delivery in the
        correct foreground/input context while preserving Tk's original WndProc.
        """
        try:
            hwnd = self.winfo_id()
            self._raw_wndproc = raw_input.WNDPROCTYPE(self._raw_wndproc_handler)
            new_proc = ctypes.cast(self._raw_wndproc, ctypes.c_void_p)
            old_proc = raw_input.user32.SetWindowLongPtrW(hwnd, -4, new_proc)  # GWLP_WNDPROC
            if not old_proc:
                raise ctypes.WinError(ctypes.get_last_error())
            self._old_wndproc = old_proc
            device = raw_input.RAWINPUTDEVICE(
                usUsagePage=0x01,
                usUsage=0x02,
                dwFlags=raw_input.RIDEV_INPUTSINK,
                hwndTarget=hwnd,
            )
            if not raw_input.user32.RegisterRawInputDevices(
                ctypes.byref(device), 1, ctypes.sizeof(raw_input.RAWINPUTDEVICE)
            ):
                raise ctypes.WinError(ctypes.get_last_error())
        except Exception as exc:
            self._raw_input_error = exc
            self.ui_queue.put(("log", {"level": "warn", "text": f"Raw Input wheel hook unavailable: {exc}"}))

    def _raw_wndproc_handler(self, hwnd, msg, wparam, lparam):
        if msg == raw_input.WM_INPUT:
            try:
                # Include non-wheel DG-01 mouse events while validating whether
                # rotation is translated as wheel data or another mouse usage.
                parsed = raw_input.parse_raw_mouse_input(lparam, include_nonwheel=True)
                if parsed:
                    kind, payload = parsed
                    self.ui_queue.put((kind, payload))
            except Exception as exc:
                self.ui_queue.put(("log", {"level": "warn", "text": f"Raw Input parse failed: {exc!r}"}))
        if self._old_wndproc:
            return raw_input.user32.CallWindowProcW(
                ctypes.c_void_p(self._old_wndproc), hwnd, msg, wparam, lparam
            )
        return raw_input.user32.DefWindowProcW(hwnd, msg, wparam, lparam)

    def _remove_raw_input_hook(self) -> None:
        if self._old_wndproc:
            try:
                raw_input.user32.SetWindowLongPtrW(
                    self.winfo_id(), -4, ctypes.c_void_p(self._old_wndproc)
                )
            except Exception:
                pass
            self._old_wndproc = None
            self._raw_wndproc = None

    def _build_ui(self) -> None:
        outer = ttk.Frame(self, padding=10)
        outer.pack(fill=tk.BOTH, expand=True)
        outer.columnconfigure(0, weight=1)
        outer.rowconfigure(2, weight=1)

        status = ttk.LabelFrame(outer, text="Device / Telemetry", padding=8)
        status.grid(row=0, column=0, sticky="ew")
        for col in range(6):
            status.columnconfigure(col, weight=1)

        ttk.Label(status, textvariable=self.connection_text, font=("Segoe UI", 10, "bold")).grid(row=0, column=0, sticky="w")
        ttk.Label(status, textvariable=self.keepalive_text).grid(row=0, column=1, columnspan=2, sticky="w", padx=(12, 0))

        telemetry_fields = [
            ("battery", "Battery"),
            ("charging", "Charging raw"),
            ("link", "Link active"),
            ("metric", "Link quality"),
            ("imu", "IMU raw"),
            ("wireless", "Wireless seq"),
        ]
        for index, (key, label) in enumerate(telemetry_fields):
            var = tk.StringVar(value="—")
            self.telemetry_vars[key] = var
            cell = ttk.Frame(status)
            cell.grid(row=1, column=index, sticky="ew", padx=(0, 12), pady=(8, 0))
            ttk.Label(cell, text=label, foreground="#666").pack(anchor="w")
            ttk.Label(cell, textvariable=var, font=("Consolas", 11, "bold")).pack(anchor="w")

        keys = ttk.LabelFrame(outer, text="Input state (5=press start; 1/2/4 imply completed/released; 3=still held)", padding=8)
        keys.grid(row=1, column=0, sticky="ew", pady=(10, 10))
        for col, source in enumerate((2, 1, 0, 3)):
            keys.columnconfigure(col, weight=1)
            name, code = self.key_state_rows[source]
            frame = tk.Frame(keys, bd=1, relief=tk.SOLID, bg="#e8e8e8", highlightthickness=0)
            frame.grid(row=0, column=col, sticky="ew", padx=5, ipady=8)
            title = tk.Label(frame, text=name, bg="#e8e8e8", fg="#222", font=("Segoe UI", 12, "bold"))
            title.pack(pady=(6, 0))
            state = tk.Label(frame, text="RELEASED / UNKNOWN", bg="#e8e8e8", fg="#555", font=("Segoe UI", 10, "bold"))
            state.pack(pady=(3, 0))
            detail = tk.Label(frame, text=f"{code} · no events", bg="#e8e8e8", fg="#666", font=("Consolas", 9))
            detail.pack(pady=(2, 6))
            self.key_cards[source] = {"frame": frame, "title": title, "state": state, "detail": detail}

        bottom = ttk.Frame(outer)
        bottom.grid(row=2, column=0, sticky="nsew")
        bottom.columnconfigure(0, weight=1)
        bottom.rowconfigure(1, weight=1)

        controls = ttk.Frame(bottom)
        controls.grid(row=0, column=0, sticky="ew", pady=(0, 8))

        ttk.Button(controls, text="Connect", command=lambda: self.worker.command("connect")).pack(side=tk.LEFT)
        ttk.Button(controls, text="Disconnect", command=lambda: self.worker.command("disconnect")).pack(side=tk.LEFT, padx=(5, 0))
        ttk.Button(controls, text="Initialize", command=self.initialize).pack(side=tk.LEFT, padx=(12, 0))
        ttk.Checkbutton(controls, text="serial KEEPALIVE before init", variable=self.serial_keepalive_on_init).pack(side=tk.LEFT, padx=(6, 0))
        ttk.Checkbutton(controls, text="auto HID renew 20s", variable=self.auto_renew,
                        command=lambda: self.worker.command("auto_renew", self.auto_renew.get())).pack(side=tk.LEFT, padx=(6, 0))
        ttk.Button(controls, text="Renew now", command=lambda: self.worker.command("renew")).pack(side=tk.LEFT, padx=(5, 0))

        ttk.Separator(controls, orient=tk.VERTICAL).pack(side=tk.LEFT, fill=tk.Y, padx=10)
        ttk.Label(controls, text="Port").pack(side=tk.LEFT)
        port = ttk.Entry(controls, width=7, textvariable=self.serial_port)
        port.pack(side=tk.LEFT, padx=(3, 6))
        port.bind("<FocusOut>", lambda _e: self.worker.command("serial_port", self.serial_port.get()))
        ttk.Entry(controls, width=18, textvariable=self.serial_command).pack(side=tk.LEFT)
        ttk.Button(controls, text="Send serial", command=self.send_serial).pack(side=tk.LEFT, padx=(5, 0))
        ttk.Button(controls, text="STATUS", command=lambda: self.send_serial("STATUS")).pack(side=tk.LEFT, padx=(5, 0))
        ttk.Button(controls, text="CHANNEL", command=lambda: self.send_serial("CHANNEL STATUS")).pack(side=tk.LEFT, padx=(5, 0))

        ttk.Button(controls, text="Save log", command=self.save_log).pack(side=tk.RIGHT)
        ttk.Button(controls, text="Clear", command=self.clear_log).pack(side=tk.RIGHT, padx=(0, 5))
        ttk.Checkbutton(controls, text="auto scroll", variable=self.auto_scroll).pack(side=tk.RIGHT, padx=(0, 8))

        log_frame = ttk.LabelFrame(bottom, text="Event log", padding=5)
        log_frame.grid(row=1, column=0, sticky="nsew")
        log_frame.columnconfigure(0, weight=1)
        log_frame.rowconfigure(0, weight=1)
        self.log = tk.Text(log_frame, wrap=tk.NONE, font=("Consolas", 9), undo=False)
        self.log.grid(row=0, column=0, sticky="nsew")
        yscroll = ttk.Scrollbar(log_frame, orient=tk.VERTICAL, command=self.log.yview)
        yscroll.grid(row=0, column=1, sticky="ns")
        xscroll = ttk.Scrollbar(log_frame, orient=tk.HORIZONTAL, command=self.log.xview)
        xscroll.grid(row=1, column=0, sticky="ew")
        self.log.configure(yscrollcommand=yscroll.set, xscrollcommand=xscroll.set, state=tk.DISABLED)
        self.log.tag_configure("key", foreground="#0b6efd")
        self.log.tag_configure("ok", foreground="#187a2f")
        self.log.tag_configure("warn", foreground="#9a6700")
        self.log.tag_configure("error", foreground="#b42318")
        self.log.tag_configure("serial", foreground="#6f42c1")
        self.log.tag_configure("telemetry", foreground="#666666")

    def initialize(self) -> None:
        self.worker.command("serial_port", self.serial_port.get())
        self.worker.command("initialize", self.serial_keepalive_on_init.get())

    def send_serial(self, command: str | None = None) -> None:
        self.worker.command("serial_port", self.serial_port.get())
        self.worker.command("serial", command or self.serial_command.get())

    def append_log(self, text: str, tag: str = "") -> None:
        self.log.configure(state=tk.NORMAL)
        self.log.insert(tk.END, text + "\n", tag)
        lines = int(self.log.index("end-1c").split(".")[0])
        if lines > 1200:
            self.log.delete("1.0", "300.0")
        self.log.configure(state=tk.DISABLED)
        if self.auto_scroll.get():
            self.log.see(tk.END)

    def clear_log(self) -> None:
        self.log.configure(state=tk.NORMAL)
        self.log.delete("1.0", tk.END)
        self.log.configure(state=tk.DISABLED)

    def save_log(self) -> None:
        path = filedialog.asksaveasfilename(
            parent=self,
            defaultextension=".log",
            filetypes=[("Log files", "*.log"), ("Text files", "*.txt"), ("All files", "*.*")],
        )
        if path:
            with open(path, "w", encoding="utf-8") as f:
                f.write(self.log.get("1.0", tk.END))

    def set_key_visual(self, source: int, pressed: bool | None, detail: str) -> None:
        card = self.key_cards.get(source)
        if not card:
            return
        if pressed is True:
            bg, fg, state = "#177245", "#ffffff", "PRESSED"
        elif pressed is False:
            bg, fg, state = "#e8e8e8", "#222222", "RELEASED"
        else:
            bg, fg, state = "#fff2c7", "#222222", "EVENT"
        for widget in (card["frame"], card["title"], card["state"], card["detail"]):
            widget.configure(bg=bg)
        card["title"].configure(fg=fg)
        card["state"].configure(text=state, fg=fg)
        card["detail"].configure(text=detail, fg=fg if pressed is True else "#555")

    def handle_key_event(self, row: dict) -> None:
        source = row.get("source", -1)
        kind = row.get("kind", -1)
        # kind5 starts a gesture while pressed. Short clicks have no release
        # event, but kind1/2 commit only after the click sequence has completed;
        # kind4 is the long-press release edge. kind3 fires at the long-press
        # threshold while the button is still held.
        if kind in (3, 5):
            pressed = True
        elif kind in (1, 2, 4):
            pressed = False
        else:
            pressed = None
        detail = f"kind={kind} seq={row.get('event_sequence')} ms={row.get('device_ms')}"
        self.set_key_visual(source, pressed, detail)
        text = (f"{row.get('host_time')} KEY source={source} kind={kind} "
                f"seq={row.get('event_sequence')} device_ms={row.get('device_ms')} raw={row.get('raw_hex')}")
        self.append_log(text, "key")

    def handle_mouse_event(self, kind: str, payload: dict) -> None:
        if kind == "dg01_mouse_wheel":
            arrow = "↑" if payload.get("direction") == "up" else "↓"
            detail = (f"scroll {arrow} Δ={payload.get('delta')} "
                      f"{payload.get('axis')} at {payload.get('host_time')}")
            # A rotation is transient; do not overwrite wheel click state.
            self.set_key_visual(3, None, detail)
            self.append_log(
                f"{payload.get('host_time')} WHEEL direction={payload.get('direction')} "
                f"delta={payload.get('delta')} axis={payload.get('axis')}", "key"
            )
        elif kind == "dg01_mouse":
            self.append_log(
                f"{payload.get('host_time')} DG01-MOUSE flags=0x{payload.get('button_flags', 0):04x} "
                f"raw_buttons=0x{payload.get('raw_buttons', 0):08x} "
                f"dx={payload.get('last_x')} dy={payload.get('last_y')}", "telemetry"
            )

    def handle_telemetry(self, row: dict) -> None:
        decoded = row.get("decoded", {})
        name = row.get("event_name")
        if name == "battery":
            percent = decoded.get('battery_percent_raw', '—')
            charging = decoded.get('charging_flag_raw', '—')
            self.telemetry_vars["battery"].set(f"{percent}% raw")
            self.telemetry_vars["charging"].set(str(charging))
            signature = (percent, charging)
            if self.telemetry_signatures.get("battery") != signature:
                self.telemetry_signatures["battery"] = signature
                self.append_log(f"{row.get('host_time')} TELEMETRY battery percent={percent} charging_raw={charging}", "telemetry")
        elif name == "link":
            active = decoded.get('link_active_raw', '—')
            quality = decoded.get('link_quality', '—')
            byte12 = decoded.get('link_byte12_raw', '—')
            quality_text = f"{quality}/4" if isinstance(quality, int) else "—"
            self.telemetry_vars["link"].set(f"active={active}")
            self.telemetry_vars["metric"].set(quality_text)
            self.telemetry_vars["wireless"].set(str(row.get("wireless_sequence", "—")))
            signature = (active, quality)
            if self.telemetry_signatures.get("link") != signature:
                self.telemetry_signatures["link"] = signature
                self.append_log(f"{row.get('host_time')} TELEMETRY link active={active} quality={quality_text} byte12={byte12}", "telemetry")
        elif name == "imu_direction":
            imu_state = decoded.get('imu_state_raw', '—')
            self.telemetry_vars["imu"].set(str(imu_state))
            signature = (imu_state,)
            if self.telemetry_signatures.get("imu") != signature:
                self.telemetry_signatures["imu"] = signature
                self.append_log(f"{row.get('host_time')} TELEMETRY imu_state={imu_state}", "telemetry")

    def poll_worker(self) -> None:
        while True:
            try:
                kind, payload = self.ui_queue.get_nowait()
            except queue.Empty:
                break
            if kind == "status":
                self.connection_text.set(payload["text"])
                self.append_log(f"{time.strftime('%H:%M:%S')} {payload['text']}", "ok")
            elif kind == "error":
                self.connection_text.set("error / disconnected")
                self.append_log(f"{time.strftime('%H:%M:%S')} ERROR {payload['text']}", "error")
            elif kind == "log":
                level = payload.get("level", "info")
                self.append_log(f"{time.strftime('%H:%M:%S')} {payload['text']}", level)
            elif kind == "keepalive":
                parsed = payload.get("parsed", {})
                remaining = parsed.get("remaining_ms", "unknown")
                self.keepalive_text.set(f"keepalive: active={parsed.get('active')} remaining_ms={remaining}")
                self.append_log(f"{time.strftime('%H:%M:%S')} HID keepalive active={parsed.get('active')} remaining_ms={remaining}", "ok")
            elif kind == "key":
                self.handle_key_event(payload["row"])
            elif kind in ("dg01_mouse_wheel", "dg01_mouse"):
                self.handle_mouse_event(kind, payload)
            elif kind == "telemetry":
                self.handle_telemetry(payload["row"])
            elif kind == "raw":
                self.append_log(f"{time.strftime('%H:%M:%S')} RAW {json.dumps(payload['row'], ensure_ascii=False)}", "telemetry")
        self.after(50, self.poll_worker)

    def on_close(self) -> None:
        self._remove_raw_input_hook()
        self.worker.stop()
        self.destroy()


def main() -> None:
    app = WhisPromptGUI()
    app.mainloop()


if __name__ == "__main__":
    main()
