package main

// JSON configuration for key remapping.
//
// Gesture model (pinned semantics): single-click commits at ~500ms, double
// after the second press, long-press threshold at ~380ms. hold_key actions
// only engage at the long-press threshold and release at the long release —
// short clicks emit no release event, so engaging earlier would stick keys.

import (
	"strings"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type ActionType string

const (
	ActionKeystroke ActionType = "keystroke"  // press+release a key chord once
	ActionHoldKey   ActionType = "hold_key"   // hold chord while physically held (long-press only)
	ActionText      ActionType = "text"       // type unicode text
	ActionLaunch    ActionType = "launch"     // start a program
	ActionMedia     ActionType = "media"      // media control key
)

type Action struct {
	Type   ActionType `json:"type"`
	Keys   []string   `json:"keys"`   // keystroke/hold_key chord, e.g. ["ctrl","shift","v"]
	Text   string     `json:"text"`   // text action payload
	Cmd    string     `json:"cmd"`    // launch command line
	Action string     `json:"action"` // media action name
}

type ButtonMapping struct {
	Single *Action `json:"single"`
	Double *Action `json:"double"`
	Long   *Action `json:"long"`
}

type Config struct {
	Buttons map[string]*ButtonMapping `json:"buttons"` // physical names: "A" (thumb), "B" (index), "C" (middle)
}

// physical name -> internal source index (pinned: 2=A thumb, 1=B index, 0=C middle)
var nameToSource = map[string]uint8{"A": 2, "B": 1, "C": 0, "WHEEL": 3}

func loadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &Config{}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("config parse: %w", err)
	}
	return cfg, cfg.validate()
}

func (c *Config) validate() error {
	for name, bm := range c.Buttons {
		if _, ok := nameToSource[name]; !ok {
			return fmt.Errorf("unknown button %q (valid: A, B, C, WHEEL)", name)
		}
		for gesture, a := range map[string]*Action{"single": bm.Single, "double": bm.Double, "long": bm.Long} {
			if a == nil {
				continue
			}
			if err := validateAction(a); err != nil {
				return fmt.Errorf("%s.%s: %w", name, gesture, err)
			}
		}
	}
	return nil
}

func validateAction(a *Action) error {
	switch a.Type {
	case ActionKeystroke, ActionHoldKey:
		if len(a.Keys) == 0 {
			return fmt.Errorf("keys required")
		}
		for _, k := range a.Keys {
			if _, ok := lookupKey(k); !ok {
				return fmt.Errorf("unknown key %q", k)
			}
		}
	case ActionText:
		if a.Text == "" {
			return fmt.Errorf("text required")
		}
	case ActionLaunch:
		if a.Cmd == "" {
			return fmt.Errorf("cmd required")
		}
	case ActionMedia:
		if _, ok := mediaKeys[a.Action]; !ok {
			return fmt.Errorf("unknown media action %q", a.Action)
		}
	default:
		return fmt.Errorf("unknown action type %q", a.Type)
	}
	return nil
}

// reloadIfChanged returns a fresh config when the file mtime advanced.
func reloadIfChanged(path string, last time.Time) (*Config, time.Time, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, last, err
	}
	if !st.ModTime().After(last) {
		return nil, last, nil
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return nil, st.ModTime(), err
	}
	return cfg, st.ModTime(), nil
}

// --- settings-UI serialization helpers ---

// actionToParams renders an action's editable parameter string.
func actionToParams(a *Action) string {
	if a == nil {
		return ""
	}
	switch a.Type {
	case ActionKeystroke, ActionHoldKey:
		out := ""
		for i, k := range a.Keys {
			if i > 0 {
				out += "+"
			}
			out += k
		}
		return out
	case ActionText:
		return a.Text
	case ActionLaunch:
		return a.Cmd
	case ActionMedia:
		return a.Action
	}
	return ""
}

// paramsToAction builds an action from a type name and raw parameter string.
// Key chords accept "ctrl+shift+v" or "ctrl, shift, v" separators.
func paramsToAction(typ string, params string) (*Action, error) {
	a := &Action{Type: ActionType(typ)}
	switch a.Type {
	case ActionKeystroke, ActionHoldKey:
		fields := strings.FieldsFunc(params, func(r rune) bool { return r == '+' || r == ',' })
		for _, f := range fields {
			f = strings.TrimSpace(f)
			if f != "" {
				a.Keys = append(a.Keys, f)
			}
		}
	case ActionText:
		a.Text = params
	case ActionLaunch:
		a.Cmd = params
	case ActionMedia:
		a.Action = strings.TrimSpace(params)
	case "":
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown action type %q", typ)
	}
	if err := validateAction(a); err != nil {
		return nil, err
	}
	return a, nil
}

func saveConfig(path string, cfg *Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0644)
}
