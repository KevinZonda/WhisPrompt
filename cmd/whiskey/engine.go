package main

// Gesture engine: consumes validated key events, produces trigger actions.
//
// Pinned event model (captures/gesture-clean.jsonl):
//   kind5 = gesture sequence start (first press down)
//   kind3 = long-press threshold crossing at ~380ms (still held)
//   kind4 = release of a long press (only after kind3)
//   kind1 = single-click commit at ~500ms window expiry
//   kind2 = double-click commit after second press completes
// No release events exist for short clicks; no kind5 for a double's 2nd press.

import (
	"fmt"
	"time"

	protocol "github.com/KevinZonda/WhisPrompt/protocol"
)

type executor interface {
	fire(a *Action) error      // one-shot action
	holdDown(a *Action) error  // engage a hold action
	holdUp(a *Action) error    // release a hold action
	releaseAll()               // panic release for stuck-key safety
}

type trigger struct {
	source  uint8
	gesture string // "single" / "double" / "long_start" / "long_end"
}

// maxHold is the stuck-key watchdog: any hold longer than this is force-released.
const maxHold = 15 * time.Second

type buttonState struct {
	held      bool      // currently inside a long-press hold
	holdSince time.Time
}

type engine struct {
	cfg    *Config
	exec   executor
	states map[uint8]*buttonState
	logf   func(format string, args ...any)
	paused func() bool // nil = never paused
}

func newEngine(cfg *Config, exec executor, logf func(string, ...any)) *engine {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &engine{cfg: cfg, exec: exec, states: map[uint8]*buttonState{}, logf: logf}
}

func (e *engine) setConfig(cfg *Config) {
	e.cfg = cfg
	// config change mid-hold: release to avoid stuck keys under stale mapping
	for _, st := range e.states {
		if st.held {
			e.exec.releaseAll()
			st.held = false
		}
	}
}

func (e *engine) state(src uint8) *buttonState {
	st, ok := e.states[src]
	if !ok {
		st = &buttonState{}
		e.states[src] = st
	}
	return st
}

func (e *engine) mapping(src uint8) *ButtonMapping {
	for name, s := range nameToSource {
		if s == src {
			if bm, ok := e.cfg.Buttons[name]; ok {
				return bm
			}
		}
	}
	return nil
}

// handle processes one key event; returns a human-readable trigger description for logging.
func (e *engine) handle(ev *protocol.KeyEvent, now time.Time) string {
	if ev.Source == 3 {
		return "" // wheel click unmapped for now
	}
	// paused: only hold releases pass through — skipping kind4 would stick keys
	if e.paused != nil && e.paused() && ev.Kind != 4 {
		return ""
	}
	bm := e.mapping(ev.Source)
	if bm == nil {
		return ""
	}
	st := e.state(ev.Source)

	switch ev.Kind {
	case 3: // long-press threshold crossed, still held
		if bm.Long != nil && bm.Long.Type == ActionHoldKey {
			if err := e.exec.holdDown(bm.Long); err != nil {
				e.logf("hold down failed: %v", err)
				return ""
			}
			st.held = true
			st.holdSince = now
			return fmt.Sprintf("src%d long hold DOWN", ev.Source)
		}
		if bm.Long != nil {
			if err := e.exec.fire(bm.Long); err != nil {
				e.logf("long action failed: %v", err)
				return ""
			}
			return fmt.Sprintf("src%d long fired", ev.Source)
		}

	case 4: // long-press release
		if st.held {
			if err := e.exec.holdUp(bm.Long); err != nil {
				e.logf("hold up failed: %v", err)
			}
			st.held = false
			return fmt.Sprintf("src%d long hold UP", ev.Source)
		}
		// release without hold: the long action already fired at kind3

	case 1: // single-click commit
		if bm.Single != nil {
			if err := e.exec.fire(bm.Single); err != nil {
				e.logf("single action failed: %v", err)
				return ""
			}
			return fmt.Sprintf("src%d single fired", ev.Source)
		}

	case 2: // double-click commit
		if bm.Double != nil {
			if err := e.exec.fire(bm.Double); err != nil {
				e.logf("double action failed: %v", err)
				return ""
			}
			return fmt.Sprintf("src%d double fired", ev.Source)
		}
	}
	return ""
}

// watchdog force-releases holds that outlive maxHold (RF drops can eat kind4).
func (e *engine) watchdog(now time.Time) {
	for src, st := range e.states {
		if st.held && now.Sub(st.holdSince) > maxHold {
			e.logf("watchdog: force release src%d after %v", src, now.Sub(st.holdSince))
			e.exec.releaseAll()
			st.held = false
		}
	}
}
