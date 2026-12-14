package platform

// Qt 5.15 dispatches joined surrogates to its focus object. Posting WM_SETFOCUS
// repaired WeChat's Qt focus without changing native focus. Posting WM_ACTIVATE
// instead brought WeChat to the foreground and diverted typing (2026-12-13).
func queueQtEmojiFocus(h hwnd) func() {
	const setFocus, killFocus = 0x0007, 0x0008
	_, tid := h.pidTID()
	info, ok := threadInfo(tid)
	if !ok || info.hwndFocus != 0 || foregroundWindow().rootOwner() == h.rootOwner() {
		return nil
	}
	if !postMessage(h, setFocus, 0, 0) {
		return nil
	}
	flush(h, 4) // Qt queues the focus object update while handling WM_SETFOCUS.
	return func() {
		info, ok := threadInfo(tid)
		if ok && info.hwndFocus == 0 && foregroundWindow().rootOwner() != h.rootOwner() &&
			postMessage(h, killFocus, 0, 0) {
			flush(h, 4)
		}
	}
}
