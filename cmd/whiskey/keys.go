package main

// Key name -> Windows virtual-key code table.

import "strings"

const (
	vkBackspace = 0x08
	vkTab       = 0x09
	vkEnter     = 0x0D
	vkShift     = 0x10
	vkCtrl      = 0x11
	vkAlt       = 0x12
	vkPause     = 0x13
	vkCapsLock  = 0x14
	vkEsc       = 0x1B
	vkSpace     = 0x20
	vkPgUp      = 0x21
	vkPgDn      = 0x22
	vkEnd       = 0x23
	vkHome      = 0x24
	vkLeft      = 0x25
	vkUp        = 0x26
	vkRight     = 0x27
	vkDown      = 0x28
	vkPrintScr  = 0x2C
	vkInsert    = 0x2D
	vkDelete    = 0x2E
	vkLWin      = 0x5B
	vkApps      = 0x5D

	vkVolumeMute = 0xAD
	vkVolumeDown = 0xAE
	vkVolumeUp   = 0xAF
	vkMediaNext  = 0xB0
	vkMediaPrev  = 0xB1
	vkMediaStop  = 0xB2
	vkMediaPlay  = 0xB3
)

var mediaKeys = map[string]uint16{
	"play_pause":  vkMediaPlay,
	"stop":        vkMediaStop,
	"next":        vkMediaNext,
	"prev":        vkMediaPrev,
	"volume_up":   vkVolumeUp,
	"volume_down": vkVolumeDown,
	"mute":        vkVolumeMute,
}

var namedKeys = map[string]uint16{
	"ctrl": vkCtrl, "control": vkCtrl,
	"shift": vkShift,
	"alt":   vkAlt,
	"win": vkLWin, "super": vkLWin,
	"enter": vkEnter, "return": vkEnter,
	"space": vkSpace,
	"tab":   vkTab,
	"esc": vkEsc, "escape": vkEsc,
	"backspace": vkBackspace,
	"delete": vkDelete, "del": vkDelete,
	"insert": vkInsert, "ins": vkInsert,
	"home": vkHome, "end": vkEnd,
	"pgup": vkPgUp, "pageup": vkPgUp,
	"pgdn": vkPgDn, "pagedown": vkPgDn,
	"left": vkLeft, "right": vkRight, "up": vkUp, "down": vkDown,
	"printscreen": vkPrintScr,
	"capslock": vkCapsLock,
	"pause": vkPause,
	"apps": vkApps, "menu": vkApps,
}

func lookupKey(name string) (uint16, bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if vk, ok := namedKeys[lower]; ok {
		return vk, true
	}
	// single character: letters and digits map to ASCII-ish VK codes
	if len([]rune(lower)) == 1 {
		c := lower[0]
		if c >= 'a' && c <= 'z' {
			return uint16(c - 'a' + 'A'), true
		}
		if c >= '0' && c <= '9' {
			return uint16(c), true
		}
	}
	// f1..f24
	if len(lower) >= 2 && lower[0] == 'f' {
		n := 0
		for _, ch := range lower[1:] {
			if ch < '0' || ch > '9' {
				return 0, false
			}
			n = n*10 + int(ch-'0')
		}
		if n >= 1 && n <= 24 {
			return uint16(0x70 + n - 1), true
		}
	}
	return 0, false
}
