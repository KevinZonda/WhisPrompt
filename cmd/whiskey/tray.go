package main

// System tray UI: hidden window hosting a NotifyIcon with context menu.
// Runs the walk message loop on the main goroutine; the device loop lives
// in a worker goroutine and reports status through a channel.

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"

	"github.com/lxn/walk"
	"github.com/lxn/walk/declarative"
)

type trayUI struct {
	mw       *walk.MainWindow
	ni       *walk.NotifyIcon
	paused   *atomic.Bool
	statusCh <-chan string
	stopCh   chan<- struct{}
	cfgPath  string
}

func loadTrayIcon() walk.Image {
	exe, err := os.Executable()
	if err == nil {
		if icon, err := walk.NewIconExtractedFromFile(exe, 0, 16); err == nil {
			return icon
		}
	}
	return walk.IconApplication()
}

func (t *trayUI) updateTooltip() {
	state := "running"
	if t.paused.Load() {
		state = "PAUSED"
	}
	_ = t.ni.SetToolTip("whiskey — DG-01 remap " + state)
}

func runTray(paused *atomic.Bool, statusCh <-chan string, stopCh chan struct{}, debugCh chan<- struct{}, cfgPath string) {
	t := &trayUI{paused: paused, statusCh: statusCh, stopCh: stopCh, cfgPath: cfgPath}

	var pauseAction, openCfgAction, quitAction *walk.Action

	err := declarative.MainWindow{
		AssignTo: &t.mw,
		Title:    "whiskey",
		Visible:  false,
	}.Create()
	if err != nil {
		logf("tray window: %v (falling back to headless)", err)
		headlessWait(stopCh)
		return
	}

	icon := loadTrayIcon()
	ni, err := walk.NewNotifyIcon(t.mw)
	if err != nil {
		logf("notify icon: %v (falling back to headless)", err)
		headlessWait(stopCh)
		return
	}
	t.ni = ni
	defer ni.Dispose()
	if icon != nil {
		_ = ni.SetIcon(icon)
	}

	pauseAction = walk.NewAction()
	pauseAction.SetText("Pause mapping")
	pauseAction.Triggered().Attach(func() {
		if paused.Load() {
			paused.Store(false)
			pauseAction.SetText("Pause mapping")
		} else {
			paused.Store(true)
			pauseAction.SetText("Resume mapping")
		}
		t.updateTooltip()
	})

	settingsAction := walk.NewAction()
	settingsAction.SetText("Settings...")
	settingsAction.Triggered().Attach(func() {
		openSettings(cfgPath)
	})

	openCfgAction = walk.NewAction()
	openCfgAction.SetText("Open config")
	openCfgAction.Triggered().Attach(func() {
		abs, err := filepath.Abs(cfgPath)
		if err != nil {
			abs = cfgPath
		}
		_ = exec.Command("notepad.exe", abs).Start()
	})

	quitAction = walk.NewAction()
	quitAction.SetText("Exit")
	quitAction.Triggered().Attach(func() {
		close(stopCh)
		t.mw.Synchronize(func() { walk.App().Exit(0) })
	})

	debugAction := walk.NewAction()
	debugAction.SetText("Open whismon (debug)")
	debugAction.Triggered().Attach(func() {
		select {
		case debugCh <- struct{}{}:
		default: // handoff already pending
		}
	})

	menu := ni.ContextMenu()
	menu.Actions().Add(settingsAction)
	menu.Actions().Add(pauseAction)
	menu.Actions().Add(debugAction)
	menu.Actions().Add(openCfgAction)
	menu.Actions().Add(walk.NewSeparatorAction())
	menu.Actions().Add(quitAction)

	t.updateTooltip()
	if err := ni.SetVisible(true); err != nil {
		logf("tray visible: %v", err)
	}
	_ = ni.ShowInfo("whiskey", "DG-01 remap client running")

	// status pump: worker messages -> tooltip
	go func() {
		for msg := range statusCh {
			m := msg
			t.mw.Synchronize(func() {
				state := "running"
				if paused.Load() {
					state = "PAUSED"
				}
				_ = ni.SetToolTip("whiskey — " + state + " | " + m)
			})
		}
	}()

	t.mw.Run()
}

func headlessWait(stopCh <-chan struct{}) {
	<-stopCh
	os.Exit(0)
}
