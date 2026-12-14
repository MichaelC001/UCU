package platform

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"
	"unsafe"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"
)

// The pictures of the Windows interface: the tray icon (status.m's), apps' icons, and
// symbols in place of the SF Symbols the macOS side names.

// trayIconPNG is the agent cursor's arrowhead, outlined and lightly filled, or a pause sign
// while paused; a dot at its top right says a newer version is ready. Black on
// transparent: Windows shows it white on a dark taskbar. 32 pixels for 18 points of
// status.m's drawing.
func trayIconPNG(paused, update bool) []byte {
	const side = 32
	unit := 18.0 / side // a pixel, in the drawing's points
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	edge := func(d float64) float64 { return clamp(0.5-d/unit, 0, 1) }
	for y := range side {
		for x := range side {
			p := vec{(float64(x) + 0.5) * unit, (float64(y) + 0.5) * unit}
			var a float64
			if paused { // pause.circle: a ring and two bars
				r := math.Hypot(p.x-9, p.y-9)
				a = edge(math.Abs(r-7.25) - 0.75)
				for _, bx := range []float64{7.1, 10.9} {
					a = math.Max(a, edge(math.Max(math.Abs(p.x-bx)-0.8, math.Abs(p.y-9)-3)))
				}
			} else {
				d := arrowDistance(vec{(p.x - 2.6) / 0.92, (p.y - 2.6) / 0.92}) * 0.92
				line := edge(math.Abs(d) - 0.75)
				a = line + 0.3*edge(d)*(1-line)
			}
			if update {
				r := math.Hypot(p.x-15, p.y-3)
				a *= 1 - edge(r-3.75)
				a = math.Max(a, edge(r-2.5))
			}
			img.SetNRGBA(x, y, color.NRGBA{A: uint8(math.Round(a * 255))})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// thingIcon shows an app's icon (an executable's path) or a symbol, side points square.
func thingIcon(icon string, side float32) {
	box := s.Of(s.Width(side), s.Height(side), s.NoShrink(true))
	if isPath(icon) {
		if bmp := appIcon(icon); bmp != nil {
			ui.Image(bmp).Style(box)
			return
		}
		icon = "app"
	}
	symbol(icon, side, s.Palette.TextMuted).Style(box)
}

// isPath tells an executable's path from a symbol's name.
func isPath(icon string) bool { return strings.ContainsAny(icon, `\/`) }

// symbols are the glyphs of Windows' icon font for the SF Symbols the daemon names.
var symbols = map[string]rune{
	"globe":                         0xE774, // Globe
	"display":                       0xE7F4, // TVMonitor
	"exclamationmark.triangle.fill": 0xE7BA, // Warning
	"creditcard.fill":               0xE8C7, // PaymentCard
	"key":                           0xE8D7, // Permissions
	"hand.raised":                   0xEA18, // Shield
	"app":                           0xE737, // Favicon (a window)
	"ellipsis":                      0xE712, // More
	"pause.circle":                  0xE769, // Pause
	"list.bullet":                   0xE8FD, // BulletedList
	"checkmark":                     0xE73E, // CheckMark
	"checkmark.circle.fill":         0xEC61, // CompletedSolid
	"circle":                        0xEA3A, // CircleRing
	"plus":                          0xE710, // Add
	"minus":                         0xE738, // Remove
}

// iconFont is Windows 11's icon font, else Windows 10's, which has the same glyphs.
var iconFont = sync.OnceValue(func() string {
	for _, f := range ui.FontFamilies() {
		if f.Name == "Segoe Fluent Icons" {
			return f.Name
		}
	}
	return "Segoe MDL2 Assets"
})

// stackedWindows is two windows, one over the other: the icon font's are for title bars,
// heavier than its other symbols.
var stackedWindows = sync.OnceValue(func() *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 -3 36 36" fill="none" stroke="currentColor" stroke-width="2">` +
		`<rect x="3" y="9" width="22" height="17" rx="3"/><path d="M3 14h22"/>` +
		`<path d="M11 9V7a3 3 0 0 1 3-3h16a3 3 0 0 1 3 3v12a3 3 0 0 1-3 3h-5"/></svg>`))
})

func symbol(name string, side float32, tint s.Color) ui.Element {
	if name == "macwindow.on.rectangle" {
		return ui.Icon(stackedWindows()).Style(s.TextColor(tint))
	}
	r, ok := symbols[name]
	if !ok {
		r = symbols["hand.raised"]
	}
	return ui.Text(string(r)).Style(s.Font(iconFont()), s.FontSize(side*0.8), s.TextColor(tint),
		s.TextAlign(s.Center), s.Align(s.Center), s.Justify(s.Center))
}

var (
	procPrivateExtractIconsW = user32.NewProc("PrivateExtractIconsW")
	procGetIconInfo          = user32.NewProc("GetIconInfo")
	procDestroyIcon          = user32.NewProc("DestroyIcon")
	procGetDIBits            = gdi32.NewProc("GetDIBits")

	iidShellItemImageFactory = mustGUID("bcc18b79-ba16-442f-80c4-8a59c30c463b")

	appIcons   = map[string]*ui.Bitmap{}
	appIconsMu sync.Mutex
)

// appIconPixels is the size icons are read at: a banner's 38 points at 250%.
const appIconPixels = 96

// appIcon is a program's icon, nil when it has none. A store app's is in its package, not
// in its program: the calculator had none in the list of apps (2026-12-12).
func appIcon(path string) *ui.Bitmap {
	appIconsMu.Lock()
	defer appIconsMu.Unlock()
	if b, ok := appIcons[path]; ok {
		return b
	}
	var b *ui.Bitmap
	img := iconImage(path, appIconPixels)
	if img == nil {
		img = startIcon(path, appIconPixels)
	}
	if img != nil {
		b = ui.NewBitmap(img)
	}
	appIcons[path] = b
	return b
}

// iconInfo is ICONINFO.
type iconInfo struct {
	icon             int32
	hotX, hotY       uint32
	hbmMask, hbmColr uintptr
}

// startIcon is the icon the Start menu shows for a program, nil when it is not there.
func startIcon(path string, px int) image.Image {
	var entry string
	for _, a := range startApps() {
		if !a.arguments && strings.EqualFold(a.path, path) {
			entry = a.open()
			break
		}
	}
	if entry == "" {
		return nil
	}
	var img image.Image
	inApartment(func() { img = shellIcon(entry, px) })
	return img
}

func shellIcon(entry string, px int) image.Image {
	var item *comObject
	if failed(callProc(procSHCreateItemFromParsingName, uintptr(unsafe.Pointer(utf16Ptr(entry))), 0,
		uintptr(unsafe.Pointer(&iidShellItemImageFactory)), uintptr(unsafe.Pointer(&item)))) || item == nil {
		return nil
	}
	defer item.release()
	const iconOnly = 4
	var bm uintptr
	if failed(item.call(3, uintptr(px)|uintptr(px)<<32, iconOnly, uintptr(unsafe.Pointer(&bm)))) || bm == 0 { // GetImage
		return nil
	}
	defer procDeleteObject.Call(bm)
	dc, _, _ := procCreateCompatibleDC.Call(0)
	defer procDeleteDC.Call(dc)
	bi := bitmapInfoHeader{size: 40, width: int32(px), height: -int32(px), planes: 1, bits: 32}
	img := image.NewRGBA(image.Rect(0, 0, px, px)) // its colours come multiplied by their alpha
	if r, _, _ := procGetDIBits.Call(dc, bm, 0, uintptr(px), uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
		return nil
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
	}
	return img
}

func iconImage(path string, px int) image.Image {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	var h uintptr
	var id uint32
	n, _, _ := procPrivateExtractIconsW.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(px), uintptr(px),
		uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&id)), 1, 0)
	if n == 0 || uint32(n) == 0xFFFFFFFF || h == 0 {
		return nil
	}
	defer procDestroyIcon.Call(h)
	var info iconInfo
	if r, _, _ := procGetIconInfo.Call(h, uintptr(unsafe.Pointer(&info))); r == 0 {
		return nil
	}
	defer procDeleteObject.Call(info.hbmMask)
	if info.hbmColr == 0 {
		return nil
	}
	defer procDeleteObject.Call(info.hbmColr)
	dc, _, _ := procCreateCompatibleDC.Call(0)
	defer procDeleteDC.Call(dc)
	bits := func(bm uintptr) []byte {
		bi := bitmapInfoHeader{size: 40, width: int32(px), height: -int32(px), planes: 1, bits: 32}
		buf := make([]byte, px*px*4)
		if r, _, _ := procGetDIBits.Call(dc, bm, 0, uintptr(px), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
			return nil
		}
		return buf
	}
	pix := bits(info.hbmColr)
	if pix == nil {
		return nil
	}
	alpha := false
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 0 {
			alpha = true
			break
		}
	}
	var mask []byte // an icon without alpha: its mask's white is transparent
	if !alpha {
		if mask = bits(info.hbmMask); mask == nil {
			return nil
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	for i := 0; i < len(pix); i += 4 {
		a := pix[i+3]
		if !alpha {
			a = 255 - mask[i]
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pix[i+2], pix[i+1], pix[i], a
	}
	return img
}

// ucuIcon is UCU's own icon, for a banner's badge "ucu": a copy of the Chrome extension's
// icon128.png, which packaging/make_icon.m draws.
//
//go:embed ucu_icon.png
var ucuIconPNG []byte

var ucuIcon = sync.OnceValue(func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(ucuIconPNG)
	if err != nil {
		return nil
	}
	return b
})
