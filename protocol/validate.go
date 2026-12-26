package protocol

import "fmt"

// ValidateReport applies the input-frame constraints pinned by the official
// client's validator. ParseReport is intentionally lenient and reports this
// error in ValidationError instead of discarding diagnostic data.
func ValidateReport(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("empty_report")
	}
	switch data[0] {
	case 0x02:
		if len(data) != 8 {
			return fmt.Errorf("report2_length: got %d want 8", len(data))
		}
		return nil
	case 0x03:
		return validateTelemetryReport(data)
	case 0x04:
		return validateKeyReport(data)
	default:
		return fmt.Errorf("unknown_report_id: 0x%02x", data[0])
	}
}

func validateKeyReport(b []byte) error {
	if len(b) != 13 && len(b) != 19 {
		return fmt.Errorf("key_event_length: got %d want 13 or 19", len(b))
	}
	if b[1] != ProtocolVersion || b[2] > 3 {
		return fmt.Errorf("key_event_header")
	}
	kind := b[3]
	if kind < 1 || kind > 5 {
		return fmt.Errorf("key_event_kind: %d", kind)
	}
	flags := b[12]
	if flags > 1 {
		return fmt.Errorf("key_event_flags: %d", flags)
	}
	if kind != 4 && flags != 0 {
		return fmt.Errorf("key_event_flags: kind %d requires zero flags", kind)
	}
	return nil
}

func validateTelemetryReport(b []byte) error {
	if len(b) != 19 {
		return fmt.Errorf("notify_header: got length %d want 19", len(b))
	}
	if b[1] != ProtocolVersion || b[3] != 5 {
		return fmt.Errorf("notify_header")
	}
	if b[7] != 0 || b[9] != 0 {
		return fmt.Errorf("notify_fields")
	}

	eventType := b[2]
	subtype := b[4]
	format := b[8]
	headerValueNonzero := b[5] != 0 || b[6] != 0

	switch eventType {
	case 0x08: // battery
		if subtype != 1 || format != 9 || headerValueNonzero ||
			b[10] > 3 || b[11] > 100 || b[12] > 1 {
			return fmt.Errorf("battery notify_fields")
		}
	case 0x09: // link
		switch subtype {
		case 1:
			if format != 9 || headerValueNonzero || b[10] > 1 || b[11] > 4 {
				return fmt.Errorf("link_state notify_fields")
			}
		case 2:
			if format != 1 || !headerValueNonzero || (b[10] != 1 && b[10] != 2) || !allZero(b[11:19]) {
				return fmt.Errorf("link alternate notify_fields")
			}
		default:
			return fmt.Errorf("link subtype: %d", subtype)
		}
	case 0x01: // IMU/direction
		switch subtype {
		case 1:
			if format != 1 || headerValueNonzero || b[10] > 1 || !allZero(b[11:19]) {
				return fmt.Errorf("imu_direction notify_fields")
			}
		case 5:
			if format != 1 || headerValueNonzero || !allZero(b[11:19]) {
				return fmt.Errorf("imu subtype5 notify_fields")
			}
		case 6:
			if format != 9 || !headerValueNonzero || u32le(b, 13) == 0 || b[10] != 1 {
				return fmt.Errorf("imu subtype6 notify_fields")
			}
		default:
			return fmt.Errorf("imu subtype: %d", subtype)
		}
	default:
		return fmt.Errorf("notify_operation: type 0x%02x", eventType)
	}
	return nil
}

func allZero(data []byte) bool {
	for _, value := range data {
		if value != 0 {
			return false
		}
	}
	return true
}
