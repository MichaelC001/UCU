package platform

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	clsidShellWindows     = mustGUID("9ba05972-f6a8-11cf-a442-00a0c90a8f39")
	iidShellWindows       = mustGUID("85cb6900-4d95-11cf-960c-0080c7f4ee85")
	iidWebBrowser2        = mustGUID("d30c1661-cdaf-11d0-8a3e-00c04fc9e26e")
	iidServiceProvider    = mustGUID("6d5140c1-7436-11ce-8034-00aa006009fa")
	sidTopLevelBrowser    = mustGUID("4c96be40-915c-11cf-99d3-00aa004ae837")
	iidShellBrowser       = mustGUID("000214e2-0000-0000-c000-000000000046")
	procPathCreateFromURL = shlwapi.NewProc("PathCreateFromUrlW")
)

const explorerTabClass = "ShellTabWindowClass"

// Windows 11 reports both tab views as visible and on screen. Switching tabs
// moves the selected child to the front of the Z order (2026-12-17).
func activeExplorerTab(h hwnd) hwnd {
	tab, _, _ := procFindWindowExW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(utf16Ptr(explorerTabClass))), 0)
	return hwnd(tab)
}

// explorerMissingSubwindows returns the active tab HWND and any visible WinUI island
// directly under a CabinetWClass window whose elements were not emitted during the
// top-level BuildUpdatedCache walk.
func explorerMissingSubwindows(h, activeTab hwnd, emitted map[hwnd]bool) []hwnd {
	var out []hwnd
	if activeTab != 0 && !emitted[activeTab] {
		out = append(out, activeTab)
	}
	for _, ch := range enumChildren(h) {
		if ch.parent() != h || !ch.visible() || emitted[ch] {
			continue
		}
		if ch.class() != "Microsoft.UI.Content.DesktopChildSiteBridge" {
			continue
		}
		if fr := ch.frame(); fr.Right > fr.Left && fr.Bottom > fr.Top {
			out = append(out, ch)
		}
	}
	return out
}

// Explorer's breadcrumbs use localized display names. The shell supplies the
// actual file URL of each tab, even when the address field has collapsed.
func explorerFolder(h hwnd) (path string) {
	tab := activeExplorerTab(h)
	if tab == 0 {
		return ""
	}
	inApartment(func() {
		var wins *comObject
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellWindows)), 0, 4, // CLSCTX_LOCAL_SERVER
			uintptr(unsafe.Pointer(&iidShellWindows)), uintptr(unsafe.Pointer(&wins)))
		if failed(hr) || wins == nil {
			return
		}
		defer wins.release()
		var count int32
		if failed(wins.call(7, uintptr(unsafe.Pointer(&count)))) { // IShellWindows::get_Count
			return
		}
		for i := int32(0); i < count; i++ {
			var item *comObject
			index := [3]uint64{vtI4, uint64(i)} // VARIANT passed by value on Win64
			if failed(wins.call(8, uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&item)))) || item == nil {
				continue
			}
			path = explorerTabPath(item, h, tab)
			item.release()
			if path != "" {
				return
			}
		}
	})
	if tab != activeExplorerTab(h) {
		return ""
	}
	return path
}

func explorerTabPath(item *comObject, h, active hwnd) string {
	web := item.queryInterface(&iidWebBrowser2)
	if web == nil {
		return ""
	}
	defer web.release()
	var top hwnd
	if failed(web.call(37, uintptr(unsafe.Pointer(&top)))) || top != h { // IWebBrowserApp::get_HWND
		return ""
	}
	svc := item.queryInterface(&iidServiceProvider)
	if svc == nil {
		return ""
	}
	defer svc.release()
	var browser *comObject
	if failed(svc.call(3, uintptr(unsafe.Pointer(&sidTopLevelBrowser)), uintptr(unsafe.Pointer(&iidShellBrowser)),
		uintptr(unsafe.Pointer(&browser)))) || browser == nil {
		return ""
	}
	defer browser.release()
	var tab hwnd
	if failed(browser.call(3, uintptr(unsafe.Pointer(&tab)))) || tab != active { // IOleWindow::GetWindow
		return ""
	}
	var raw unsafe.Pointer
	if failed(web.call(30, uintptr(unsafe.Pointer(&raw)))) { // IWebBrowser::get_LocationURL
		return ""
	}
	defer freeBSTR(uintptr(raw))
	if !strings.HasPrefix(bstrString(raw), "file:") {
		return ""
	}
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	hr, _, _ := procPathCreateFromURL.Call(uintptr(raw), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0)
	if failed(hr) {
		return ""
	}
	return documentPath(windows.UTF16ToString(buf))
}
