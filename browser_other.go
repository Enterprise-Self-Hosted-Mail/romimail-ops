//go:build !windows

package main

import (
	"os/exec"
	"runtime"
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
	go func() { _ = cmd.Wait() }()
	return nil
}
