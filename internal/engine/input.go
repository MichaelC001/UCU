package engine

import (
	"errors"
	"fmt"
	"math"

	"ucu/internal/platform"
)

// inputTarget binds the resolved window to the grant for this call. A system dialog
// and desktop actions have their own grants, and bind ended directly.
var targetFor = resolveTarget

func (e *Engine) inputTarget(app, window string) (target, error) {
	t, err := targetFor(app, window)
	if err != nil {
		return t, err
	}
	return e.bindInput(t), nil
}

func (e *Engine) bindInput(t target) target {
	id := appKey(t.app)
	t.ended = func() error {
		if u := e.using.Load(); u != nil && u.id != id {
			return errors.New("the target is no longer the approved app")
		}
		return e.ended()
	}
	if p := e.prog; p != nil && p.keyField != nil {
		f := p.keyField
		if f.t.key() != t.key() {
			t.ended = func() error { return errors.New("the input field belongs to a different window") }
		}
		t.field = f.n
	}
	return t
}

// blocked is a reason that came of the keys sent before: they closed the window, or opened
// another over it.
type blocked struct{ error }

func (b blocked) Unwrap() error { return b.error }

type delivery struct {
	key, front bool
	route      *int
	text       bool
	code       int
	point      *[2]float64
	node       *platform.Node
}

// beforeSend is the last gate before an input starts. Focus changes and questions
// must finish first. Never interrupt the corresponding key or button release.
func (t target) beforeSend(d delivery) error {
	for again := 0; ; again++ {
		if err := t.checkSend(d); err != errOtherButton || again == 2 {
			return err
		}
	}
}

func (t target) checkSend(d delivery) error {
	pid, wid := t.app.PID, t.win.ID
	if d.key {
		d.node = t.field
		if err := platform.KeysLand(pid, wid); err != nil {
			return blocked{err}
		}
		if err := t.presses.prepare(d.code); err != nil {
			return err
		}
		if d.route != nil && wid != 0 {
			// Preparation can itself wake a control after the focus wait.
			if t.ended != nil {
				if err := t.ended(); err != nil {
					return err
				}
			}
			to, err := prepareKey(pid, d.text)
			if err != nil {
				return err
			}
			*d.route = to
		}
	}
	if wid != 0 && t.ended != nil {
		if !windowOwned(pid, wid) {
			return blocked{errors.New("the window is gone or belongs to another app")}
		}
		if err := t.reached(d.node); err != nil {
			return blocked{err}
		}
	}
	if d.key {
		if t.others != nil {
			if to := keysTo(pid, t.windowOf(t.field)); to != 0 && (t.others[to] || ownWindow(pid, to)) {
				return blocked{fmt.Errorf("the keys of %s go to its window %d now", t.app.Name, to)}
			}
		}
		if t.stays != nil {
			if err := t.stays(); err != nil {
				return err
			}
		} else if t.field != nil {
			if err := t.presses.inField(axField{t, t.field}); err != nil {
				return err
			}
		}
		if t.stays == nil || pressesButton(d.code) {
			if err := t.presses.verify(d.code); err != nil {
				return err
			}
		}
		if d.front && (interrupted() || platform.KeysKept() != 0 || !keyboardStays(pid, wid)) {
			return errLeft
		}
	}
	if p := d.point; p != nil {
		if interrupted() {
			return errLeft
		}
		if !frontTakes(t, p[0], p[1]) {
			if keyboardStays(pid, wid) {
				return errCovered
			}
			return errLeft
		}
		x, y := pointerNow()
		if math.Hypot(x-p[0], y-p[1]) >= 8 { // less is a touch of the desk
			return errLeft
		}
	}
	if !d.key {
		for _, s := range t.spots {
			if err := s.check(t); err != nil {
				return err
			}
		}
	}
	if t.ended != nil {
		if err := t.ended(); err != nil {
			return err
		}
	}
	if d.key && edits(d.code) {
		noteEdit(pid)
	}
	return nil
}

// Whether the window takes input; variables for tests.
var (
	windowOwned = platform.WindowOf
	inputGets   = platform.InputReaches
	prepareKey  = platform.PrepareKey
)

// Where an app's keys go, of its windows; variables for tests. A dialog or panel that came
// over the window may take them, another document may not.
var (
	keysTo    = func(pid int, wid uint32) uint32 { return platform.AXKeysTo(pid, wid, false) }
	ownWindow = platform.StandsAlone
)

func (t target) keyRoute(code int, text bool) (int, error) {
	to := t.app.PID
	err := t.beforeSend(delivery{key: true, code: code, route: &to, text: text})
	return to, err
}

func (t target) beforeKey(code int, front bool) error {
	return t.beforeSend(delivery{key: true, code: code, front: front})
}
func (t target) beforeAction(n *platform.Node) error { return t.beforeSend(delivery{node: n}) }
func (t target) beforePoint(x, y float64) error {
	return t.beforeSend(delivery{point: &[2]float64{x, y}})
}

// receives is whether keys still go into the field. An app that does not tell of its focus gets
// text all the same, as it always has, but no password (keepsKeys).
func (f axField) receives() (destination, error) {
	n, err := fieldNow(f.t, f.n)
	if err != nil || n.Role != f.n.Role || secret(n) != secret(f.n) {
		return elsewhere, errors.New("the intended field is gone or changed")
	}
	where, at := f.look(n)
	switch {
	case where == elsewhere:
		return where, fmt.Errorf("the keyboard focus is in %s, not in the intended field", describe(at, f.t, 0, 0))
	case where == untold && secret(n), !platform.KeysIn(f.t.app.PID, f.t.win.ID, n.ID):
		return where, errors.New("could not confirm the keyboard focus in the intended field")
	}
	return where, nil
}
