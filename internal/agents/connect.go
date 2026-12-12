package agents

import "time"

// connecting holds the agents Connect is at work on; integrationsMu guards it.
var connecting = map[string]bool{}

// Connect adds ucu to an agent that is installed and does not have it yet. changed is called
// as List has something new to say.
func Connect(id string, changed func()) error {
	integrationsMu.Lock()
	if connecting[id] {
		integrationsMu.Unlock()
		return nil
	}
	connecting[id] = true
	integrationsMu.Unlock()
	changed()
	defer func() {
		integrationsMu.Lock()
		delete(connecting, id)
		integrationsMu.Unlock()
		Look(changed)
	}()
	for _, a := range listHere() {
		if a.ID == id && a.Available && !a.Connected {
			return connectHere(id)
		}
	}
	return nil
}

// Look has List read again.
func Look(changed func()) {
	integrationsMu.Lock()
	integrationsAt = time.Time{}
	integrationsMu.Unlock()
	changed()
}
