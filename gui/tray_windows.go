// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	_ "embed"

	"github.com/energye/systray"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed build/windows/icon.ico
var trayIcon []byte

func (a *App) startTray() {
	onReady := func() {
		if len(trayIcon) > 0 {
			systray.SetIcon(trayIcon)
		}
		systray.SetTitle("ezbx")
		systray.SetTooltip("ezbx Desktop")

		showItem := systray.AddMenuItem("Show ezbx", "Restore the ezbx window")
		systray.AddSeparator()
		quitItem := systray.AddMenuItem("Quit ezbx", "Stop background bridge sidecars and exit")

		restore := func() {
			wailsRuntime.WindowUnminimise(a.ctx)
			wailsRuntime.WindowShow(a.ctx)
		}
		systray.SetOnClick(func(menu systray.IMenu) { restore() })
		showItem.Click(restore)
		quitItem.Click(func() {
			a.stopTray()
			wailsRuntime.Quit(a.ctx)
		})
	}

	start, end := systray.RunWithExternalLoop(onReady, func() {})
	a.mu.Lock()
	a.trayStop = end
	a.mu.Unlock()
	start()
}

func (a *App) stopTray() {
	a.mu.Lock()
	end := a.trayStop
	a.trayStop = nil
	a.mu.Unlock()
	if end != nil {
		systray.Quit()
		end()
	}
}
