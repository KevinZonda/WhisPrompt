package protocol

import (
	"encoding/hex"
	"fmt"
)

type FeatureReply struct {
	Length          int    `json:"length"`
	Status          int    `json:"status"`
	PayloadHex      string `json:"payload_hex"`
	RawHex          string `json:"raw_hex"`
	Payload         []byte `json:"-"`
	ValidationError string `json:"validation_error,omitempty"`
}

// ValidateFeatureReply applies the reply validator constraints pinned in the
// official client. Buffers longer than 19 bytes are host buffers; only the
// first 19 bytes are protocol framing.
func ValidateFeatureReply(reply []byte) error {
	if len(reply) < 19 {
		return fmt.Errorf("reply_length: got %d want at least 19", len(reply))
	}
	frame := reply[:19]
	status := frame[7]
	if status > 8 {
		return fmt.Errorf("reply_status: %d", status)
	}
	length := int(frame[8])
	if length > 9 {
		return fmt.Errorf("reply_length: payload length %d", length)
	}
	if frame[9] > 2 {
		return fmt.Errorf("reply_source: %d", frame[9])
	}
	end := 9 + length
	for index := end; index < 19; index++ {
		if frame[index] != 0 {
			return fmt.Errorf("reply_padding: byte %d is 0x%02x", index, frame[index])
		}
	}
	return nil
}

func ParseReply(reply []byte) FeatureReply {
	length := 0
	if len(reply) > 8 {
		length = int(reply[8])
	}
	status := -1
	if len(reply) > 7 {
		status = int(reply[7])
	}
	payload := []byte(nil)
	if len(reply) > 9 {
		end := min(len(reply), 9+length)
		if end > 9 {
			payload = append([]byte(nil), reply[9:end]...)
		}
	}
	rawEnd := min(len(reply), 19)
	validationError := ""
	if err := ValidateFeatureReply(reply); err != nil {
		validationError = err.Error()
	}
	return FeatureReply{
		Length:          length,
		Status:          status,
		PayloadHex:      hex.EncodeToString(payload),
		RawHex:          hex.EncodeToString(reply[:rawEnd]),
		Payload:         payload,
		ValidationError: validationError,
	}
}
