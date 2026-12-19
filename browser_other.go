//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"time"
)

func openBrowser(link string) error {
	launcher := "xdg-open"
	if runtime.GOOS == "darwin" {
		launcher = "open"
	}
	cmd := exec.Command(launcher, link)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Desktop launchers can start successfully but immediately reject the
	// request (e.g. no graphical session). Some stay alive with the browser.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(time.Second):
		return nil
	}
}
