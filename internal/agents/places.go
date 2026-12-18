package agents

import (
	"errors"
	"time"
)

// Place is one of several places an agent is installed, or may be.
type Place struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

const (
	placeConnected = "connected"
	placeDisabled  = "disabled" // configured in settings, switched off by the user
	placeMissing   = "missing"  // the agent is there, ucu is not
	placeUnseen    = "unseen"   // a Linux system that was not running whenever UCU looked
)

func (s seat) state() string {
	switch {
	case s.Disabled:
		return placeDisabled
	case s.Connected:
		return placeConnected
	default:
		return placeMissing
	}
}

// withPlaces makes an agent installed here the agent of a computer with Linux systems: it is
// connected once every place that has it is.
func (a Agent) withPlaces(linux []Place) Agent {
	if a.Connected || a.Disabled || a.Available {
		a.Places = append(a.Places, Place{"Windows", seat{Connected: a.Connected, Disabled: a.Disabled}.state()})
	}
	a.Places = append(a.Places, linux...)
	a.Available, a.Connected, a.Disabled = len(a.Places) > 0, len(a.Places) > 0, false
	anyDisabled := false
	allDoneOrDisabled := len(a.Places) > 0
	for _, p := range a.Places {
		a.Connected = a.Connected && p.State == placeConnected
		if p.State == placeDisabled {
			anyDisabled = true
		} else if p.State != placeConnected {
			allDoneOrDisabled = false
		}
	}
	a.Disabled = anyDisabled && allDoneOrDisabled
	return a
}

// Guarded by integrationsMu.
var (
	connecting    = map[string]bool{}
	connectFailed = map[string]bool{}
)

// Connect adds ucu to an agent wherever it is installed and ucu is not yet there. changed is
// called as List has something new to say.
func Connect(id string, changed func()) (err error) {
	integrationsMu.Lock()
	if connecting[id] {
		integrationsMu.Unlock()
		return nil
	}
	connecting[id] = true
	delete(connectFailed, id)
	integrationsMu.Unlock()
	changed()
	defer func() {
		integrationsMu.Lock()
		delete(connecting, id)
		if err != nil {
			connectFailed[id] = true
		}
		integrationsAt = time.Time{}
		integrationsMu.Unlock()
		changed()
	}()
	for _, a := range listHere() {
		if a.ID == id && a.Available && !a.Connected && !a.Disabled {
			err = connectHere(id)
		}
	}
	return errors.Join(err, connectElsewhere(id))
}

// Look reads again what List only knows from the last time, which can take seconds.
func Look(changed func()) {
	lookElsewhere()
	integrationsMu.Lock()
	integrationsAt = time.Time{}
	integrationsMu.Unlock()
	changed()
}
