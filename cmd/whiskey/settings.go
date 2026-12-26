package main

// Settings window: 3x3 editor (buttons x gestures) writing whiskey.json.
// Saving is the only apply path — the daemon's 2s hot-reload picks it up.

import (
	"fmt"

	"github.com/lxn/walk"
)

var actionTypeOptions = []string{"", "keystroke", "hold_key", "text", "launch", "media"}

type settingRow struct {
	button  string
	gesture string
	combo   *walk.ComboBox
	edit    *walk.LineEdit
}

var settingsWin *walk.MainWindow // single instance; nil when closed

func openSettings(cfgPath string) {
	if settingsWin != nil {
		_ = settingsWin.BringToTop()
		return
	}

	mw, err := walk.NewMainWindow()
	if err != nil {
		logf("settings window: %v", err)
		return
	}
	settingsWin = mw
	mw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		settingsWin = nil
	})
	mw.SetTitle("whiskey settings")
	mw.SetLayout(walk.NewVBoxLayout())
	mw.SetSize(walk.Size{Width: 620, Height: 420})

	cfg, err := loadConfig(cfgPath)
	if err != nil {
		cfg = &Config{Buttons: map[string]*ButtonMapping{}}
	}

	var rows []*settingRow
	gestures := []struct {
		name string
		get  func(*ButtonMapping) *Action
	}{
		{"single", func(bm *ButtonMapping) *Action { return bm.Single }},
		{"double", func(bm *ButtonMapping) *Action { return bm.Double }},
		{"long", func(bm *ButtonMapping) *Action { return bm.Long }},
	}
	for _, btn := range []struct{ name, label string }{
		{"A", "A (thumb)"}, {"B", "B (index)"}, {"C", "C (middle)"},
	} {
		for _, g := range gestures {
			rowc, err := walk.NewComposite(mw)
			if err != nil {
				return
			}
			hbox := walk.NewHBoxLayout()
			hbox.SetMargins(walk.Margins{HNear: 0, VNear: 0, HFar: 0, VFar: 0})
			rowc.SetLayout(hbox)

			lbl, err := walk.NewLabel(rowc)
			if err != nil {
				return
			}
			lbl.SetText(fmt.Sprintf("%s %s", btn.label, g.name))
			lbl.SetMinMaxSize(walk.Size{Width: 110, Height: 0}, walk.Size{Width: 110, Height: 100})

			combo, err := walk.NewComboBox(rowc)
			if err != nil {
				return
			}
			_ = combo.SetModel(actionTypeOptions)
			combo.SetMinMaxSize(walk.Size{Width: 110, Height: 0}, walk.Size{Width: 110, Height: 100})

			edit, err := walk.NewLineEdit(rowc)
			if err != nil {
				return
			}

			var cur *Action
			if bm, ok := cfg.Buttons[btn.name]; ok && bm != nil {
				cur = g.get(bm)
			}
			if cur != nil {
				combo.SetText(string(cur.Type))
				edit.SetText(actionToParams(cur))
			}
			rows = append(rows, &settingRow{button: btn.name, gesture: g.name, combo: combo, edit: edit})
		}
	}

	hint, err := walk.NewLabel(mw)
	if err == nil {
		hint.SetText("keys: ctrl+shift+v  |  media: play_pause next prev volume_up volume_down mute stop\nempty type = unmapped; save writes whiskey.json and hot-reloads within 2s")
	}

	btnRow, err := walk.NewComposite(mw)
	if err != nil {
		return
	}
	btnRow.SetLayout(walk.NewHBoxLayout())

	saveBtn, err := walk.NewPushButton(btnRow)
	if err != nil {
		return
	}
	saveBtn.SetText("Save")
	cancelBtn, err := walk.NewPushButton(btnRow)
	if err != nil {
		return
	}
	cancelBtn.SetText("Cancel")

	saveBtn.Clicked().Attach(func() {
		out := &Config{Buttons: map[string]*ButtonMapping{}}
		for _, r := range rows {
			typ := r.combo.Text()
			if typ == "" {
				continue
			}
			a, err := paramsToAction(typ, r.edit.Text())
			if err != nil {
				walk.MsgBox(mw, "Invalid entry", fmt.Sprintf("%s %s: %v", r.button, r.gesture, err), walk.MsgBoxIconWarning)
				return
			}
			bm := out.Buttons[r.button]
			if bm == nil {
				bm = &ButtonMapping{}
				out.Buttons[r.button] = bm
			}
			switch r.gesture {
			case "single":
				bm.Single = a
			case "double":
				bm.Double = a
			case "long":
				bm.Long = a
			}
		}
		if err := saveConfig(cfgPath, out); err != nil {
			walk.MsgBox(mw, "Save failed", err.Error(), walk.MsgBoxIconError)
			return
		}
		logf("settings saved to %s", cfgPath)
		mw.Close()
	})
	cancelBtn.Clicked().Attach(func() { mw.Close() })

	mw.Show()
	_ = mw.BringToTop()
}
