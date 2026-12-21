// Package platform is UCU's layer over the operating system: accessibility, window
// capture, input routed to one window, the agent cursor, and the native interface. Each
// system has its own files (cgo and Objective-C on macOS, *_windows.go in pure Go on
// Windows) behind the same functions; the types here are shared.
//
// Coordinates are global: points with the origin at the top left of the main display on
// macOS, physical pixels of the virtual screen on Windows. Element roles use the macOS
// accessibility names ("AXButton"); Windows maps its control types onto them.
package platform

import (
	"errors"
	"slices"
)

// Node is one accessibility element in a snapshot. Frames are global Quartz points.
type Node struct {
	ID        int      `json:"id"`
	Role      string   `json:"role"`
	Sub       string   `json:"sub"`
	Label     string   `json:"label"`
	Value     any      `json:"value"`
	X         float64  `json:"x"`
	Y         float64  `json:"y"`
	W         float64  `json:"w"`
	H         float64  `json:"h"`
	Actions   []string `json:"actions"`
	Depth     int      `json:"depth"`
	Web       bool     `json:"web"`
	TextInput bool     `json:"text_input"`
	Focused   bool     `json:"focused"`
	Selected  bool     `json:"selected"`
	Disabled  bool     `json:"disabled"`
	Menu      bool     `json:"menu"`    // item of an open context or pop-up menu
	Rich      bool     `json:"rich"`    // web rich-text editor (contenteditable), or a page that is one
	Classes   string   `json:"classes"` // of a page's text field, as the page names them
	Choice    bool     `json:"choice"`  // a page's own drop-down list, which takes an option by its typed name
	Min       float64  `json:"min"`     // the range of a page's spinner
	Max       float64  `json:"max"`
	More      int      `json:"more"` // descendants left out by an overview
	Unlisted  int      `json:"unlisted,omitempty"`
	Window    uint32   `json:"window"`
	Key       string   `json:"-"` // on Windows, of a window inside the window: no other one's, however alike
	Folded    []int    `json:"-"` // ids of the elements a listing shows in this one's line
}

// HasAction reports whether the element supports an action ("Press" or "AXPress").
func (n Node) HasAction(name string) bool {
	for _, a := range n.Actions {
		if a == name || "AX"+a == name || a == "AX"+name {
			return true
		}
	}
	return false
}

// Snapshot is a pruned accessibility view of one window.
type Snapshot struct {
	Title      string  `json:"title"`
	Nodes      []Node  `json:"nodes"`
	Truncated  bool    `json:"truncated"`
	Elided     bool    `json:"-"` // element list deliberately left out (unchanged since last time)
	HostWindow uint32  `json:"host_window,omitempty"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	W          float64 `json:"w"`
	H          float64 `json:"h"`
}

// MenuItem is an entry of an app's menu bar.
type MenuItem struct {
	Title     string     `json:"title"`
	Shortcut  string     `json:"shortcut"`
	Disabled  bool       `json:"disabled"`
	Separator bool       `json:"separator"`
	Count     int        `json:"count"` // items in its submenu
	Items     []MenuItem `json:"items"`
}

// ErrMenuDisabled: the item exists but the app reports it disabled.
var ErrMenuDisabled = errors.New("menu item is disabled")

// ErrAtEnd is returned when what is at a point is scrolled as far as it goes already.
var ErrAtEnd = errors.New("it is scrolled to that end already")

// App is a running regular application.
type App struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id"`
	Path     string `json:"path"`
	Active   bool   `json:"active"`
	Hidden   bool   `json:"hidden"`
}

// Window is a WindowServer window in global Quartz points.
type Window struct {
	ID       uint32  `json:"id"`
	Title    string  `json:"title"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	Onscreen bool    `json:"onscreen"`
	Alpha    float64 `json:"alpha"`
	Order    int     `json:"order"` // front-to-back position among all windows
	Owner    uint32  `json:"-"`     // the window it belongs to, where the system tells (DialogWindows)
	Popup    bool    `json:"-"`     // a list of suggestions under a field, which keeps the keys
	PopupOf  uint32  `json:"-"`     // original popup window id when resolved to its host main window
}

// Screen is a display frame in global Quartz points.
type Screen struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Scale float64 `json:"scale"`
}

// AppInfo describes an installed app.
type AppInfo struct {
	BundleID string `json:"bundle_id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Document string `json:"-"` // the folder or document that was named, which this app opens
}

// Box is a rectangle with an element id, in screenshot pixels.
type Box struct {
	ID int `json:"id"`
	X  int `json:"x"`
	Y  int `json:"y"`
	W  int `json:"w"`
	H  int `json:"h"`
}

// DesktopItem is a status item, Dock item or front-app menu title, addressable by id
// with pid 0 and window 0.
type DesktopItem struct {
	ID    int     `json:"id"`
	Kind  string  `json:"kind"` // "status", "dock", "menu" or "notice"
	App   string  `json:"app"`
	Role  string  `json:"role"`
	Label string  `json:"label"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Lit   bool    `json:"-"` // a taskbar button lit for the user's attention, on Windows
}

// Target identifies the window an input gesture is routed to.
// OriginX/OriginY are the window's top-left in global points.
type Target struct {
	Before        func() error // after platform preparation, immediately before delivery
	BeforeRelease func() error // immediately before releasing a mouse drag; falls back to Before
	PID           int
	Window        uint32
	OriginX       float64
	OriginY       float64
}

func (t Target) check() error {
	if t.Before != nil {
		return t.Before()
	}
	return nil
}

func (t Target) checkRelease() error {
	if t.BeforeRelease != nil {
		return t.BeforeRelease()
	}
	return t.check()
}

// RetreatError marks a drag cancellation where the pointer should move back to the drag
// start before releasing the mouse button (avoiding dropping onto a changed target).
type RetreatError struct{ Err error }

func (e RetreatError) Error() string { return e.Err.Error() }
func (e RetreatError) Unwrap() error { return e.Err }

// Retreat wraps err so foreground drag cancellation moves the pointer back to the start
// point before releasing.
func Retreat(err error) error {
	if err == nil {
		return nil
	}
	return RetreatError{Err: err}
}

// IsRetreat reports whether err requests retreating to the drag start before release.
func IsRetreat(err error) bool {
	var r RetreatError
	return errors.As(err, &r)
}

// UnwrapRetreat removes a RetreatError wrapper before returning err to callers.
func UnwrapRetreat(err error) error {
	var r RetreatError
	if errors.As(err, &r) {
		return r.Err
	}
	return err
}

// PathPoint is a point of a press, in global points, At seconds after the button went down.
type PathPoint struct{ X, Y, At float64 }

// KeyStroke is a key code plus the modifier flags that produce a character.
type KeyStroke struct {
	Code  int
	Flags uint64
}

// PromptSpec describes a prompt panel, a banner at the top right of the screen the pointer
// is on. Token names it for DismissPrompt.
type PromptSpec struct {
	Token     string   `json:"token,omitempty"`
	Title     string   `json:"title"`
	Message   string   `json:"message,omitempty"`
	Buttons   []string `json:"buttons"`
	Default   int      `json:"default"`
	Countdown float64  `json:"countdown,omitempty"` // seconds until Default is chosen
	Icon      string   `json:"icon,omitempty"`      // an app bundle path, or an SF Symbol name
	Badge     string   `json:"badge,omitempty"`     // the small icon on its corner: an app bundle path, or "ucu"
	Tint      string   `json:"tint,omitempty"`      // "yellow" for a symbol that warns; otherwise grey
	Row       []int    `json:"row"`                 // the buttons shown, in order
	More      []int    `json:"more,omitempty"`      // the buttons behind "more"
	Danger    []int    `json:"danger,omitempty"`    // buttons drawn as destructive
}

// ChainProc is a process with its environment.
type ChainProc struct {
	PID  int               `json:"pid"`
	Path string            `json:"path"`
	Env  map[string]string `json:"env"`
}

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
	Buttons     []SysButton `json:"buttons"`
	Secure      bool        `json:"secure"`                 // it has a password field
	SecureEmpty bool        `json:"secure_empty,omitempty"` // its password field reports zero characters
	Unread      bool        `json:"unread"`                 // it shows, but did not answer: only PID, Owner and Window are known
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

// TextBox is recognized text with its box in the screenshot's pixels.
type TextBox struct {
	Text string `json:"text"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

// ErrNoAnswer: the app took a request and did not answer in time. It may be carrying it out
// still, as when a press opened a message box, so the request is not made in another way: a
// button was pressed a second time (2026-12-13).
var ErrNoAnswer = errors.New("the app did not answer in time")

// ErrQuiet is what accessibility functions return for such an app.
var ErrQuiet = errors.New("UCU does not use accessibility with this app (it watches for automation): " +
	"read it from the screenshot and act with x,y, type_text and press_key")

// Modifier flags of a key or press, the bits of macOS's CGEventFlags; Windows maps Control,
// Option and Command onto Ctrl, Alt and the Windows key.
const (
	FlagShift   uint64 = 0x00020000
	FlagControl uint64 = 0x00040000
	FlagOption  uint64 = 0x00080000
	FlagCommand uint64 = 0x00100000
	FlagFn      uint64 = 0x00800000
)

// HasPage reports whether a window's elements hold any of a web page: more than the frame
// of one that has yet to load.
func HasPage(nodes []Node) bool {
	return slices.ContainsFunc(nodes, func(n Node) bool { return n.Web && n.Role != "AXWebArea" })
}
