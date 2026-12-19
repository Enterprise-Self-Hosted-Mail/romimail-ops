//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserLauncherReportsImmediateFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, name := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 3\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := openBrowser("https://example.invalid/"); err == nil {
		t.Fatal("a failed launcher must allow manual authorization")
	}
}
