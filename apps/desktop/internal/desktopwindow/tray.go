package desktopwindow

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/apps/desktop/internal/nativeaudio"
	desktopassets "uniclog.io/sonoryx/assets/desktop"
	"uniclog.io/sonoryx/sdk"
)

func (c *Controller) installTray(app *application.App, client *sdk.Client, service windowService, icon []byte) {
	menu := app.NewMenu()
	menu.Add("Открыть").OnClick(func(*application.Context) {
		c.Show()
	})
	menu.AddSeparator()
	microphone := menu.Add("Выключить микрофон")
	speaker := menu.Add("Заглушить динамик")
	var screen *application.MenuItem
	if screenEnabled {
		screen = menu.Add("Демонстрация экрана")
	}
	var hasCapture atomic.Bool
	refreshCapture := func() {
		devices, err := nativeaudio.ListDevices()
		hasCapture.Store(err == nil && len(devices.Capture) > 0)
	}
	refreshCapture()
	var menuSync sync.Mutex
	syncMenu := func() {
		menuSync.Lock()
		defer menuSync.Unlock()
		syncTrayMenu(client, hasCapture.Load(), microphone, speaker, screen)
	}
	syncMenu()
	microphone.OnClick(func(*application.Context) {
		refreshCapture()
		view := client.State()
		if hasCapture.Load() && view.Audio.CaptureAvailable {
			service.SetMuted(!view.Audio.Muted)
		}
		syncMenu()
	})
	speaker.OnClick(func(*application.Context) {
		view := client.State()
		if err := service.SetDeafened(!view.Audio.Deafened); err != nil {
			log.Printf("tray deafen failed: %v", err)
		}
		syncMenu()
	})
	if screen != nil {
		screen.OnClick(func(*application.Context) {
			view := client.State()
			if !screenShareReady(view) {
				syncMenu()
				return
			}
			if !screenShareActive(view) {
				c.Show()
			}
			app.Event.Emit("tray-screen-share", true)
		})
	}
	app.Event.On("client-state-changed", func(*application.CustomEvent) {
		syncMenu()
	})
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if c.quitting.Load() {
				return
			}
			refreshCapture()
			syncMenu()
		}
	}()
	menu.AddSeparator()
	menu.Add("Выход").OnClick(func(*application.Context) {
		c.quitting.Store(true)
		app.Quit()
	})

	tray := app.SystemTray.New()
	if runtime.GOOS == "windows" {
		tray.SetIcon(desktopassets.TrayIconDark).SetDarkModeIcon(desktopassets.TrayIconLight)
	} else {
		tray.SetIcon(icon)
	}
	tray.SetTooltip("Sonoryx")
	tray.SetMenu(menu)
	tray.OnClick(func() { c.Show() })
}

func syncTrayMenu(client *sdk.Client, hasCapture bool, microphone, speaker, screen *application.MenuItem) {
	view := client.State()
	if hasCapture && view.Audio.CaptureAvailable {
		microphone.SetEnabled(true)
		if view.Audio.Muted {
			microphone.SetLabel("Включить микрофон")
		} else {
			microphone.SetLabel("Выключить микрофон")
		}
	} else {
		microphone.SetLabel("Нет микрофона")
		microphone.SetEnabled(false)
	}
	if view.Audio.Deafened {
		speaker.SetLabel("Включить динамик")
	} else {
		speaker.SetLabel("Заглушить динамик")
	}
	if screen == nil {
		return
	}
	if !screenShareReady(view) {
		screen.SetLabel("Демонстрация экрана")
		screen.SetEnabled(false)
		return
	}
	screen.SetEnabled(true)
	if screenShareActive(view) {
		screen.SetLabel("Завершить демонстрацию")
	} else {
		screen.SetLabel("Демонстрация экрана")
	}
}

func screenShareReady(view sdk.State) bool {
	return view.Status == sdk.StatusConnected && view.ChannelID != 0
}

func screenShareActive(view sdk.State) bool {
	for _, stream := range view.ScreenStreams {
		if stream.OwnerSessionID == view.SessionID {
			return true
		}
	}
	return false
}
