package main

// whiskey - WhisPrompt DG-01 key remapping client.
//
// Tray daemon: acquires the HID lease with the pinned initialization
// sequence, keeps it with 20s renewals, translates gesture events into
// configured actions. Mutually exclusive with the official WhisPrompt client
// (both want the lease); close it first. whismon remains the debug/monitor UI.

import (
	"os/exec"
	"path/filepath"
	"errors"
	"flag"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	hid "github.com/sstallion/go-hid"
	protocol "github.com/KevinZonda/WhisPrompt/protocol"
)

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, time.Now().Format("15:04:05")+" "+format+"\n", args...)
}

func main() {
	configPath := flag.String("config", "whiskey.json", "mapping config path")
	serialPort := flag.String("serial-port", "COM8", "serial port for initial KEEPALIVE ON")
	noSerialKA := flag.Bool("no-serial-keepalive", false, "skip serial KEEPALIVE ON")
	noTray := flag.Bool("no-tray", false, "run headless without tray icon")
	baseSeq := flag.Int("base-sequence", 30000, "initial transaction sequence")
	renewSeconds := flag.Float64("renew-seconds", 20, "HID lease renewal interval")
	flag.Parse()

	var paused atomic.Bool
	statusCh := make(chan string, 8)
	stopCh := make(chan struct{})
	debugCh := make(chan struct{}, 1)

	go deviceLoop(deviceArgs{
		configPath:   *configPath,
		serialPort:   *serialPort,
		noSerialKA:   *noSerialKA,
		baseSeq:      *baseSeq,
		renewSeconds: *renewSeconds,
		paused:       &paused,
		statusCh:     statusCh,
		stopCh:       stopCh,
		debugCh:      debugCh,
	})

	if *noTray {
		headlessWait(stopCh)
		return
	}
	runTray(&paused, statusCh, stopCh, debugCh, *configPath)
}

type deviceArgs struct {
	configPath   string
	serialPort   string
	noSerialKA   bool
	baseSeq      int
	renewSeconds float64
	paused       *atomic.Bool
	statusCh     chan<- string
	stopCh       chan struct{}
	debugCh      chan struct{} // tray requests a whismon debug handoff
}

func (a deviceArgs) status(msg string) {
	select {
	case a.statusCh <- msg:
	default: // tray not consuming yet; drop rather than block the device loop
	}
}

func deviceLoop(a deviceArgs) {
	cfg, err := loadConfig(a.configPath)
	if err != nil {
		logf("config: %v (starting unmapped; fix the file and it hot-reloads)", err)
		cfg = &Config{Buttons: map[string]*ButtonMapping{}}
	} else {
		logf("config loaded: %d button(s) mapped", len(cfg.Buttons))
	}
	cfgTime := time.Now()
	if st, err := os.Stat(a.configPath); err == nil {
		cfgTime = st.ModTime()
	}

	exec0 := newWinExecutor(logf)
	eng := newEngine(cfg, exec0, logf)
	eng.paused = a.paused.Load

	if !a.noSerialKA {
		if resp, err := protocol.SerialExchange(a.serialPort, "KEEPALIVE ON", 115200, 350*time.Millisecond); err != nil {
			logf("serial keepalive: %v", err)
		} else if resp != "" {
			logf("serial keepalive: %s", firstLine(resp))
		}
	}

	defer exec0.releaseAll()

	for { // session loop: re-entered after each whismon debug handoff
		dev, err := protocol.OpenVendorHID()
		if err != nil {
			logf("HID open: %v (retrying in 5s)", err)
			a.status("HID open failed")
			select {
			case <-a.stopCh:
				return
			case <-time.After(5 * time.Second):
				continue
			}
		}
		seq := a.baseSeq
		seq, err = protocol.InitializeDevice(dev, seq, nil, nil)
		if err != nil {
			logf("initialization: %v", err)
			a.status("init failed")
			dev.Close()
			return
		}
		// validated path: initialize and listen on separate handles
		dev.Close()
		dev, err = protocol.OpenVendorHID()
		if err != nil {
			logf("HID reopen: %v", err)
			a.status("HID reopen failed")
			return
		}
		logf("initialized; listening (seq=%d)", seq)
		a.status("initialized")

		if a.runSession(dev, eng, seq, a.configPath, cfgTime, exec0) {
			return // stop requested
		}
		// debug handoff requested: device closed inside runSession
	}
}

// runSession owns the listen/renew loop until stop (true) or debug handoff (false).
func (a deviceArgs) runSession(dev *hid.Device, eng *engine, seq int, configPath string, cfgTime time.Time, exec0 *winExecutor) bool {
	buf := make([]byte, 64)
	nextRenew := time.Now().Add(time.Duration(a.renewSeconds * float64(time.Second)))
	nextConfigCheck := time.Now().Add(2 * time.Second)
	watchdogTick := time.NewTicker(time.Second)
	defer watchdogTick.Stop()

	for {
		select {
		case <-a.stopCh:
			exec0.releaseAll()
			dev.Close()
			return true
		case <-a.debugCh:
			exec0.releaseAll()
			dev.Close() // release before whismon grabs the device
			a.runWhismon()
			return false
		default:
		}
		now := time.Now()

		if !now.Before(nextRenew) {
			nseq, reply, rerr := protocol.RenewKeepalive(dev, seq)
			seq = nseq
			if rerr != nil {
				logf("lease renewal failed: %v", rerr)
			} else if reply.Active == 0 {
				logf("lease reported inactive (remaining=%dms)", reply.RemainingMS)
			}
			nextRenew = now.Add(time.Duration(a.renewSeconds * float64(time.Second)))
		}

		if !now.Before(nextConfigCheck) {
			if fresh, mt, err := reloadIfChanged(a.configPath, cfgTime); err != nil {
				logf("config reload: %v", err)
				cfgTime = mt
			} else if fresh != nil {
				eng.setConfig(fresh)
				cfgTime = mt
				logf("config reloaded: %d button(s) mapped", len(fresh.Buttons))
				a.status("config reloaded")
			}
			nextConfigCheck = now.Add(2 * time.Second)
		}

		select {
		case now2 := <-watchdogTick.C:
			eng.watchdog(now2)
		default:
		}

		n, err := dev.Read(buf)
		if errors.Is(err, hid.ErrTimeout) {
			err = nil
		}
		if err != nil {
			logf("HID read failed: %v (retrying in 1s)", err)
			time.Sleep(time.Second)
			continue
		}
		if n == 0 {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		parsed := protocol.ParseReport(buf[:n])
		if ev, ok := parsed.(*protocol.KeyEvent); ok {
			if desc := eng.handle(ev, time.Now()); desc != "" {
				logf("%s (kind=%d seq=%d)", desc, ev.Kind, ev.EventSequence)
				a.status(desc)
			}
		}
	}
}

func firstLine(s string) string {
	for i := range s {
		if s[i] == '\n' {
			return s[:i]
		}
	}
	return s
}

// runWhismon launches the debug GUI and blocks until it exits.
// The device is already released by the caller; the session loop reinitializes
// when this returns.
func (a deviceArgs) runWhismon() {
	path := locateWhismon()
	if path == "" {
		logf("whismon.exe not found (looked beside whiskey.exe and in cwd)")
		a.status("whismon not found")
		return
	}
	logf("handing device to whismon: %s", path)
	a.status("whismon debug active")
	cmd := exec.Command(path)
	if err := cmd.Start(); err != nil {
		logf("whismon launch: %v", err)
		a.status("whismon launch failed")
		return
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			logf("whismon exited: %v", err)
		}
	case <-a.stopCh:
		_ = cmd.Process.Kill()
		<-done
	}
	logf("whismon closed; reinitializing")
	a.status("resuming")
}

func locateWhismon() string {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "whismon.exe"))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, "whismon.exe"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}
