//go:build smoke

// The smoke build can be driven by mygo-automation, and breaks the network
// as LEEK_NET says: "nosina" hangs Sina, "flap" does every other 20
// seconds, "off" refuses everything and "drop" does after 15 seconds. SIGUSR1 closes the main window, which
// automation cannot, SIGUSR2 narrows it and SIGHUP does what the
// hide shortcut does; Windows has none of these. LEEK_SHOTS=dir pictures
// the main window and the panel into dir, then quits. LEEK_THEME=light or dark overrides the system's.
// Build with -tags smoke.
package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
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
		signals(a)
		if dir := os.Getenv("LEEK_SHOTS"); dir != "" {
			go shoot(a, dir)
		}
	}
	onNotify = func(title, body string, err error) { log.Print("notify ", title, " | ", body, " | ", err) }
	transport = broken{transport, os.Getenv("LEEK_NET"), time.Now()}
}

func shoot(a *app, dir string) {
	onMain := func(f func()) {
		done := make(chan struct{})
		mygo.RunOnMain(func() { f(); close(done) })
		<-done
	}
	time.Sleep(3 * time.Second)
	onMain(func() { a.open(); a.toggle() })
	time.Sleep(12 * time.Second) // for the quotes, if any come
	windows := map[string]*mygo.Window{}
	onMain(func() { windows["main"], windows["panel"] = a.window, a.panel })
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatal(err)
	}
	for name, w := range windows {
		png, err := w.CapturePage()
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name+".png"), png, 0o600)
		}
		if err != nil {
			log.Fatal(name, ": ", err)
		}
	}
	mygo.App.Quit()
}
