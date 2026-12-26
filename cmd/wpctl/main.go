package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	hid "github.com/sstallion/go-hid"

	"github.com/KevinZonda/WhisPrompt/protocol"
)

func emit(value any) {
	data, err := json.Marshal(value)
	if err != nil {
		fatal(err)
	}
	fmt.Println(string(data))
}

func emitStamped(event any, t time.Duration) {
	data, err := json.Marshal(event)
	if err != nil {
		fatal(err)
	}
	row := map[string]any{}
	if err := json.Unmarshal(data, &row); err != nil {
		fatal(err)
	}
	row["t"] = float64(t.Microseconds()) / 1e6
	emit(row)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "wpctl:", err)
	os.Exit(1)
}

func parseNumber(text string) (int, error) {
	value, err := strconv.ParseInt(text, 0, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q: %w", text, err)
	}
	return int(value), nil
}

func seconds(value float64) time.Duration {
	return time.Duration(value * float64(time.Second))
}

func readEvent(dev *hid.Device) (any, error) {
	buf := make([]byte, 64)
	n, err := dev.Read(buf)
	if errors.Is(err, hid.ErrTimeout) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	return protocol.ParseReport(buf[:n]), nil
}

func cmdListen(args []string) error {
	fs := flag.NewFlagSet("listen", flag.ContinueOnError)
	secs := fs.Float64("seconds", 10, "listen duration in seconds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dev, err := protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	defer dev.Close()
	start := time.Now()
	for time.Since(start) < seconds(*secs) {
		event, err := readEvent(dev)
		if err != nil {
			return err
		}
		if event != nil {
			emitStamped(event, time.Since(start))
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	secs := fs.Float64("seconds", 2, "sample duration in seconds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dev, err := protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	defer dev.Close()
	start := time.Now()
	telemetry := map[string]any{}
	keyEvents := 0
	report2 := 0
	for time.Since(start) < seconds(*secs) {
		event, err := readEvent(dev)
		if err != nil {
			return err
		}
		switch row := event.(type) {
		case *protocol.TelemetryEvent:
			telemetry[row.EventName] = map[string]any{
				"wireless_sequence": row.WirelessSequence,
				"payload_hex":       row.PayloadHex,
				"decoded":           row.Decoded,
			}
		case *protocol.KeyEvent:
			keyEvents++
		case *protocol.Report2Status:
			report2++
		}
		time.Sleep(time.Millisecond)
	}
	emit(map[string]any{
		"type":             "status",
		"seconds":          *secs,
		"telemetry":        telemetry,
		"key_events":       keyEvents,
		"report2_statuses": report2,
	})
	return nil
}

func cmdSerial(args []string) error {
	fs := flag.NewFlagSet("serial", flag.ContinueOnError)
	port := fs.String("port", "COM8", "serial port")
	baud := fs.Int("baud", 115200, "baud rate")
	wait := fs.Float64("wait", 0.5, "response collection seconds")
	// Go's flag package stops at the first positional argument. Accept both
	// `wpctl serial --port COM8 STATUS` and the Python-compatible spelling
	// `wpctl serial STATUS --port COM8`.
	var command string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("usage: wpctl serial [--port COM8] COMMAND")
		}
	} else {
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: wpctl serial [--port COM8] COMMAND")
		}
		command = fs.Arg(0)
	}
	response, err := protocol.SerialExchange(*port, command, *baud, seconds(*wait))
	if err != nil {
		return err
	}
	fmt.Print(response)
	return nil
}

func cmdWriteCommand(args []string) error {
	fs := flag.NewFlagSet("write-command", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 4 && fs.NArg() != 5 {
		return errors.New("usage: wpctl write-command OP RESOURCE SELECTOR SEQUENCE [PAYLOAD_HEX]")
	}
	values := make([]int, 4)
	for i := range values {
		value, err := parseNumber(fs.Arg(i))
		if err != nil {
			return err
		}
		values[i] = value
	}
	payload := []byte(nil)
	if fs.NArg() == 5 {
		var err error
		payload, err = protocol.DecodeHex(fs.Arg(4))
		if err != nil {
			return err
		}
	}
	report := protocol.MakeOutputReport(values[0], values[1], values[2], values[3], payload)
	dev, err := protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	defer dev.Close()
	written, err := dev.Write(report)
	if err != nil {
		return err
	}
	emit(map[string]any{"written": written, "hex": fmt.Sprintf("%x", report)})
	return nil
}

func cmdReplayInit(args []string) error {
	fs := flag.NewFlagSet("replay-init", flag.ContinueOnError)
	baseSequence := fs.Int("base-sequence", 1, "initial transaction sequence")
	delay := fs.Float64("delay", -1, "override every inter-write delay in seconds; negative uses captured timing")
	quiet := fs.Bool("quiet", false, "do not print each write")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dev, err := protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	defer dev.Close()
	var override *time.Duration
	if *delay >= 0 {
		value := seconds(*delay)
		override = &value
	}
	progress := func(index int, report []byte) {
		if !*quiet {
			emit(map[string]any{"type": "init_write", "index": index, "hex": fmt.Sprintf("%x", report)})
		}
	}
	next, err := protocol.InitializeDevice(dev, *baseSequence, override, progress)
	if err != nil {
		return err
	}
	emit(map[string]any{"type": "init_complete", "commands": len(protocol.InitWriteSequence), "next_sequence": next})
	return nil
}

func cmdKeepalive(args []string) error {
	fs := flag.NewFlagSet("keepalive", flag.ContinueOnError)
	sequence := fs.Int("sequence", 30000, "transaction sequence")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dev, err := protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	defer dev.Close()
	_, reply, err := protocol.RenewKeepalive(dev, *sequence)
	if err != nil {
		return err
	}
	data, _ := json.Marshal(reply)
	row := map[string]any{"type": "keepalive"}
	_ = json.Unmarshal(data, &row)
	emit(row)
	return nil
}

func cmdDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	secs := fs.Float64("seconds", 60, "daemon duration in seconds")
	renewSeconds := fs.Float64("renew-seconds", 20, "HID keepalive renewal interval")
	serialPort := fs.String("serial-port", "COM8", "serial port for initial KEEPALIVE ON")
	noSerialKeepalive := fs.Bool("no-serial-keepalive", false, "skip serial KEEPALIVE ON")
	baseSequence := fs.Int("base-sequence", 30000, "initial transaction sequence")
	verboseInit := fs.Bool("verbose-init", false, "print every initialization write")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if !*noSerialKeepalive {
		response, err := protocol.SerialExchange(*serialPort, "KEEPALIVE ON", 115200, 350*time.Millisecond)
		if err != nil {
			emit(map[string]any{"type": "serial_keepalive_error", "error": err.Error()})
		} else if response != "" {
			emit(map[string]any{"type": "serial_keepalive", "response": response})
		}
	}

	dev, err := protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	sequence := *baseSequence
	progress := func(index int, report []byte) {
		if *verboseInit {
			emit(map[string]any{"type": "init_write", "index": index, "hex": fmt.Sprintf("%x", report)})
		}
	}
	sequence, err = protocol.InitializeDevice(dev, sequence, nil, progress)
	if err != nil {
		dev.Close()
		return err
	}
	// Match the independently validated path: initialization and listening use
	// separate HID open handles.
	dev.Close()
	dev, err = protocol.OpenVendorHID()
	if err != nil {
		return err
	}
	defer dev.Close()

	start := time.Now()
	nextRenew := start.Add(seconds(*renewSeconds))
	for time.Since(start) < seconds(*secs) {
		now := time.Now()
		if !now.Before(nextRenew) {
			var reply protocol.KeepaliveReply
			sequence, reply, err = protocol.RenewKeepalive(dev, sequence)
			if err != nil {
				return err
			}
			data, _ := json.Marshal(reply)
			row := map[string]any{"type": "keepalive"}
			_ = json.Unmarshal(data, &row)
			row["t"] = float64(time.Since(start).Microseconds()) / 1e6
			emit(row)
			nextRenew = now.Add(seconds(*renewSeconds))
		}
		event, err := readEvent(dev)
		if err != nil {
			return err
		}
		if event != nil {
			emitStamped(event, time.Since(start))
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

func usage() {
	fmt.Fprintf(os.Stderr, `wpctl - WhisPrompt DG-01 host protocol CLI

Usage:
  wpctl listen [--seconds 10]
  wpctl status [--seconds 2]
  wpctl serial [--port COM8] COMMAND
  wpctl write-command OP RESOURCE SELECTOR SEQUENCE [PAYLOAD_HEX]
  wpctl replay-init [--base-sequence 30000] [--delay -1]
  wpctl keepalive [--sequence 30000]
  wpctl daemon [--seconds 60] [--renew-seconds 20]
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "listen":
		err = cmdListen(os.Args[2:])
	case "status":
		err = cmdStatus(os.Args[2:])
	case "serial":
		err = cmdSerial(os.Args[2:])
	case "write-command":
		err = cmdWriteCommand(os.Args[2:])
	case "replay-init":
		err = cmdReplayInit(os.Args[2:])
	case "keepalive":
		err = cmdKeepalive(os.Args[2:])
	case "daemon":
		err = cmdDaemon(os.Args[2:])
	case "help", "--help", "-h":
		usage()
		return
	default:
		usage()
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fatal(err)
	}
}
