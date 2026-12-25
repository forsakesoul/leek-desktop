//go:build smoke

// The smoke build can be driven by mygo-automation, and breaks the network
// as LEEK_NET says: "nosina" hangs Sina, "flap" does every other 20
// seconds, "off" refuses everything and "drop" does after 15 seconds. SIGUSR1 closes the main window, which
// automation cannot, SIGUSR2 narrows it and SIGHUP does what the
// hide shortcut does. LEEK_THEME=light or dark overrides the system's.
// Build with -tags smoke.
package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/egoist/mygo/ui"
)

type broken struct {
	http.RoundTripper
	mode  string
	start time.Time
}

func (t broken) RoundTrip(r *http.Request) (*http.Response, error) {
	sina := r.URL.Host == "hq.sinajs.cn"
	since := time.Since(t.start).Round(time.Second)
	switch {
	case t.mode == "off" || t.mode == "drop" && since >= 15*time.Second:
		log.Print(since, " refused ", r.URL.Host)
		return nil, errors.New("network is down")
	case sina && (t.mode == "nosina" || t.mode == "flap" && int(since.Seconds())/20%2 == 1):
		<-r.Context().Done()
		log.Print(since, " sina hung")
		return nil, r.Context().Err()
	}
	res, err := t.RoundTripper.RoundTrip(r)
	log.Print(since, " asked ", r.URL.Host, " ", err)
	return res, err
}

func init() {
	focusable = false
	if mode := os.Getenv("LEEK_THEME"); mode != "" {
		both := themes
		themes = func() (*ui.Theme, *ui.Theme) {
			light, dark := both()
			if mode == "dark" {
				return dark, dark
			}
			return light, light
		}
	}
	onReady = func(a *app) {
		// A trial run never reads the settings of whoever runs it.
		a.settingsPath = os.Getenv("LEEK_SETTINGS")
		closing := make(chan os.Signal, 1)
		signal.Notify(closing, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGHUP) // not on Windows
		go func() {
			for sig := range closing {
				a.onMain(func() {
					switch {
					case sig == syscall.SIGHUP:
						a.toggleHidden()
					case a.window == nil:
					case sig == syscall.SIGUSR2:
						a.window.SetSize(620, 520)
					default:
						a.window.Close()
					}
				})
			}
		}()
	}
	onNotify = func(title, body string, err error) { log.Print("notify ", title, " | ", body, " | ", err) }
	transport = broken{transport, os.Getenv("LEEK_NET"), time.Now()}
}
