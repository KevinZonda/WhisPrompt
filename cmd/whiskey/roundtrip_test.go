package main

import "testing"

func TestParamsRoundtrip(t *testing.T) {
	for _, tc := range []struct {
		typ, params string
	}{
		{"keystroke", "ctrl+shift+v"},
		{"keystroke", "ctrl, shift, v"}, // comma form normalizes
		{"hold_key", "ctrl"},
		{"text", "hello world"},
		{"launch", "notepad.exe"},
		{"media", "play_pause"},
	} {
		a, err := paramsToAction(tc.typ, tc.params)
		if err != nil {
			t.Errorf("%s %q: %v", tc.typ, tc.params, err)
			continue
		}
		if tc.typ == "keystroke" && len(a.Keys) != 3 && tc.params != "ctrl" {
			t.Errorf("keystroke keys: %v", a.Keys)
		}
	}
}

func TestParamsRejectsBadInput(t *testing.T) {
	for _, tc := range [][2]string{
		{"keystroke", ""},              // no keys
		{"keystroke", "ctrl+nosuchkey"}, // unknown key
		{"media", "explode"},            // unknown media action
		{"bogus_type", "x"},             // unknown type
	} {
		if _, err := paramsToAction(tc[0], tc[1]); err == nil {
			t.Errorf("paramsToAction(%q, %q) accepted", tc[0], tc[1])
		}
	}
}

func TestActionToParamsSerialization(t *testing.T) {
	a := &Action{Type: ActionKeystroke, Keys: []string{"ctrl", "shift", "v"}}
	if got := actionToParams(a); got != "ctrl+shift+v" {
		t.Errorf("got %q", got)
	}
}
