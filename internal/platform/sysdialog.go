package platform

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
)

// SysButton is a button of a system dialog.
type SysButton struct {
	Title   string  `json:"title"`
	Enabled bool    `json:"enabled"`
	X, Y    float64 // global points, for a hosted dialog
}

// SysDialog is a dialog macOS itself shows.
type SysDialog struct {
	PID     int         `json:"pid"`
	Owner   string      `json:"owner"`
	Window  uint32      `json:"window"`
	Shots   []SysShot   `json:"shots"` // windows that may show it, closest first; empty when none fits
	Texts   []string    `json:"texts"`
	Buttons []SysButton `json:"buttons"`
	Secure  bool        `json:"secure"` // it has a password field
	X       float64     `json:"x"`
	Y       float64     `json:"y"`
	W       float64     `json:"w"`
	H       float64     `json:"h"`

	// Hosted: it shows no elements, so it is read from its picture and answered with real
	// input. FieldX, FieldY is its password field, in global points.
	Hosted         bool `json:"hosted"`
	FieldX, FieldY float64
}

// SysShot is a window that may show a dialog: its own, or the larger one that shows it.
type SysShot struct {
	Window uint32  `json:"window"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
}

// SystemDialogs lists the dialogs on screen owned by the named processes.
func SystemDialogs(owners []string) []SysDialog {
	b, _ := json.Marshal(owners)
	c, free := cstr(string(b))
	defer free()
	var out []SysDialog
	_ = decode(C.ucu_system_dialogs(c), &out)
	return out
}

// SystemDialogShots lists the windows that may show a dialog now, from the window list
// alone.
func SystemDialogShots(window uint32) []SysShot {
	var out []SysShot
	_ = decode(C.ucu_system_dialog_shots(C.uint32_t(window)), &out)
	return out
}

// PressSystemDialog presses a button of a system dialog by its exact title.
func PressSystemDialog(d SysDialog, title string) error {
	c, free := cstr(title)
	defer free()
	if C.ucu_system_dialog_press(C.int(d.PID), C.uint32_t(d.Window), c) == 0 {
		return errors.New("the dialog ignored the press")
	}
	return nil
}

// FillSystemDialog writes a password into a system dialog's password field.
func FillSystemDialog(d SysDialog, secret string) error {
	c, free := cstr(secret)
	defer free()
	if C.ucu_system_dialog_fill(C.int(d.PID), C.uint32_t(d.Window), c) == 0 {
		return errors.New("the dialog has no password field that takes it")
	}
	return nil
}
