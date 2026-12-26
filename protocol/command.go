package protocol

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
)

const (
	ReportIDVendor      = 0x03
	ProtocolVersion     = 0x02
	VendorOutputLength  = 19
	VendorPayloadLength = 12
)

// MakeOutputReport builds the 19-byte vendor HID output report observed from
// the official client:
//
//	report-id, protocol-version, op, resource, selector, seq16le, payload[12]
func MakeOutputReport(op, resource, selector int, sequence int, payload []byte) []byte {
	report := make([]byte, VendorOutputLength)
	report[0] = ReportIDVendor
	report[1] = ProtocolVersion
	report[2] = byte(op)
	report[3] = byte(resource)
	report[4] = byte(selector)
	binary.LittleEndian.PutUint16(report[5:7], uint16(sequence))
	copy(report[7:], payload)
	return report
}

type InitWrite struct {
	Op         int
	Resource   int
	Selector   int
	PayloadHex string
}

// StartupWriteSequence is the exact 22-write initialization order captured
// from the official client. The op4/op5 selector-9 post-binding writes once
// suspected to be required were proven to be manual-probing artifacts.
var StartupWriteSequence = []InitWrite{
	{2, 1, 2, "000000000000000000000000"},
	{1, 2, 2, "000200010000000000000000"},
	{2, 1, 1, "000200020100000000000000"},
	{2, 1, 1, "000200020200000000000000"},
	{2, 1, 1, "000200020300000000000000"},
	{2, 1, 3, "000100020000000000000000"},
	{2, 1, 4, "000100020000000000000000"},
	{2, 1, 1, "000200030100000000000000"},
	{2, 1, 1, "000200030200000000000000"},
	{2, 1, 1, "000200030300000000000000"},
	{2, 1, 3, "000100030000000000000000"},
	{2, 1, 4, "000100030000000000000000"},
	{2, 1, 1, "000200010100000000000000"},
	{2, 1, 1, "000200010200000000000000"},
	{2, 1, 1, "000200010300000000000000"},
	{2, 1, 3, "000100010000000000000000"},
	{2, 1, 4, "000100010000000000000000"},
	{2, 1, 1, "000200000100000000000000"},
	{2, 1, 1, "000200000200000000000000"},
	{2, 1, 1, "000200000300000000000000"},
	{2, 1, 3, "000100000000000000000000"},
	{2, 1, 4, "000100000000000000000000"},
}

var InitWriteSequence = StartupWriteSequence

// InitWriteDelays are the delays after each corresponding write, copied from
// the successful capture. Several commands are asynchronous; the long pauses
// are intentional.
var InitWriteDelays = []float64{
	0.060, 0.113, 0.262, 0.016, 0.012, 0.018, 0.046,
	0.016, 0.015, 0.015, 0.015, 0.046, 0.015, 0.016,
	0.015, 0.016, 0.045, 0.015, 0.016, 0.016, 0.015,
	0.036,
}

func init() {
	if len(InitWriteSequence) != len(InitWriteDelays) {
		panic(fmt.Sprintf("init sequence/delay length mismatch: %d != %d", len(InitWriteSequence), len(InitWriteDelays)))
	}
}

func DecodeHex(hexText string) ([]byte, error) {
	if hexText == "" {
		return nil, nil
	}
	return hex.DecodeString(hexText)
}
