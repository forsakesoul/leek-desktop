//go:build smoke && !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

func signals(a *app) {
	got := make(chan os.Signal, 1)
	signal.Notify(got, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGHUP)
	go func() {
		for sig := range got {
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
