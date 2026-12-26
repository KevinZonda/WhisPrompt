package main

import (
	"testing"
	"time"

	protocol "github.com/KevinZonda/WhisPrompt/protocol"
)

type mockExec struct {
	fired    []ActionType
	heldDown int
	heldUp   int
	released int
}

func (m *mockExec) fire(a *Action) error     { m.fired = append(m.fired, a.Type); return nil }
func (m *mockExec) holdDown(a *Action) error { m.heldDown++; return nil }
func (m *mockExec) holdUp(a *Action) error   { m.heldUp++; return nil }
func (m *mockExec) releaseAll()              { m.released++ }

func keyAction(t ActionType) *Action {
	return &Action{Type: t, Keys: []string{"ctrl"}}
}

func testConfig() *Config {
	return &Config{Buttons: map[string]*ButtonMapping{
		"A": &ButtonMapping{
			Single: keyAction(ActionKeystroke),
			Double: keyAction(ActionKeystroke),
			Long:   keyAction(ActionHoldKey),
		},
	}}
}

func ev(src uint8, kind uint8) *protocol.KeyEvent {
	return &protocol.KeyEvent{Source: src, Kind: kind}
}

func TestSingleClickFiresOnce(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	now := time.Now()
	eng.handle(ev(2, 5), now) // sequence start: no action
	if len(m.fired) != 0 {
		t.Fatalf("kind5 fired something: %v", m.fired)
	}
	eng.handle(ev(2, 1), now) // single commit
	if len(m.fired) != 1 {
		t.Fatalf("want 1 fire, got %d", len(m.fired))
	}
}

func TestDoubleClickFiresDoubleOnce(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	now := time.Now()
	eng.handle(ev(2, 5), now)
	eng.handle(ev(2, 2), now)
	if len(m.fired) != 1 {
		t.Fatalf("want exactly 1 fire, got %d", len(m.fired))
	}
}

func TestHoldEngagesAtThresholdAndReleasesAtLongRelease(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	now := time.Now()
	eng.handle(ev(2, 5), now)
	if m.heldDown != 0 {
		t.Fatal("hold engaged at kind5 — would stick keys on short clicks")
	}
	eng.handle(ev(2, 3), now) // long-press threshold
	if m.heldDown != 1 {
		t.Fatalf("want holdDown at kind3, got %d", m.heldDown)
	}
	eng.handle(ev(2, 4), now) // long release
	if m.heldUp != 1 {
		t.Fatalf("want holdUp at kind4, got %d", m.heldUp)
	}
}

func TestShortClickNeverEngagesHold(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	now := time.Now()
	eng.handle(ev(2, 5), now)
	eng.handle(ev(2, 1), now) // short click commits; no release event exists
	if m.heldDown != 0 {
		t.Fatal("short click engaged hold — keys would stick forever")
	}
	if len(m.fired) != 1 {
		t.Fatalf("single action should still fire, got %d fires", len(m.fired))
	}
}

func TestReleaseWithoutHoldDoesNotError(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	// kind4 without preceding kind3 hold (non-hold long action or race)
	eng.handle(ev(2, 4), time.Now())
	if m.heldUp != 0 {
		t.Fatal("spurious holdUp")
	}
}

func TestWatchdogForceReleases(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	start := time.Now()
	eng.handle(ev(2, 3), start)
	if m.heldDown != 1 {
		t.Fatal("setup: hold not engaged")
	}
	eng.watchdog(start.Add(maxHold + time.Second))
	if m.released != 1 {
		t.Fatalf("watchdog should force release, got %d", m.released)
	}
	eng.watchdog(start.Add(maxHold + 2*time.Second))
	if m.released != 1 {
		t.Fatal("watchdog must not release twice")
	}
}

func TestUnmappedButtonIgnored(t *testing.T) {
	m := &mockExec{}
	eng := newEngine(testConfig(), m, nil)
	now := time.Now()
	for _, kind := range []uint8{5, 3, 4, 1, 2} {
		eng.handle(ev(1, kind), now) // B unmapped
	}
	if len(m.fired) != 0 || m.heldDown != 0 {
		t.Fatal("unmapped button produced actions")
	}
}

func TestConfigValidation(t *testing.T) {
	cfg := &Config{Buttons: map[string]*ButtonMapping{
		"X": &ButtonMapping{Single: keyAction(ActionKeystroke)},
	}}
	if err := cfg.validate(); err == nil {
		t.Fatal("unknown button X accepted")
	}
	cfg = &Config{Buttons: map[string]*ButtonMapping{
		"A": &ButtonMapping{Single: &Action{Type: ActionKeystroke, Keys: []string{"nosuchkey"}}},
	}}
	if err := cfg.validate(); err == nil {
		t.Fatal("unknown key name accepted")
	}
}

func TestKeyLookup(t *testing.T) {
	for name, want := range map[string]uint16{
		"ctrl": vkCtrl, "shift": vkShift, "a": 'A', "z": 'Z', "5": '5',
		"f17": 0x70 + 16, "F1": 0x70, "enter": vkEnter, "space": vkSpace,
	} {
		got, ok := lookupKey(name)
		if !ok || got != want {
			t.Errorf("lookupKey(%q) = %x,%v want %x", name, got, ok, want)
		}
	}
	if _, ok := lookupKey("f25"); ok {
		t.Error("f25 accepted")
	}
	if _, ok := lookupKey(""); ok {
		t.Error("empty key accepted")
	}
}
