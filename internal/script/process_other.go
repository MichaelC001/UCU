//go:build !windows

package script

import "os/exec"

func hide(*exec.Cmd) {}

func tie(*exec.Cmd) error { return nil }
