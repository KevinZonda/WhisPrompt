package protocol

import (
	"encoding/hex"
	"fmt"
	"testing"
)

func mustHex(t *testing.T, text string) []byte {
	t.Helper()
	data, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMakeOutputReportMatchesCapturedWrite(t *testing.T) {
	payload := make([]byte, 12)
	got := MakeOutputReport(2, 1, 2, 0x236b, payload)
	want := "03020201026b23000000000000000000000000"
	if fmt.Sprintf("%x", got) != want {
		t.Fatalf("output report mismatch\n got %x\nwant %s", got, want)
	}
}

func TestParseBatteryTelemetryCapture(t *testing.T) {
	parsed, ok := ParseReport(mustHex(t, "03020805010000000900005f0060b909a76c9a")).(*TelemetryEvent)
	if !ok {
		t.Fatalf("unexpected type %T", parsed)
	}
	if parsed.EventName != "battery" || parsed.EventType != 0x08 {
		t.Fatalf("wrong event: %#v", parsed)
	}
	if parsed.WirelessSequence != 2802432352 {
		t.Fatalf("wireless sequence = %d", parsed.WirelessSequence)
	}
	if parsed.TailHex != "6c9a" {
		t.Fatalf("tail = %q", parsed.TailHex)
	}
	if parsed.Decoded["battery_percent"] != 95 || parsed.Decoded["battery_charging"] != false {
		t.Fatalf("decoded battery = %#v", parsed.Decoded)
	}
	if parsed.TailI16 != -26004 || !parsed.TailValid {
		t.Fatalf("tail decode = %d valid=%v", parsed.TailI16, parsed.TailValid)
	}
}

func TestParseLinkTelemetryCapture(t *testing.T) {
	parsed, ok := ParseReport(mustHex(t, "030209050100000009000002f260b909a7aa9c")).(*TelemetryEvent)
	if !ok {
		t.Fatalf("unexpected type %T", parsed)
	}
	if parsed.EventName != "link" {
		t.Fatalf("wrong event: %#v", parsed)
	}
	if parsed.Decoded["link_active_raw"] != 0 || parsed.Decoded["link_quality"] != 2 {
		t.Fatalf("decoded link = %#v", parsed.Decoded)
	}
	if parsed.Decoded["link_byte12_raw"] != 242 {
		t.Fatalf("decoded byte12 = %#v", parsed.Decoded)
	}
}

func TestParseKeyEventCapture(t *testing.T) {
	parsed, ok := ParseReport(mustHex(t, "040202059a000000d330fd0400000000000000")).(*KeyEvent)
	if !ok {
		t.Fatalf("unexpected type %T", parsed)
	}
	if parsed.Source != 2 || parsed.Kind != 5 || parsed.KindName != "press_down" {
		t.Fatalf("wrong key event: %#v", parsed)
	}
	if parsed.EventSequence != 154 || parsed.DeviceMS != 83701971 {
		t.Fatalf("wrong sequence/time: %#v", parsed)
	}
	if parsed.WirelessSequence != 0 || parsed.Tail != 0 {
		t.Fatalf("wrong wireless/tail: %#v", parsed)
	}
}

func TestParseShortKeyEvent(t *testing.T) {
	parsed, ok := ParseReport(mustHex(t, "040202019a000000d330fd0400")).(*KeyEvent)
	if !ok {
		t.Fatalf("unexpected type %T", parsed)
	}
	if parsed.KindName != "single_click" || parsed.WirelessSequence != 0 || parsed.Tail != 0 {
		t.Fatalf("wrong short key event: %#v", parsed)
	}
	if len(parsed.RawHex) != 26 {
		t.Fatalf("short raw hex length = %d", len(parsed.RawHex))
	}
}

func TestParseMouseReport(t *testing.T) {
	parsed, ok := ParseReport(mustHex(t, "0200000000000000")).(*MouseReport)
	if !ok {
		t.Fatalf("unexpected type %T", parsed)
	}
	if !parsed.Neutral || parsed.ButtonsRaw != 0 || parsed.X != 0 || parsed.Y != 0 || parsed.Wheel != 0 || parsed.Pan != 0 {
		t.Fatalf("wrong neutral mouse report: %#v", parsed)
	}

	moving := ParseReport(mustHex(t, "0200f7ff03000000")).(*MouseReport)
	if moving.X != -9 || moving.Y != 3 || moving.Neutral {
		t.Fatalf("wrong moving mouse report: %#v", moving)
	}

	wheel := ParseReport(mustHex(t, "020000000000fb00")).(*MouseReport)
	if wheel.Wheel != -5 || wheel.Neutral {
		t.Fatalf("wrong wheel mouse report: %#v", wheel)
	}
}

func TestParseFeatureAndKeepaliveReply(t *testing.T) {
	request := MakeOutputReport(1, 2, 2, 30000, mustHex(t, "000100010000000000000000"))
	reply := make([]byte, 19)
	copy(reply[:7], request[:7])
	reply[7] = 0 // success
	reply[8] = 5
	copy(reply[9:14], []byte{0x00, 0x01, 0x8f, 0x5f, 0x01})

	parsed := ParseReply(reply)
	if parsed.Status != 0 || parsed.Length != 5 || parsed.PayloadHex != "00018f5f01" {
		t.Fatalf("wrong feature reply: %#v", parsed)
	}
	keepalive := DecodeKeepaliveReply(reply)
	if keepalive.Active != 1 || keepalive.RemainingMS != 89999 {
		t.Fatalf("wrong keepalive decode: %#v", keepalive)
	}
}

func TestParseLinkSubtype2(t *testing.T) {
	frame := []byte{
		0x03, 0x02, 0x09, 0x05, 0x02, 0xa3, 0x9c, 0x00,
		0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00,
	}
	parsed, ok := ParseReport(frame).(*TelemetryEvent)
	if !ok {
		t.Fatalf("unexpected type %T", parsed)
	}
	if parsed.ValidationError != "" {
		t.Fatalf("unexpected validation error: %s", parsed.ValidationError)
	}
	if parsed.Decoded["link_subtype2_u16"] != 0x9ca3 || parsed.Decoded["link_subtype2_code"] != 1 {
		t.Fatalf("decoded subtype2 = %#v", parsed.Decoded)
	}
}

func TestValidationErrors(t *testing.T) {
	linkQualityInvalid := mustHex(t, "030209050100000009000005f260b909a7aa9c")
	if parsed := ParseReport(linkQualityInvalid).(*TelemetryEvent); parsed.ValidationError == "" {
		t.Fatal("link quality 5 should fail validation")
	}

	shortButInvalidKey := mustHex(t, "040202019a000000d330fd04000000")
	if parsed := ParseReport(shortButInvalidKey).(*KeyEvent); parsed.ValidationError == "" {
		t.Fatal("14-byte key report should fail validation")
	}

	kind1SyntheticFlag := mustHex(t, "040202019a000000d330fd0401")
	if parsed := ParseReport(kind1SyntheticFlag).(*KeyEvent); parsed.ValidationError == "" {
		t.Fatal("kind1 with flags=1 should fail validation")
	}
	kind4SyntheticFlag := mustHex(t, "040202049a000000d330fd0401")
	if parsed := ParseReport(kind4SyntheticFlag).(*KeyEvent); parsed.ValidationError != "" {
		t.Fatalf("kind4 with flags=1 should be valid: %s", parsed.ValidationError)
	}

	mouseButtonDown := mustHex(t, "0201000000000000")
	parsedMouse := ParseReport(mouseButtonDown).(*MouseReport)
	if !parsedMouse.PrimaryButton || parsedMouse.Neutral {
		t.Fatalf("mouse button down should be non-neutral: %#v", parsedMouse)
	}
}

func TestMalformedReplyValidation(t *testing.T) {
	short := ParseReply([]byte{0x03, 0x02})
	if short.ValidationError == "" || len(short.Payload) != 0 {
		t.Fatalf("short reply parse = %#v", short)
	}

	request := MakeOutputReport(1, 2, 2, 30000, mustHex(t, "000100010000000000000000"))
	reply := make([]byte, 19)
	copy(reply[:7], request[:7])
	reply[8] = 5
	copy(reply[9:14], []byte{0x00, 0x01, 0x8f, 0x5f, 0x01})
	reply[18] = 1
	if err := ValidateFeatureReply(reply); err == nil {
		t.Fatal("non-zero reply padding should fail validation")
	}
}

func TestInitializationSequenceShape(t *testing.T) {
	if len(InitWriteSequence) != 22 {
		t.Fatalf("init commands = %d", len(InitWriteSequence))
	}
	if len(InitWriteDelays) != len(InitWriteSequence) {
		t.Fatalf("delay count = %d", len(InitWriteDelays))
	}
}
