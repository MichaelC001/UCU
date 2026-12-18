package platform

// ExtensionView is the single browser extension row shown in the main window.
// State and Button are already localized; Action is the choice returned to the daemon.
type ExtensionView struct {
	State  string `json:"state"`
	Button string `json:"button"`
	Action string `json:"action"`
}
