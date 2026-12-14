package daemon

import "ucu/internal/browser"

// tellFront does nothing: on a Mac the extension hears from Chrome which window is in front.
func tellFront(*browser.Hub) {}
