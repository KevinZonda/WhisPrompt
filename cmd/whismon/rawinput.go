package main

// Win32 Raw Input hook for DG-01 wheel rotation.
//
// Same proven mechanism as raw_input_win32.py: subclass the visible main
// window and register it with RIDEV_INPUTSINK so WM_INPUT arrives even when
// the app is not foreground. Positive wheel deltas are up; negative are down.

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmInput         = 0x00FF
	ridevInputsink  = 0x00000100
	ridInput        = 0x10000003
	rimTypemouse    = 0
	ridiDevicename  = 0x20000007
	riMouseWheel    = 0x0400
	riMouseHWheel   = 0x0800
	dg01VID         = 0x303A
	dg01PID         = 0x8001
	rawinputHdrSize = 24 // x64 RAWINPUTHEADER
)

var (
	// variable (not constant) so the negative index survives uintptr conversion
	gwlpWndproc            = int32(-4)
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procSetWindowLongPtr   = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc     = user32.NewProc("CallWindowProcW")
	procDefWindowProc      = user32.NewProc("DefWindowProcW")
	procRegisterRawInput   = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData    = user32.NewProc("GetRawInputData")
	procGetRawInputDevInfo = user32.NewProc("GetRawInputDeviceInfoW")
)

type rawMouseEvent struct {
	IsDG01      bool
	Wheel       bool
	Axis        string // "horizontal" / "vertical" / "none"
	Delta       int16  // signed wheel delta; positive = up
	ButtonFlags uint16
	RawButtons  uint32
	LastX       int32
	LastY       int32
	DeviceName  string
}

type rawInputHook struct {
	hwnd      uintptr
	oldProc   uintptr
	cb        uintptr
	onEvent   func(rawMouseEvent)
	onError   func(error)
	installed bool
}

// install subclasses hwnd and registers it for mouse raw input.
func (h *rawInputHook) install(hwnd uintptr, onEvent func(rawMouseEvent), onError func(error)) error {
	h.hwnd = hwnd
	h.onEvent = onEvent
	h.onError = onError

	h.cb = syscall.NewCallback(h.wndproc)
	old, _, err := procSetWindowLongPtr.Call(hwnd, uintptr(int64(gwlpWndproc)), h.cb)
	if old == 0 {
		return fmt.Errorf("SetWindowLongPtrW failed: %v", err)
	}
	h.oldProc = old

	// RAWINPUTDEVICE: usagePage, usage uint16; flags uint32; target hwnd
	type rawinputdevice struct {
		usUsagePage uint16
		usUsage     uint16
		dwFlags     uint32
		hwndTarget  uintptr
	}
	dev := rawinputdevice{
		usUsagePage: 0x01,
		usUsage:     0x02,
		dwFlags:     ridevInputsink,
		hwndTarget:  hwnd,
	}
	r1, _, err := procRegisterRawInput.Call(
		uintptr(unsafe.Pointer(&dev)), 1, unsafe.Sizeof(dev))
	if r1 == 0 {
		procSetWindowLongPtr.Call(hwnd, uintptr(int64(gwlpWndproc)), h.oldProc)
		h.oldProc = 0
		return fmt.Errorf("RegisterRawInputDevices failed: %v", err)
	}
	h.installed = true
	return nil
}

func (h *rawInputHook) remove() {
	if h.installed && h.oldProc != 0 {
		procSetWindowLongPtr.Call(h.hwnd, uintptr(int64(gwlpWndproc)), h.oldProc)
		h.oldProc = 0
		h.installed = false
	}
}

func (h *rawInputHook) wndproc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	if msg == wmInput {
		if ev, err := parseRawMouse(lparam); err != nil {
			if h.onError != nil {
				h.onError(err)
			}
		} else if ev != nil && h.onEvent != nil {
			h.onEvent(*ev)
		}
	}
	if h.oldProc != 0 {
		ret, _, _ := procCallWindowProc.Call(h.oldProc, hwnd, uintptr(msg), wparam, lparam)
		return ret
	}
	ret, _, _ := procDefWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
	return ret
}

func rawDeviceName(hDevice uintptr) string {
	var size uint32
	r1, _, _ := procGetRawInputDevInfo.Call(hDevice, ridiDevicename, 0, uintptr(unsafe.Pointer(&size)), 0)
	if r1 == 0xFFFFFFFF || size == 0 {
		return ""
	}
	buf := make([]uint16, size)
	r1, _, _ = procGetRawInputDevInfo.Call(hDevice, ridiDevicename,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
	if r1 == 0xFFFFFFFF {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// parseRawMouse parses one WM_INPUT LPARAM as a mouse event.
// x64 layout: RAWINPUTHEADER 24 bytes; RAWMOUSE follows with usButtonFlags at
// rawmouse+4, usButtonData at +6 (union with ulButtons), ulRawButtons at +8,
// lLastX at +12, lLastY at +16.
func parseRawMouse(lparam uintptr) (*rawMouseEvent, error) {
	var size uint32
	r1, _, _ := procGetRawInputData.Call(lparam, ridInput, 0, uintptr(unsafe.Pointer(&size)), rawinputHdrSize)
	if r1 == 0xFFFFFFFF || size == 0 {
		return nil, nil
	}
	if size > 4096 {
		return nil, fmt.Errorf("raw input size %d implausible", size)
	}
	buf := make([]byte, size)
	r1, _, _ = procGetRawInputData.Call(lparam, ridInput,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), rawinputHdrSize)
	if r1 == 0xFFFFFFFF {
		return nil, fmt.Errorf("GetRawInputData failed")
	}
	if len(buf) < rawinputHdrSize+20 {
		return nil, nil
	}
	dwType := *(*uint32)(unsafe.Pointer(&buf[0]))
	if dwType != rimTypemouse {
		return nil, nil
	}
	hDevice := *(*uintptr)(unsafe.Pointer(&buf[8]))

	mouse := buf[rawinputHdrSize:]
	buttonFlags := *(*uint16)(unsafe.Pointer(&mouse[4]))
	buttonData := *(*uint16)(unsafe.Pointer(&mouse[6]))
	rawButtons := *(*uint32)(unsafe.Pointer(&mouse[8]))
	lastX := *(*int32)(unsafe.Pointer(&mouse[12]))
	lastY := *(*int32)(unsafe.Pointer(&mouse[16]))

	horizontal := buttonFlags&riMouseHWheel != 0
	vertical := buttonFlags&riMouseWheel != 0
	wheel := horizontal || vertical
	if !wheel && buttonFlags == 0 && rawButtons == 0 && lastX == 0 && lastY == 0 {
		return nil, nil
	}

	name := rawDeviceName(hDevice)
	dg01 := containsFold(name, fmt.Sprintf("VID_%04X&PID_%04X", dg01VID, dg01PID))

	ev := &rawMouseEvent{
		IsDG01:      dg01,
		Wheel:       wheel,
		Axis:        "none",
		ButtonFlags: buttonFlags,
		RawButtons:  rawButtons,
		LastX:       lastX,
		LastY:       lastY,
		DeviceName:  name,
	}
	if wheel {
		ev.Delta = int16(buttonData)
		if horizontal {
			ev.Axis = "horizontal"
		} else {
			ev.Axis = "vertical"
		}
	}
	return ev, nil
}

func containsFold(s, sub string) bool {
	ls, lsub := len(s), len(sub)
	if lsub > ls {
		return false
	}
	for i := 0; i+lsub <= ls; i++ {
		match := true
		for j := range sub {
			a, b := s[i+j], sub[j]
			if a >= 'a' && a <= 'z' {
				a -= 32
			}
			if b >= 'a' && b <= 'z' {
				b -= 32
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
