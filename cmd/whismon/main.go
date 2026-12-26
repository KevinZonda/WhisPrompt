package main

// whismon - WhisPrompt DG-01 monitor GUI (walk port of whisprompt_gui.py).

import (
	"fmt"
	"log"
	"os"
	"time"

	protocol "github.com/KevinZonda/WhisPrompt/protocol"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

type keyCard struct {
	source int
	name   string
	code   string
	frame  *walk.Composite
	title  *walk.Label
	state  *walk.Label
	detail *walk.Label
}

type monitorApp struct {
	mw            *walk.MainWindow
	worker        *deviceWorker
	hook          rawInputHook
	log           *walk.TextEdit
	connLabel     *walk.Label
	keepLabel     *walk.Label
	teleLabels    map[string]*walk.Label
	cards         []*keyCard
	cardBySrc     map[int]*keyCard
	autoScroll    *walk.CheckBox
	autoRenew     *walk.CheckBox
	serialKA      *walk.CheckBox
	portEdit      *walk.LineEdit
	cmdEdit       *walk.LineEdit
	brushPressed  *walk.SolidColorBrush
	brushReleased *walk.SolidColorBrush
	brushEvent    *walk.SolidColorBrush
	brushNone     walk.Brush
	logLines      int
}

func main() {
	app := &monitorApp{
		teleLabels: map[string]*walk.Label{},
		worker:     newDeviceWorker(),
	}
	app.worker.serialPort = "COM8"

	var err error
	if app.brushPressed, err = walk.NewSolidColorBrush(walk.RGB(118, 196, 150)); err != nil {
		log.Fatal(err)
	}
	if app.brushReleased, err = walk.NewSolidColorBrush(walk.RGB(232, 232, 232)); err != nil {
		log.Fatal(err)
	}
	if app.brushEvent, err = walk.NewSolidColorBrush(walk.RGB(255, 242, 199)); err != nil {
		log.Fatal(err)
	}
	defer app.brushPressed.Dispose()
	defer app.brushReleased.Dispose()
	defer app.brushEvent.Dispose()

	tp := newTouchPanel()

	cardDefs := []struct {
		source int
		name   string
		code   string
	}{
		{2, "A / 拇指", "F17"},
		{1, "B / 食指", "F18"},
		{0, "C / 中指", "F19"},
		{3, "Wheel / 滚轮", "F20"},
	}

	var cardWidgets []Widget
	app.cardBySrc = map[int]*keyCard{}
	for _, def := range cardDefs {
		card := &keyCard{source: def.source, name: def.name, code: def.code}
		app.cards = append(app.cards, card)
		app.cardBySrc[def.source] = card
		cardWidgets = append(cardWidgets, Composite{
			AssignTo: &card.frame,
			Layout:   VBox{MarginsZero: false},
			Children: []Widget{
				Label{AssignTo: &card.title, Text: def.name, Font: Font{Family: "Segoe UI", PointSize: 12, Bold: true}, TextAlignment: AlignCenter},
				Label{AssignTo: &card.state, Text: "RELEASED / UNKNOWN", Font: Font{Family: "Segoe UI", PointSize: 9, Bold: true}, TextAlignment: AlignCenter},
				Label{AssignTo: &card.detail, Text: def.code + " · no events", Font: Font{Family: "Consolas", PointSize: 8}, TextAlignment: AlignCenter},
			},
		})
	}

	teleFields := []struct{ key, label string }{
		{"battery", "Battery"},
		{"charging", "Charging raw"},
		{"link", "Link active"},
		{"metric", "Link quality"},
		{"imu", "IMU raw"},
		{"wireless", "Wireless seq"},
	}
	type teleCell struct {
		key string
		lbl *walk.Label
	}
	var cells []*teleCell
	var teleWidgets []Widget
	for _, f := range teleFields {
		cell := &teleCell{key: f.key}
		cells = append(cells, cell)
		teleWidgets = append(teleWidgets, Composite{
			Layout:  VBox{MarginsZero: true},
			MinSize: Size{Width: 112, Height: 0}, // fixed width: value width swings must not reflow the row
			Children: []Widget{
				Label{Text: f.label, Font: Font{Family: "Segoe UI", PointSize: 8}},
				Label{AssignTo: &cell.lbl, Text: "—", Font: Font{Family: "Consolas", PointSize: 11, Bold: true}},
			},
		})
	}

	if err := (MainWindow{
		AssignTo: &app.mw,
		Title:    "WhisPrompt DG-01 Monitor (Go)",
		Size:     Size{Width: 980, Height: 880},
		MinSize:  Size{Width: 860, Height: 740},
		Layout:   VBox{},
		Children: []Widget{
			GroupBox{
				Title:  "Device / Telemetry",
				Layout: HBox{},
				Children: append([]Widget{
					Composite{
						Layout: VBox{MarginsZero: true},
						Children: []Widget{
							Label{AssignTo: &app.connLabel, Text: "disconnected", Font: Font{Family: "Segoe UI", PointSize: 10, Bold: true}},
							Label{AssignTo: &app.keepLabel, Text: "keepalive: no reply yet", Font: Font{Family: "Segoe UI", PointSize: 8}},
						},
					},
				}, teleWidgets...),
			},
			GroupBox{
				Title:    "Input state (5=press start; 1/2 click commits; 3=held; 4=long release)",
				Layout:   HBox{},
				Children: cardWidgets,
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{Text: "Connect", OnClicked: func() { app.worker.command("connect", nil) }},
					PushButton{Text: "Disconnect", OnClicked: func() { app.worker.command("disconnect", nil) }},
					PushButton{Text: "Initialize", OnClicked: app.onInitialize},
					CheckBox{AssignTo: &app.serialKA, Text: "serial KEEPALIVE before init", Checked: true},
					CheckBox{AssignTo: &app.autoRenew, Text: "auto HID renew 20s", Checked: true, OnCheckedChanged: func() {
						app.worker.command("auto_renew", app.autoRenew.Checked())
					}},
					PushButton{Text: "Renew now", OnClicked: func() { app.worker.command("renew", nil) }},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					Label{Text: "Port"},
					LineEdit{AssignTo: &app.portEdit, Text: "COM8", MaxSize: Size{Width: 70}},
					LineEdit{AssignTo: &app.cmdEdit, Text: "STATUS"},
					PushButton{Text: "Send serial", OnClicked: func() { app.sendSerial("") }},
					PushButton{Text: "STATUS", OnClicked: func() { app.sendSerial("STATUS") }},
					PushButton{Text: "CHANNEL", OnClicked: func() { app.sendSerial("CHANNEL STATUS") }},
					CheckBox{AssignTo: &app.autoScroll, Text: "auto scroll", Checked: true},
					PushButton{Text: "Clear", OnClicked: func() { app.log.SetText("") }},
					PushButton{Text: "Save log", OnClicked: app.saveLog},
				},
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					GroupBox{
						Title:    "Touchpad / 触摸板",
						Layout:   HBox{},
						Children: []Widget{tp.widgetDef()},
					},
					TextEdit{
						AssignTo: &app.log,
						ReadOnly: true,
						VScroll:  true,
						HScroll:  true,
						Font:     Font{Family: "Consolas", PointSize: 9},
					},
				},
			},
		},
	}).Create(); err != nil {
		log.Fatal(err)
	}

	// AssignTo targets are only populated during Create; build the lookup now.
	for _, cell := range cells {
		app.teleLabels[cell.key] = cell.lbl
	}

	// raw input hook on the visible main window
	err = app.hook.install(
		uintptr(app.mw.Handle()),
		func(ev rawMouseEvent) {
			if !ev.IsDG01 {
				return
			}
			if ev.Wheel {
				dir := "up"
				if ev.Delta < 0 {
					dir = "down"
				}
				app.postLog("telemetry", fmt.Sprintf("wheel rotation %s delta=%d axis=%s", dir, ev.Delta, ev.Axis))
				if card := app.cardBySrc[3]; card != nil {
					app.postCardEvent(card, "wheel "+dir)
				}
				tp.onWheel(dir)
			} else {
				// movement or button transitions (wheel events carry no motion)
				tp.onMouseEvent(ev)
			}
		},
		func(e error) {
			app.postLog("warn", fmt.Sprintf("Raw Input parse failed: %v", e))
		},
	)
	if err != nil {
		app.postLog("warn", fmt.Sprintf("Raw Input wheel hook unavailable: %v", err))
	}

	go app.worker.run()
	go app.dispatcher()

	app.worker.command("connect", nil)

	app.mw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		app.hook.remove()
		app.worker.command("stop", nil)
	})

	app.mw.Run()
}

func (a *monitorApp) onInitialize() {
	a.worker.command("serial_port", a.portEdit.Text())
	a.worker.command("initialize", a.serialKA.Checked())
}

func (a *monitorApp) sendSerial(cmd string) {
	if cmd == "" {
		cmd = a.cmdEdit.Text()
	}
	a.worker.command("serial_port", a.portEdit.Text())
	a.worker.command("serial", cmd)
}

func (a *monitorApp) saveLog() {
	dlg := new(walk.FileDialog)
	dlg.Title = "Save event log"
	dlg.Filter = "Log files (*.log)|*.log|Text files (*.txt)|*.txt|All files (*.*)|*.*"
	dlg.FilePath = "whismon.log"
	ok, err := dlg.ShowSave(a.mw)
	if err != nil || !ok {
		return
	}
	if err := os.WriteFile(dlg.FilePath, []byte(a.log.Text()), 0644); err != nil {
		a.postLog("error", fmt.Sprintf("save log failed: %v", err))
	}
}

// dispatcher shuttles worker events into the UI thread.
func (a *monitorApp) dispatcher() {
	for ev := range a.worker.out {
		ev := ev
		a.mw.Synchronize(func() { a.applyEvent(ev) })
	}
}

func (a *monitorApp) postLog(level, text string) {
	a.mw.Synchronize(func() { a.appendLog(level, text) })
}

func (a *monitorApp) postCardEvent(card *keyCard, detail string) {
	a.mw.Synchronize(func() {
		a.setCardVisual(card, nil, detail)
	})
}

func (a *monitorApp) applyEvent(ev workerEvent) {
	ts := time.Now().Format("15:04:05")
	switch ev.kind {
	case "status":
		a.connLabel.SetText(ev.text)
		a.appendLog("ok", ts+" "+ev.text)
	case "error":
		a.connLabel.SetText("error")
		a.appendLog("error", ts+" "+ev.text)
	case "log":
		a.appendLog(ev.level, ts+" "+ev.text)
	case "keepalive":
		k := ev.keepalive
		a.keepLabel.SetText(fmt.Sprintf("keepalive: active=%v remaining=%dms", k.Active, k.RemainingMS))
		a.appendLog("ok", fmt.Sprintf("%s keepalive renewed; lease active=%v remaining=%dms", ts, k.Active, k.RemainingMS))
	case "key":
		k := ev.key
		a.appendLog("key", fmt.Sprintf("%s key src=%d(%s) kind=%d(%s) seq=%d devms=%d flags=%d",
			ts, k.Source, shortSource(k.Source), k.Kind, k.KindName, k.EventSequence, k.DeviceMS, k.Flags))
		a.updateKeyCard(k)
	case "telemetry":
		t := ev.telemetry
		a.updateTelemetry(t)
	case "raw":
		// mouse reports can be frequent; log sparingly
	}
}

func shortSource(src uint8) string {
	switch src {
	case 0:
		return "C"
	case 1:
		return "B"
	case 2:
		return "A"
	case 3:
		return "wheel"
	}
	return "?"
}

func (a *monitorApp) updateKeyCard(k *protocol.KeyEvent) {
	card := a.cardBySrc[int(k.Source)]
	if card == nil {
		return
	}
	detail := fmt.Sprintf("%s · kind=%d seq=%d", card.code, k.Kind, k.EventSequence)
	switch k.Kind {
	case 5: // gesture sequence start
		a.setCardVisual(card, boolPtr(true), detail)
	case 1, 2, 4: // click commits and long-press release occur after completion
		a.setCardVisual(card, boolPtr(false), detail)
	case 3: // long-press threshold crossed, still held
		a.setCardVisual(card, boolPtr(true), detail+" held")
	default:
		a.setCardVisual(card, nil, detail)
	}
}

func (a *monitorApp) setCardVisual(card *keyCard, pressed *bool, detail string) {
	var brush walk.Brush
	state := "EVENT"
	fg := walk.RGB(34, 34, 34)
	if pressed != nil && *pressed {
		brush = a.brushPressed
		state = "PRESSED"
		fg = walk.RGB(255, 255, 255)
	} else if pressed != nil {
		brush = a.brushReleased
		state = "RELEASED"
	} else {
		brush = a.brushEvent
	}
	card.frame.SetBackground(brush)
	_ = fg
	card.state.SetText(state)
	card.detail.SetText(detail)
}

func (a *monitorApp) updateTelemetry(t *protocol.TelemetryEvent) {
	d := t.Decoded
	set := func(key, val string) {
		if lbl := a.teleLabels[key]; lbl != nil {
			lbl.SetText(val)
		}
	}
	// dongle-local events (imu, seq 0) carry no wireless data: keep the last
	// real sequence instead of flickering between it and 0 every second
	if t.WirelessSequence != 0 {
		set("wireless", fmt.Sprintf("%d", t.WirelessSequence))
	}
	switch t.EventType {
	case 0x08:
		if v, ok := d["battery_percent"].(int); ok {
			set("battery", fmt.Sprintf("%d%%", v))
		}
		if v, ok := d["battery_charging_raw"].(int); ok {
			set("charging", fmt.Sprintf("%d", v))
		}
	case 0x09:
		if v, ok := d["link_active_raw"].(int); ok {
			set("link", fmt.Sprintf("active=%d", v))
		}
		if v, ok := d["link_quality"].(int); ok {
			set("metric", fmt.Sprintf("%d/4", v))
		}
	case 0x01:
		if v, ok := d["imu_direction_raw"].(int); ok {
			set("imu", fmt.Sprintf("%d", v))
		}
	}
}

func (a *monitorApp) appendLog(level, text string) {
	a.log.AppendText(text + "\r\n")
	a.logLines++
	if a.logLines > 1200 {
		// cheap truncation: clear when the log grows too large
		a.log.SetText("")
		a.logLines = 0
		a.log.AppendText("[log truncated]\r\n")
	}
	if a.autoScroll.Checked() {
		a.log.ScrollToCaret()
	}
}

func boolPtr(b bool) *bool { return &b }
