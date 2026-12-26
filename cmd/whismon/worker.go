package main

// Device worker goroutine: owns the HID handle outside the UI thread.
// Direct port of whisprompt_gui.py DeviceWorker semantics.

import (
	"errors"
	"fmt"
	"time"

	protocol "github.com/KevinZonda/WhisPrompt/protocol"
	hid "github.com/sstallion/go-hid"
)

type workerEvent struct {
	kind      string // "status", "error", "log", "key", "telemetry", "raw", "keepalive"
	level     string // for "log": info/ok/warn/error/serial/telemetry
	text      string
	key       *protocol.KeyEvent
	telemetry *protocol.TelemetryEvent
	rawHex    string
	keepalive *protocol.KeepaliveReply
}

type workerCommand struct {
	name    string
	payload any
}

type deviceWorker struct {
	out        chan workerEvent
	commands   chan workerCommand
	done       chan struct{}
	dev        *hid.Device
	connected  bool
	sequence   int
	autoRenew  bool
	renewEvery time.Duration
	nextRenew  time.Time
	serialPort string
}

func newDeviceWorker() *deviceWorker {
	return &deviceWorker{
		out:        make(chan workerEvent, 256),
		commands:   make(chan workerCommand, 64),
		done:       make(chan struct{}),
		sequence:   30000,
		autoRenew:  true,
		renewEvery: 20 * time.Second,
		serialPort: "COM8",
	}
}

func (w *deviceWorker) emit(ev workerEvent) {
	select {
	case w.out <- ev:
	default:
		// never block the device loop on a full UI queue
	}
}

func (w *deviceWorker) command(name string, payload any) {
	select {
	case w.commands <- workerCommand{name, payload}:
	default:
	}
}

func (w *deviceWorker) closeDevice() {
	if w.dev != nil {
		_ = w.dev.Close()
	}
	w.dev = nil
	w.connected = false
}

func (w *deviceWorker) openDevice() bool {
	if w.dev != nil {
		return true
	}
	dev, err := protocol.OpenVendorHID()
	if err != nil {
		w.emit(workerEvent{kind: "error", text: fmt.Sprintf("HID open failed: %v", err)})
		return false
	}
	w.dev = dev
	w.connected = true
	w.nextRenew = time.Now().Add(w.renewEvery)
	w.emit(workerEvent{kind: "status", text: "HID connected"})
	return true
}

func (w *deviceWorker) initialize(useSerialKeepalive bool) {
	if !w.openDevice() {
		return
	}
	if useSerialKeepalive {
		w.emit(workerEvent{kind: "log", level: "info", text: fmt.Sprintf("serial %s: KEEPALIVE ON", w.serialPort)})
		resp, err := protocol.SerialExchange(w.serialPort, "KEEPALIVE ON", 115200, 800*time.Millisecond)
		if err != nil {
			w.emit(workerEvent{kind: "error", text: fmt.Sprintf("serial keepalive failed: %v", err)})
		} else {
			for _, line := range splitLines(resp) {
				w.emit(workerEvent{kind: "log", level: "serial", text: line})
			}
		}
	}
	w.emit(workerEvent{kind: "log", level: "info", text: fmt.Sprintf("writing initialization sequence (%d commands)", len(protocol.InitWriteSequence))})
	seq, err := protocol.InitializeDevice(w.dev, w.sequence, nil, nil)
	if err != nil {
		w.emit(workerEvent{kind: "error", text: fmt.Sprintf("initialization failed: %v", err)})
		return
	}
	w.sequence = seq
	// Match the independently validated path: initialize and listen on separate handles.
	w.closeDevice()
	if w.openDevice() {
		w.nextRenew = time.Now().Add(w.renewEvery)
		w.emit(workerEvent{kind: "log", level: "ok", text: fmt.Sprintf("initialization writes completed; next sequence=%d", w.sequence)})
	}
}

func (w *deviceWorker) serialCommand(cmd string) {
	w.emit(workerEvent{kind: "log", level: "info", text: fmt.Sprintf("serial %s: %s", w.serialPort, cmd)})
	resp, err := protocol.SerialExchange(w.serialPort, cmd, 115200, 600*time.Millisecond)
	if err != nil {
		w.emit(workerEvent{kind: "error", text: fmt.Sprintf("serial command failed: %v", err)})
		return
	}
	lines := splitLines(resp)
	if len(lines) == 0 {
		w.emit(workerEvent{kind: "log", level: "warn", text: "serial command returned no data"})
		return
	}
	for _, line := range lines {
		w.emit(workerEvent{kind: "log", level: "serial", text: line})
	}
}

func (w *deviceWorker) renewNow() {
	if w.dev == nil {
		return
	}
	seq, reply, err := protocol.RenewKeepalive(w.dev, w.sequence)
	if err != nil {
		w.emit(workerEvent{kind: "error", text: fmt.Sprintf("HID keepalive renewal failed: %v", err)})
		return
	}
	w.sequence = seq
	r := reply
	w.emit(workerEvent{kind: "keepalive", keepalive: &r})
}

func (w *deviceWorker) handleCommand(c workerCommand) {
	switch c.name {
	case "connect":
		w.openDevice()
	case "disconnect":
		w.closeDevice()
		w.emit(workerEvent{kind: "status", text: "HID disconnected"})
	case "initialize":
		useSerial, _ := c.payload.(bool)
		w.initialize(useSerial)
	case "serial":
		if s, ok := c.payload.(string); ok {
			w.serialCommand(s)
		}
	case "renew":
		w.renewNow()
	case "auto_renew":
		if b, ok := c.payload.(bool); ok {
			w.autoRenew = b
			w.nextRenew = time.Now().Add(w.renewEvery)
		}
	case "serial_port":
		if s, ok := c.payload.(string); ok && s != "" {
			w.serialPort = s
		}
	}
}

func (w *deviceWorker) run() {
	defer close(w.done)
	defer w.closeDevice()
	buf := make([]byte, 64)
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for {
		// drain pending commands
	drain:
		for {
			select {
			case c := <-w.commands:
				if c.name == "stop" {
					return
				}
				w.handleCommand(c)
			default:
				break drain
			}
		}

		if w.dev != nil {
			n, err := w.dev.Read(buf)
			if errors.Is(err, hid.ErrTimeout) {
				err = nil // nonblocking read with no data is normal
			}
			if err != nil {
				w.emit(workerEvent{kind: "error", text: fmt.Sprintf("HID read failed: %v", err)})
				w.closeDevice()
			} else if n > 0 {
				parsed := protocol.ParseReport(buf[:n])
				switch row := parsed.(type) {
				case *protocol.KeyEvent:
					w.emit(workerEvent{kind: "key", key: row})
				case *protocol.TelemetryEvent:
					w.emit(workerEvent{kind: "telemetry", telemetry: row})
				case *protocol.Report2Status:
					w.emit(workerEvent{kind: "raw", rawHex: row.RawHex})
				}
			}
			if w.autoRenew && !time.Now().Before(w.nextRenew) {
				w.renewNow()
				w.nextRenew = time.Now().Add(w.renewEvery)
			}
		}

		select {
		case c := <-w.commands:
			if c.name == "stop" {
				return
			}
			w.handleCommand(c)
		case <-tick.C:
		}
	}
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := range s {
		if s[i] == '\n' {
			line := trimSpace(s[start:i])
			if line != "" {
				out = append(out, line)
			}
			start = i + 1
		}
	}
	if line := trimSpace(s[start:]); line != "" {
		out = append(out, line)
	}
	return out
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
