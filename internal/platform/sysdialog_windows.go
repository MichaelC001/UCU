package platform

import (
	"errors"
	"slices"
	"strings"
)

// Windows' own dialogs: the credential prompt ("Windows Security"), which programs open to
// ask for the user's password or another account's. An administrator prompt is on the
// secure desktop, which no program can read or answer; ScreenLocked tells of it.

// SystemDialogOwners are the system processes whose dialogs ask the user something.
var SystemDialogOwners = []string{"CredentialUIBroker"}

// credentialHost is the program of the credential prompt, as apps are named.
const credentialHost = "credentialuibroker.exe"

// The credential prompt's elements, by their automation ids (Windows 11 23H2, 2026-12-12).
const (
	credOK     = "OkButton"
	credCancel = "CancelButton"
)

// SystemDialogs lists the dialogs on screen owned by the named processes.
func SystemDialogs(owners []string) []SysDialog {
	var out []SysDialog
	for _, h := range enumWindows() {
		if !h.visible() || h.cloaked() || h.title() == "" {
			continue
		}
		name := processPath(h.pid())
		name = name[strings.LastIndexByte(name, '\\')+1:]
		if i := slices.IndexFunc(owners, func(o string) bool { return strings.EqualFold(o+".exe", name) }); i >= 0 {
			if d, ok := readSystemDialog(h, owners[i]); ok {
				out = append(out, d)
			}
		}
	}
	return out
}

// readSystemDialog reads a prompt; ok is false while it has no buttons yet.
func readSystemDialog(h hwnd, owner string) (d SysDialog, ok bool) {
	f := h.frame()
	d = SysDialog{PID: h.pid(), Owner: owner, Window: uint32(h), Shots: SystemDialogShots(uint32(h)),
		X: float64(f.Left), Y: float64(f.Top), W: float64(f.Right - f.Left), H: float64(f.Bottom - f.Top)}
	var fields []uiaProps
	var texts []string
	var submit string
	eachDialogElement(h, func(_ *comObject, p uiaProps) bool {
		switch {
		case p.controlType == ctEdit && p.password:
			d.Secure = true
			fields = append(fields, p)
		case p.controlType == ctEdit:
			fields = append(fields, p)
		case p.controlType == ctButton && (p.auto == credOK || p.auto == credCancel):
			d.Buttons = append(d.Buttons, SysButton{Title: p.name, Enabled: p.enabled})
			if p.auto == credOK {
				submit = p.name
			}
		case p.controlType == ctText && p.auto != "WindowLogo" && p.name != h.title():
			texts = append(texts, p.name)
		}
		return true
	})
	empty := false
	for _, p := range fields { // a field's label is a text of its own: the account goes with it, the password's says nothing
		texts = slices.DeleteFunc(texts, func(t string) bool { return t == p.name })
		if !p.password {
			empty = empty || p.value == ""
			if p.value != "" {
				texts = append(texts, p.name+": "+p.value)
			}
		}
	}
	d.Texts = append([]string{h.title()}, texts...)
	if empty { // it wants an account name too, which an answer does not carry: only refusing is left
		d.Buttons = slices.DeleteFunc(d.Buttons, func(b SysButton) bool { return b.Title == submit })
	}
	return d, len(d.Buttons) > 0
}

// eachDialogElement calls f with a prompt's elements until it returns false.
func eachDialogElement(h hwnd, f func(el *comObject, p uiaProps) bool) {
	c, err := automation()
	if err != nil {
		return
	}
	el, err := c.fromWindow(h)
	if err != nil {
		return
	}
	defer el.release()
	root, err := c.cache(el, c.subtree)
	if err != nil {
		return
	}
	defer root.release()
	var visit func(el *comObject) bool
	visit = func(el *comObject) bool {
		if !f(el, readProps(el)) {
			return false
		}
		goOn := true
		for _, child := range cachedChildren(el) {
			goOn = goOn && visit(child)
			child.release()
		}
		return goOn
	}
	visit(root)
}

// SystemDialogShots lists the windows that may show a dialog now: its own.
func SystemDialogShots(window uint32) []SysShot {
	f := hwnd(window).frame()
	if f.Right <= f.Left {
		return nil
	}
	// The picture is asked for at twice this size, as the Mac counts points; these are pixels.
	return []SysShot{{Window: window, W: float64(f.Right-f.Left) / 2, H: float64(f.Bottom-f.Top) / 2}}
}

// PressSystemDialog presses a button of a system dialog by its exact title.
func PressSystemDialog(d SysDialog, title string) error {
	err := errors.New("the dialog has no such button")
	eachDialogElement(hwnd(d.Window), func(el *comObject, p uiaProps) bool {
		if p.controlType != ctButton || p.name != title || (p.auto != credOK && p.auto != credCancel) {
			return true
		}
		err = invoke(el)
		return false
	})
	return err
}

// FillSystemDialog writes a password into a system dialog's password field.
func FillSystemDialog(d SysDialog, secret string) error {
	err := errors.New("the dialog has no password field that takes it")
	eachDialogElement(hwnd(d.Window), func(el *comObject, p uiaProps) bool {
		if !p.password {
			return true
		}
		err = setValue(el, secret)
		return false
	})
	return err
}

// WatchDialogInput is a no-op on Windows (Windows credential prompts have no Always Allow).
func WatchDialogInput(int, uint32) (touched func() bool, ok bool, stop func()) {
	return func() bool { return false }, false, func() {}
}
