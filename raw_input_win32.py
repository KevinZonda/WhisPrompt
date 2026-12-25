#!/usr/bin/env python3
"""Windows Raw Input helpers for DG-01 mouse/wheel events.

hidapi cannot normally read Windows' system keyboard/mouse HID collections.
Raw Input is the supported user-mode path and also lets us filter events by the
originating device hardware ID. The caller must register a real, visible window
for Raw Input; hidden/zero-size windows are not reliable for hardware input.
"""

from __future__ import annotations

import ctypes
import time
from ctypes import wintypes

user32 = ctypes.WinDLL("user32", use_last_error=True)

WM_INPUT = 0x00FF
RIM_TYPEMOUSE = 0
RID_INPUT = 0x10000003
RIDI_DEVICENAME = 0x20000007
RIDEV_INPUTSINK = 0x00000100
RI_MOUSE_WHEEL = 0x0400
RI_MOUSE_HWHEEL = 0x0800

WNDPROCTYPE = ctypes.WINFUNCTYPE(
    ctypes.c_ssize_t,
    wintypes.HWND,
    wintypes.UINT,
    wintypes.WPARAM,
    wintypes.LPARAM,
)


class RAWINPUTHEADER(ctypes.Structure):
    _fields_ = [
        ("dwType", wintypes.DWORD),
        ("dwSize", wintypes.DWORD),
        ("hDevice", wintypes.HANDLE),
        ("wParam", wintypes.WPARAM),
    ]


class RAWMOUSE(ctypes.Structure):
    # Win32 lays usButtonFlags/usButtonData in a union overlapping ulButtons.
    # The flattened representation is therefore 24 bytes, not 28.
    _fields_ = [
        ("usFlags", wintypes.USHORT),
        ("_padding", wintypes.USHORT),
        ("usButtonFlags", wintypes.USHORT),
        ("usButtonData", wintypes.USHORT),
        ("ulRawButtons", wintypes.ULONG),
        ("lLastX", wintypes.LONG),
        ("lLastY", wintypes.LONG),
        ("ulExtraInformation", wintypes.ULONG),
    ]


class RAWINPUTDEVICE(ctypes.Structure):
    _fields_ = [
        ("usUsagePage", wintypes.USHORT),
        ("usUsage", wintypes.USHORT),
        ("dwFlags", wintypes.DWORD),
        ("hwndTarget", wintypes.HWND),
    ]


user32.GetRawInputData.argtypes = [wintypes.HANDLE, wintypes.UINT, wintypes.LPVOID, ctypes.POINTER(wintypes.UINT), wintypes.UINT]
user32.GetRawInputData.restype = wintypes.UINT
user32.GetRawInputDeviceInfoW.argtypes = [wintypes.HANDLE, wintypes.UINT, wintypes.LPVOID, ctypes.POINTER(wintypes.UINT)]
user32.GetRawInputDeviceInfoW.restype = wintypes.UINT
user32.RegisterRawInputDevices.argtypes = [ctypes.POINTER(RAWINPUTDEVICE), wintypes.UINT, wintypes.UINT]
user32.RegisterRawInputDevices.restype = wintypes.BOOL
user32.DefWindowProcW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
user32.DefWindowProcW.restype = ctypes.c_ssize_t
user32.SetWindowLongPtrW.argtypes = [wintypes.HWND, ctypes.c_int, ctypes.c_void_p]
user32.SetWindowLongPtrW.restype = ctypes.c_ssize_t
user32.CallWindowProcW.argtypes = [ctypes.c_void_p, wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
user32.CallWindowProcW.restype = ctypes.c_ssize_t


def _device_name(handle: int) -> str:
    size = wintypes.UINT(0)
    result = user32.GetRawInputDeviceInfoW(handle, RIDI_DEVICENAME, None, ctypes.byref(size))
    if result == 0xFFFFFFFF or size.value == 0:
        return ""
    buf = ctypes.create_unicode_buffer(size.value)
    result = user32.GetRawInputDeviceInfoW(handle, RIDI_DEVICENAME, buf, ctypes.byref(size))
    if result == 0xFFFFFFFF:
        return ""
    return buf.value


def _signed16(value: int) -> int:
    return value - 65536 if value >= 32768 else value


def parse_raw_mouse_input(hrawinput: int, vid: int = 0x303A, pid: int = 0x8001,
                          debug_all: bool = False, include_nonwheel: bool = False) -> tuple[str, dict] | None:
    """Parse one WM_INPUT LPARAM as a mouse event.

    Returns `(event_kind, payload)` or None. `event_kind` is one of
    `dg01_mouse_wheel`, `dg01_mouse`, `other_mouse_wheel`, or `other_mouse`.
    Positive wheel deltas are up; negative wheel deltas are down.
    """
    size = wintypes.UINT(0)
    result = user32.GetRawInputData(hrawinput, RID_INPUT, None, ctypes.byref(size), ctypes.sizeof(RAWINPUTHEADER))
    if result == 0xFFFFFFFF or size.value == 0:
        return None
    buf = (ctypes.c_byte * size.value)()
    result = user32.GetRawInputData(hrawinput, RID_INPUT, buf, ctypes.byref(size), ctypes.sizeof(RAWINPUTHEADER))
    if result == 0xFFFFFFFF:
        return None
    header = RAWINPUTHEADER.from_buffer_copy(bytes(buf)[:ctypes.sizeof(RAWINPUTHEADER)])
    if header.dwType != RIM_TYPEMOUSE:
        return None

    name = _device_name(header.hDevice)
    wanted = f"VID_{vid:04X}&PID_{pid:04X}".lower()
    matched = wanted in name.lower()
    if not matched and not debug_all:
        return None

    offset = ctypes.sizeof(RAWINPUTHEADER)
    mouse = RAWMOUSE.from_buffer_copy(bytes(buf)[offset:offset + ctypes.sizeof(RAWMOUSE)])
    horizontal = bool(mouse.usButtonFlags & RI_MOUSE_HWHEEL)
    vertical = bool(mouse.usButtonFlags & RI_MOUSE_WHEEL)
    wheel = horizontal or vertical
    if not wheel and not include_nonwheel:
        return None
    if not wheel and not (mouse.usButtonFlags or mouse.ulRawButtons or mouse.lLastX or mouse.lLastY):
        return None

    delta = _signed16(mouse.usButtonData) if wheel else 0
    direction = "down" if delta < 0 else "up"
    axis = "horizontal" if horizontal else "vertical"
    if matched:
        event_kind = "dg01_mouse_wheel" if wheel else "dg01_mouse"
    else:
        event_kind = "other_mouse_wheel" if wheel else "other_mouse"
    return event_kind, {
        "axis": axis if wheel else "none",
        "direction": direction if wheel else "event",
        "delta": delta,
        "button_flags": mouse.usButtonFlags,
        "raw_buttons": mouse.ulRawButtons,
        "device_name": name,
        "last_x": mouse.lLastX,
        "last_y": mouse.lLastY,
        "host_time": time.strftime("%H:%M:%S"),
    }
