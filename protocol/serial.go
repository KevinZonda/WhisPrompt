package protocol

import (
	"fmt"
	"strings"
	"time"

	serial "go.bug.st/serial"
)

// SerialExchange sends one benign ASCII command to the DG-01 CDC ACM console
// and collects output for wait. The command is newline-terminated.
func SerialExchange(portName, command string, baud int, wait time.Duration) (string, error) {
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("empty serial command")
	}
	port, err := serial.Open(portName, &serial.Mode{
		BaudRate: baud,
		DataBits: 8,
		Parity:   serial.NoParity,
		StopBits: serial.OneStopBit,
	})
	if err != nil {
		return "", err
	}
	defer port.Close()

	if err := port.SetReadTimeout(20 * time.Millisecond); err != nil {
		return "", err
	}
	_ = port.ResetInputBuffer()
	written, err := port.Write([]byte(command + "\n"))
	if err != nil {
		return "", err
	}
	if written != len(command)+1 {
		return "", fmt.Errorf("short serial write: %d != %d", written, len(command)+1)
	}
	if err := port.Drain(); err != nil {
		return "", err
	}

	deadline := time.Now().Add(wait)
	buf := make([]byte, 8192)
	out := make([]byte, 0, 4096)
	for time.Now().Before(deadline) {
		n, err := port.Read(buf)
		if err != nil {
			return "", err
		}
		if n > 0 {
			out = append(out, buf[:n]...)
		}
	}
	return string(out), nil
}
