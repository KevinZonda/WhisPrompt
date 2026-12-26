package protocol

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	hid "github.com/sstallion/go-hid"
)

var (
	hidInitOnce sync.Once
	hidInitErr  error
)

func ensureHIDInit() error {
	hidInitOnce.Do(func() {
		hidInitErr = hid.Init()
	})
	return hidInitErr
}

func FindVendorInterface() (string, error) {
	if err := ensureHIDInit(); err != nil {
		return "", err
	}
	matches := make([]hid.DeviceInfo, 0, 1)
	err := hid.Enumerate(VID, PID, func(info *hid.DeviceInfo) error {
		if info.UsagePage == VendorUsagePage && info.Usage == VendorUsage {
			matches = append(matches, *info)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", errors.New("WhisPrompt DG-01 vendor HID interface not found")
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("ambiguous DG-01 vendor HID interfaces: %d matches", len(matches))
	}
	return matches[0].Path, nil
}

func OpenVendorHID() (*hid.Device, error) {
	path, err := FindVendorInterface()
	if err != nil {
		return nil, err
	}
	dev, err := hid.OpenPath(path)
	if err != nil {
		return nil, err
	}
	if err := dev.SetNonblock(true); err != nil {
		dev.Close()
		return nil, err
	}
	return dev, nil
}

// HIDRequest writes one command and fetches its report-3 feature reply.
// Observed reply framing:
//
//	byte 7: status/result class (zero is success in observed replies)
//	byte 8: reply payload length
//	byte 9...: reply payload
func HIDRequest(dev *hid.Device, op, resource, selector, sequence int, payload []byte, replyDelay time.Duration) ([]byte, error) {
	report := MakeOutputReport(op, resource, selector, sequence, payload)
	written, err := dev.Write(report)
	if err != nil {
		return nil, err
	}
	if written != len(report) {
		return nil, fmt.Errorf("short HID write: %d != %d", written, len(report))
	}

	wait := 500 * time.Millisecond
	if replyDelay > wait {
		wait = replyDelay
	}
	deadline := time.Now().Add(wait)
	time.Sleep(replyDelay)
	lastReply := []byte(nil)
	for time.Now().Before(deadline) {
		buf := make([]byte, 64)
		buf[0] = ReportIDVendor
		n, err := dev.GetFeatureReport(buf)
		if err == nil && n > 0 {
			reply := append([]byte(nil), buf[:n]...)
			lastReply = reply
			if len(reply) >= 10 && bytes.Equal(reply[:5], report[:5]) && bytes.Equal(reply[5:7], report[5:7]) {
				if err := ValidateFeatureReply(reply); err != nil {
					return nil, err
				}
				return reply, nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, fmt.Errorf("reply header mismatch: request=%x reply=%x", report, lastReply)
}

// InitializeDevice replays the validated initialization writes. These commands
// are asynchronous and some do not produce a prompt matching feature reply, so
// this mirrors the captured write timing instead of treating every write as a
// synchronous RPC.
func InitializeDevice(dev *hid.Device, baseSequence int, overrideDelay *time.Duration, progress func(index int, report []byte)) (int, error) {
	sequence := baseSequence
	for index, cmd := range InitWriteSequence {
		payload, err := hex.DecodeString(cmd.PayloadHex)
		if err != nil {
			return sequence, err
		}
		report := MakeOutputReport(cmd.Op, cmd.Resource, cmd.Selector, sequence, payload)
		written, err := dev.Write(report)
		if err != nil {
			return sequence, err
		}
		if written != len(report) {
			return sequence, fmt.Errorf("short HID write: %d != %d", written, len(report))
		}
		if progress != nil {
			progress(index, report)
		}
		waitSeconds := InitWriteDelays[index]
		if overrideDelay != nil {
			time.Sleep(*overrideDelay)
		} else if waitSeconds > 0 {
			time.Sleep(time.Duration(waitSeconds * float64(time.Second)))
		}
		sequence++
	}
	return sequence, nil
}

type KeepaliveReply struct {
	FeatureReply
	SourceOrPadding int `json:"source_or_padding"`
	Active          int `json:"active"`
	RemainingMS     int `json:"remaining_ms"`
}

func DecodeKeepaliveReply(reply []byte) KeepaliveReply {
	parsed := ParseReply(reply)
	out := KeepaliveReply{FeatureReply: parsed}
	if len(parsed.Payload) >= 5 {
		out.SourceOrPadding = int(parsed.Payload[0])
		out.Active = int(parsed.Payload[1])
		out.RemainingMS = int(parsed.Payload[2]) | int(parsed.Payload[3])<<8 | int(parsed.Payload[4])<<16
	}
	return out
}

func RenewKeepalive(dev *hid.Device, sequence int) (int, KeepaliveReply, error) {
	payload, _ := hex.DecodeString("000100010000000000000000")
	reply, err := HIDRequest(dev, 1, 2, 2, sequence, payload, 25*time.Millisecond)
	if err != nil {
		return sequence, KeepaliveReply{}, err
	}
	decoded := DecodeKeepaliveReply(reply)
	if decoded.Status != 0 {
		return sequence, decoded, fmt.Errorf("keepalive reply status %d", decoded.Status)
	}
	if decoded.Length != 5 {
		return sequence, decoded, fmt.Errorf("keepalive reply length %d, want 5", decoded.Length)
	}
	return sequence + 1, decoded, nil
}
