// Package protocol implements the WhisPrompt DG-01 host wire protocol.
package protocol

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
)

const (
	VID             = 0x303A
	PID             = 0x8001
	VendorUsagePage = 0xFF00
	VendorUsage     = 1
)

var SourceNames = map[uint8]string{
	0: "btn_a/internal0 (physical C, F19) [inferred]",
	1: "btn_b/internal1 (physical B, F18) [inferred]",
	2: "btn_c/internal2 (physical A, F17) [inferred]",
	3: "wheel/internal3 (F20) [inferred]",
}

var KindNames = map[uint8]string{
	1: "single_click",
	2: "double_click",
	3: "long_press_threshold",
	4: "long_release",
	5: "press_down",
}

var TelemetryNames = map[uint8]string{
	0x01: "imu_direction",
	0x08: "battery",
	0x09: "link",
}

type TelemetryEvent struct {
	Type             string         `json:"type"`
	ReportID         uint8          `json:"report_id"`
	ProtocolVersion  uint8          `json:"protocol_version"`
	EventType        uint8          `json:"event_type"`
	EventName        string         `json:"event_name"`
	DeclaredLength   uint8          `json:"declared_length"`
	Subtype          uint8          `json:"subtype"`
	HeaderU32        uint32         `json:"header_u32"`
	Format           uint8          `json:"format"`
	PayloadHex       string         `json:"payload_hex"`
	WirelessSequence uint32         `json:"wireless_sequence"`
	TailHex          string         `json:"tail_hex"`
	TailI16          int16          `json:"tail_i16"`
	TailValid        bool           `json:"tail_valid"`
	Decoded          map[string]any `json:"decoded"`
	RawHex           string         `json:"raw_hex"`
	ValidationError  string         `json:"validation_error,omitempty"`
}

type KeyEvent struct {
	Type             string `json:"type"`
	ReportID         uint8  `json:"report_id"`
	ProtocolVersion  uint8  `json:"protocol_version"`
	Source           uint8  `json:"source"`
	SourceName       string `json:"source_name"`
	Kind             uint8  `json:"kind"`
	KindName         string `json:"kind_name"`
	EventSequence    uint32 `json:"event_sequence"`
	DeviceMS         uint32 `json:"device_ms"`
	Flags            uint8  `json:"flags"`
	WirelessSequence uint32 `json:"wireless_sequence"`
	Tail             uint16 `json:"tail"`
	RawHex           string `json:"raw_hex"`
	ValidationError  string `json:"validation_error,omitempty"`
}

// MouseReport is the 8-byte standard mouse/touchpad input report (report ID 2).
// X/Y are relative movement; wheel is ±5 per detent on the wire.
type MouseReport struct {
	Type            string `json:"type"`
	ReportID        uint8  `json:"report_id"`
	ButtonsRaw      uint8  `json:"buttons_raw"`
	PrimaryButton   bool   `json:"primary_button"`
	X               int16  `json:"x"`
	Y               int16  `json:"y"`
	Wheel           int8   `json:"wheel"`
	Pan             int8   `json:"pan"`
	Neutral         bool   `json:"neutral"`
	RawHex          string `json:"raw_hex"`
	ValidationError string `json:"validation_error,omitempty"`
}

type ShortReport struct {
	Type            string `json:"type"`
	RawHex          string `json:"raw_hex"`
	ValidationError string `json:"validation_error,omitempty"`
}

type UnknownReport struct {
	Type            string `json:"type"`
	ReportID        uint8  `json:"report_id"`
	RawHex          string `json:"raw_hex"`
	ValidationError string `json:"validation_error,omitempty"`
}

func u32le(data []byte, offset int) uint32 {
	return binary.LittleEndian.Uint32(data[offset : offset+4])
}

func byteInts(data []byte) []int {
	out := make([]int, len(data))
	for i, b := range data {
		out[i] = int(b)
	}
	return out
}

func signedI16LE(data []byte, offset int) int16 {
	return int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
}

// ParseReport decodes one HID input report. The returned concrete type is
// TelemetryEvent, KeyEvent, MouseReport, ShortReport, or UnknownReport.
// Malformed frames are still decoded leniently, with ValidationError set.
func ParseReport(data []byte) any {
	b := append([]byte(nil), data...)
	parsed := parseReportLenient(b)
	validationError := ""
	if err := ValidateReport(b); err != nil {
		validationError = err.Error()
	}
	switch row := parsed.(type) {
	case *TelemetryEvent:
		row.ValidationError = validationError
	case *KeyEvent:
		row.ValidationError = validationError
	case *MouseReport:
		row.ValidationError = validationError
	case *ShortReport:
		row.ValidationError = validationError
	case *UnknownReport:
		row.ValidationError = validationError
	}
	return parsed
}

func parseReportLenient(b []byte) any {
	if len(b) < 19 {
		if len(b) >= 8 && b[0] == 0x02 {
			return parseMouseReport(b)
		}
		if len(b) >= 13 && b[0] == 0x04 {
			return parseKeyEvent(b)
		}
		return &ShortReport{Type: "short_report", RawHex: hex.EncodeToString(b)}
	}

	switch b[0] {
	case 0x02:
		return parseMouseReport(b)
	case 0x03:
		return parseTelemetry(b)
	case 0x04:
		return parseKeyEvent(b)
	default:
		return &UnknownReport{Type: "unknown_report", ReportID: b[0], RawHex: hex.EncodeToString(b[:19])}
	}
}

func parseMouseReport(b []byte) *MouseReport {
	neutral := (b[1] & 0x1f) == 0
	for _, v := range b[2:8] {
		if v != 0 {
			neutral = false
			break
		}
	}
	return &MouseReport{
		Type:          "mouse",
		ReportID:      b[0],
		ButtonsRaw:    b[1],
		PrimaryButton: b[1]&1 != 0,
		X:             signedI16LE(b, 2),
		Y:             signedI16LE(b, 4),
		Wheel:         int8(b[6]),
		Pan:           int8(b[7]),
		Neutral:       neutral,
		RawHex:        hex.EncodeToString(b[:8]),
	}
}

func parseTelemetry(b []byte) *TelemetryEvent {
	eventType := b[2]
	subtype := b[4]
	payload := append([]byte(nil), b[8:13]...)
	decoded := map[string]any{
		"payload_bytes": byteInts(payload),
		"format_raw":    int(payload[0]),
	}
	name, ok := TelemetryNames[eventType]
	if !ok {
		name = fmt.Sprintf("unknown_0x%02x", eventType)
	}

	switch eventType {
	case 0x08:
		flags := int(payload[2])
		decoded["battery_flags_raw"] = flags
		decoded["battery_flag0"] = flags&1 != 0
		decoded["battery_flag1"] = flags&2 != 0
		decoded["battery_percent"] = int(payload[3])
		decoded["battery_charging"] = payload[4] == 1
		decoded["battery_charging_raw"] = int(payload[4])
	case 0x09:
		if subtype == 1 {
			decoded["link_active"] = payload[2] == 1
			decoded["link_active_raw"] = int(payload[2])
			decoded["link_quality"] = int(payload[3])
			decoded["link_byte12_raw"] = int(payload[4])
		} else if subtype == 2 {
			// Captures support the u16le interpretation of bytes5..6, but
			// there is no evidence for which byte10 code means true/false.
			decoded["link_subtype2_u16"] = int(b[5]) | int(b[6])<<8
			decoded["link_subtype2_code"] = int(payload[2])
		} else {
			decoded["link_active"] = payload[2] == 1
			decoded["link_active_raw"] = int(payload[2])
			decoded["link_quality"] = int(payload[3])
			decoded["link_byte12_raw"] = int(payload[4])
		}
	case 0x01:
		switch subtype {
		case 1:
			decoded["imu_direction_flag"] = payload[2] == 1
			decoded["imu_direction_raw"] = int(payload[2])
		case 5:
			decoded["imu_value"] = int(payload[2])
		case 6:
			decoded["imu_byte10"] = int(payload[2])
			decoded["imu_byte11_raw"] = int(payload[3])
			decoded["imu_byte12_raw"] = int(payload[4])
			decoded["imu_tail_scale100"] = int(binary.LittleEndian.Uint16(b[17:19])) * 100
		default:
			decoded["imu_direction_raw"] = int(payload[2])
		}
	}

	tailI16 := signedI16LE(b, 17)
	return &TelemetryEvent{
		Type:             "telemetry",
		ReportID:         b[0],
		ProtocolVersion:  b[1],
		EventType:        eventType,
		EventName:        name,
		DeclaredLength:   b[3],
		Subtype:          subtype,
		HeaderU32:        u32le(b, 4),
		Format:           payload[0],
		PayloadHex:       hex.EncodeToString(payload),
		WirelessSequence: u32le(b, 13),
		TailHex:          hex.EncodeToString(b[17:19]),
		TailI16:          tailI16,
		TailValid:        tailI16 != -1,
		Decoded:          decoded,
		RawHex:           hex.EncodeToString(b[:19]),
	}
}

func parseKeyEvent(b []byte) *KeyEvent {
	wireless := uint32(0)
	if len(b) >= 17 {
		wireless = u32le(b, 13)
	}
	tail := uint16(0)
	if len(b) >= 19 {
		tail = binary.LittleEndian.Uint16(b[17:19])
	}
	end := min(len(b), 19)
	source := b[2]
	sourceName, ok := SourceNames[source]
	if !ok {
		sourceName = fmt.Sprintf("unknown_%d", source)
	}
	kind := b[3]
	kindName, ok := KindNames[kind]
	if !ok {
		kindName = fmt.Sprintf("unknown_%d", kind)
	}
	return &KeyEvent{
		Type:             "key",
		ReportID:         b[0],
		ProtocolVersion:  b[1],
		Source:           source,
		SourceName:       sourceName,
		Kind:             kind,
		KindName:         kindName,
		EventSequence:    u32le(b, 4),
		DeviceMS:         u32le(b, 8),
		Flags:            b[12],
		WirelessSequence: wireless,
		Tail:             tail,
		RawHex:           hex.EncodeToString(b[:end]),
	}
}
