//go:build smoke

// The smoke build can be driven by mygo-automation, and breaks the network
// as LEEK_NET says: "nosina" hangs Sina, "flap" does every other 20
// seconds, "off" refuses everything and "drop" does after 15 seconds. SIGUSR1 closes the main window, which
// automation cannot, SIGUSR2 narrows it and SIGHUP does what the
// hide shortcut does; Windows has none of these. LEEK_SHOTS=dir pictures
// the windows and the settings into dir, then quits. LEEK_THEME=light or dark overrides the system's.
// LEEK_ISSUER=http://127.0.0.1:port has an account service of this computer
// to sign in to, and LEEK_BROWSER names a program to open its address with.
// Build with -tags smoke.
package app

import (
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/egoist/mygo/ui"
)

var loopbackIssuer = regexp.MustCompile(`^http://127\.0\.0\.1:\d{1,5}$`)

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
	// Only a service of this computer, to try the account against.
	if issuer := os.Getenv("LEEK_ISSUER"); loopbackIssuer.MatchString(issuer) {
		accountIssuer = issuer
	}
	// Stands in for the browser, and is given the address.
	if program := os.Getenv("LEEK_BROWSER"); program != "" {
		openBrowser = func(address string) error {
			cmd := exec.Command(program, address)
			if err := cmd.Start(); err != nil {
				return errors.New("no browser")
			}
			go cmd.Wait()
			return nil
		}
	}
	// A rehearsal feeds its own build; no other trial run asks for updates.
	if os.Getenv("LEEK_UPDATES") == "" {
		updateFinder = nil
	}
	if mode := os.Getenv("LEEK_THEME"); mode != "" {
		both := themes
		themes = func(name string) (*ui.Theme, *ui.Theme) {
			light, dark := both(name)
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
	onMain(func() {
		a.open()
		// The built-in display, where there is one, pictures at two pixels a point.
		for _, d := range mygo.Screen.Displays() {
			if d.Internal {
				a.window.SetPosition(d.WorkArea.X+40, d.WorkArea.Y+40)
			}
		}
		a.togglePanel()
	})
	time.Sleep(12 * time.Second) // for the quotes, if any come
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatal(err)
	}
	capture := func(name string, w *mygo.Window) {
		if w == nil {
			return // nothing is pinned in this run
		}
		png, err := w.CapturePage()
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name+".png"), png, 0o600)
		}
		if err != nil {
			log.Fatal(name, ": ", err)
		}
	}
	var main, panel, float *mygo.Window
	onMain(func() { main, panel, float = a.window, a.panel, a.float })
	capture("main", main)
	capture("panel", panel)
	capture("float", float)
	onMain(func() { a.openSettings(); a.wake() })
	time.Sleep(2 * time.Second) // for the dialog to have faded in
	capture("settings", main)
	mygo.App.Quit()
}
