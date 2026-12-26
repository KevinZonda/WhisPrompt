package main

// Windows action executor: SendInput key injection, unicode typing, launching.
//
// INPUT struct x64 layout: type@0 (4+4 pad), wVk@8, wScan@10, dwFlags@12,
// time@16, dwExtraInfo@24; sizeof(INPUT)=40.

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	inputKeyboard    = 1
	keyeventfKeyup   = 0x0002
	keyeventfUnicode = 0x0004
	inputSize        = 40
)

var procSendInput = windows.NewLazySystemDLL("user32.dll").NewProc("SendInput")

type winExecutor struct {
	held []uint16 // keys currently held by hold actions, in press order
	logf func(string, ...any)
}

func newWinExecutor(logf func(string, ...any)) *winExecutor {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &winExecutor{logf: logf}
}

func keyInput(vk uint16, up bool) [inputSize]byte {
	var b [inputSize]byte
	*(*uint32)(unsafe.Pointer(&b[0])) = inputKeyboard
	*(*uint16)(unsafe.Pointer(&b[8])) = vk
	if up {
		*(*uint32)(unsafe.Pointer(&b[12])) = keyeventfKeyup
	}
	return b
}

func unicodeInput(r rune, up bool) [inputSize]byte {
	var b [inputSize]byte
	*(*uint32)(unsafe.Pointer(&b[0])) = inputKeyboard
	*(*uint16)(unsafe.Pointer(&b[10])) = uint16(r) // wScan
	flags := uint32(keyeventfUnicode)
	if up {
		flags |= keyeventfKeyup
	}
	*(*uint32)(unsafe.Pointer(&b[12])) = flags
	return b
}

func sendInputs(inputs [][inputSize]byte) error {
	if len(inputs) == 0 {
		return nil
	}
	buf := make([]byte, 0, len(inputs)*inputSize)
	for _, in := range inputs {
		buf = append(buf, in[:]...)
	}
	sent, _, err := procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&buf[0])),
		inputSize,
	)
	if sent != uintptr(len(inputs)) {
		return fmt.Errorf("SendInput delivered %d/%d: %v", sent, len(inputs), err)
	}
	return nil
}

func chordInputs(keys []string, up bool) ([][inputSize]byte, error) {
	var out [][inputSize]byte
	for _, k := range keys {
		vk, ok := lookupKey(k)
		if !ok {
			return nil, fmt.Errorf("unknown key %q", k)
		}
		out = append(out, keyInput(vk, up))
	}
	return out, nil
}

func (x *winExecutor) fire(a *Action) error {
	switch a.Type {
	case ActionKeystroke:
		down, err := chordInputs(a.Keys, false)
		if err != nil {
			return err
		}
		up, _ := chordInputs(a.Keys, true)
		// release in reverse order
		for i, j := 0, len(up)-1; i < j; i, j = i+1, j-1 {
			up[i], up[j] = up[j], up[i]
		}
		return sendInputs(append(down, up...))

	case ActionMedia:
		vk := mediaKeys[a.Action]
		return sendInputs([][inputSize]byte{keyInput(vk, false), keyInput(vk, true)})

	case ActionText:
		var inputs [][inputSize]byte
		for _, r := range a.Text {
			inputs = append(inputs, unicodeInput(r, false), unicodeInput(r, true))
		}
		return sendInputs(inputs)

	case ActionLaunch:
		cmd := exec.Command("cmd", "/c", "start", "", a.Cmd)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Start()

	case ActionHoldKey:
		return fmt.Errorf("hold_key is not a one-shot action")
	}
	return fmt.Errorf("unknown action type %q", a.Type)
}

func (x *winExecutor) holdDown(a *Action) error {
	down, err := chordInputs(a.Keys, false)
	if err != nil {
		return err
	}
	for _, k := range a.Keys {
		vk, _ := lookupKey(k)
		x.held = append(x.held, vk)
	}
	return sendInputs(down)
}

func (x *winExecutor) holdUp(a *Action) error {
	up, err := chordInputs(a.Keys, true)
	if err != nil {
		return err
	}
	for i, j := 0, len(up)-1; i < j; i, j = i+1, j-1 {
		up[i], up[j] = up[j], up[i]
	}
	x.held = x.held[:0]
	return sendInputs(up)
}

func (x *winExecutor) releaseAll() {
	if len(x.held) == 0 {
		return
	}
	var inputs [][inputSize]byte
	for i := len(x.held) - 1; i >= 0; i-- {
		inputs = append(inputs, keyInput(x.held[i], true))
	}
	if err := sendInputs(inputs); err != nil {
		x.logf("releaseAll failed: %v", err)
	}
	x.held = x.held[:0]
}
