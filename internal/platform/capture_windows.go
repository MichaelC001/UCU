package platform

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"time"
	"unsafe"
)

const (
	pwRenderFullContent = 2
	srcCopy             = 0x00CC0020
	halftone            = 4
)

type bitmapInfoHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xppm, yppm    int32
	clrUsed       uint32
	clrImportant  uint32
}

// CaptureWindow returns a PNG of one window, as the user sees its frame, scaled to width x
// height pixels. A covered window shows its own content: DWM's picture of it, or the
// window drawing itself where that is unavailable.
func CaptureWindow(wid uint32, width, height int) ([]byte, error) {
	h := hwnd(wid)
	if !h.valid() {
		return nil, errors.New("the window is gone")
	}
	if h.iconic() {
		return nil, errors.New("the window is minimized and has no picture")
	}
	if showPages(h) {
		time.Sleep(400 * time.Millisecond) // the page draws again
	}
	wr, fr := h.rect(), h.frame()
	ww, wh := wr.Right-wr.Left, wr.Bottom-wr.Top
	if ww <= 0 || wh <= 0 {
		return nil, errors.New("the window has no size")
	}
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	crop := rect{fr.Left - wr.Left, fr.Top - wr.Top, fr.Right - wr.Left, fr.Bottom - wr.Top}
	if img, err := composedPicture(screen, h, ww, wh, crop, width, height); err == nil {
		return encodePNG(img)
	}
	// PrintWindow ended layered windows' processes (Cua's notes), and the window hears of it.
	// A file dialog is Windows' own: WeChat's, covered since it opened, was black (2026-12-12).
	var img *image.NRGBA
	if h.exStyle()&wsExLayered == 0 && (!Quiet(h.pid()) || h.class() == dialogClass) {
		var err error
		if img, err = printedPicture(screen, h, ww, wh, crop, width, height); err != nil {
			return nil, err
		}
	}
	onTop := uncovered(h, fr)
	if img == nil && !onTop {
		return nil, errors.New("Windows has no picture of it while other windows cover it")
	}
	if (img == nil || allBlack(img)) && onTop {
		// Some windows draw nothing for PrintWindow (hardware-accelerated content); one in
		// front can be copied from the screen instead.
		src, done := memoryDC(screen, ww, wh)
		defer done()
		withoutCursors(func() {
			procBitBlt.Call(src, 0, 0, uintptr(ww), uintptr(wh), screen, uintptr(wr.Left), uintptr(wr.Top), srcCopy)
		})
		var err error
		if img, err = scaleDC(screen, src, crop, width, height); err != nil {
			return nil, err
		}
	}
	return encodePNG(img)
}

// memoryDC is a device context with a picture of that size to draw in.
func memoryDC(screen uintptr, w, h int32) (dc uintptr, done func()) {
	dc, _, _ = procCreateCompatibleDC.Call(screen)
	bmp, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	old, _, _ := procSelectObject.Call(dc, bmp)
	return dc, func() {
		procSelectObject.Call(dc, old)
		procDeleteObject.Call(bmp)
		procDeleteDC.Call(dc)
	}
}

// printedPicture is the window drawing itself, nil when it does not. One that Windows scales
// up draws in its own, smaller units: a message box of Phone Dialer came in the top left
// quarter of a black picture, and a point taken from it was wrong (200%, 2026-12-14).
func printedPicture(screen uintptr, h hwnd, ww, wh int32, crop rect, width, height int) (*image.NRGBA, error) {
	src, done := memoryDC(screen, ww, wh)
	defer done()
	if r, _, _ := procPrintWindow.Call(uintptr(h), src, pwRenderFullContent); r == 0 {
		return nil, nil
	}
	if width <= 0 || height <= 0 {
		width, height = int(crop.Right-crop.Left), int(crop.Bottom-crop.Top)
	}
	if dpi, _, _ := procGetDpiForWindow.Call(uintptr(h)); dpi != 0 {
		own := float64(dpi) / 96 / monitorScale(h)
		of := func(v int32) int32 { return int32(math.Round(float64(v) * own)) }
		crop = rect{of(crop.Left), of(crop.Top), of(crop.Right), of(crop.Bottom)}
	}
	return scaleDC(screen, src, crop, width, height)
}

// composedPicture is the window as DWM composes it (see wgcCapture), cropped to its visible
// frame when the picture includes the invisible resize borders.
func composedPicture(screen uintptr, h hwnd, ww, wh int32, crop rect, width, height int) (*image.NRGBA, error) {
	pix, w, ht, err := wgcCapture(h)
	if err != nil {
		return nil, err
	}
	if int32(w) != ww || int32(ht) != wh {
		crop = rect{0, 0, int32(w), int32(ht)}
	}
	bi := bitmapInfoHeader{width: int32(w), height: -int32(ht), planes: 1, bits: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	dib, _, _ := procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil, errors.New("could not make a picture of that size")
	}
	defer procDeleteObject.Call(dib)
	copy(unsafe.Slice((*byte)(bits), len(pix)), pix)
	src, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDC.Call(src)
	old, _, _ := procSelectObject.Call(src, dib)
	defer procSelectObject.Call(src, old)
	img, err := scaleDC(screen, src, crop, width, height)
	if err == nil && allBlack(img) {
		err = errors.New("the composed picture is black")
	}
	return img, err
}

// scaleDC copies part of a device context into a width x height image, with smoothing.
func scaleDC(screen, src uintptr, from rect, width, height int) (*image.NRGBA, error) {
	if width <= 0 || height <= 0 {
		width, height = int(from.Right-from.Left), int(from.Bottom-from.Top)
	}
	bi := bitmapInfoHeader{width: int32(width), height: -int32(height), planes: 1, bits: 32}
	bi.size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	dib, _, _ := procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil, errors.New("could not make a picture of that size")
	}
	defer procDeleteObject.Call(dib)
	dst, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDC.Call(dst)
	old, _, _ := procSelectObject.Call(dst, dib)
	defer procSelectObject.Call(dst, old)
	procSetStretchBltMode.Call(dst, halftone)
	procSetBrushOrgEx.Call(dst, 0, 0, 0)
	procStretchBlt.Call(dst, 0, 0, uintptr(width), uintptr(height), src, uintptr(from.Left), uintptr(from.Top),
		uintptr(from.Right-from.Left), uintptr(from.Bottom-from.Top), srcCopy)
	procGdiFlush.Call()
	px := unsafe.Slice((*byte)(bits), width*height*4)
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < len(px); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = px[i+2], px[i+1], px[i], 255
	}
	return img, nil
}

func allBlack(img *image.NRGBA) bool {
	p := img.Pix
	step := max(4, len(p)/4/2000*4)
	for i := 0; i+2 < len(p); i += step {
		if p[i] > 8 || p[i+1] > 8 || p[i+2] > 8 {
			return false
		}
	}
	return true
}

// uncovered reports whether the window is the one on top at its center and corners.
func uncovered(h hwnd, f rect) bool {
	in := int32(4)
	for _, p := range []point{{(f.Left + f.Right) / 2, (f.Top + f.Bottom) / 2}, {f.Left + in, f.Top + in},
		{f.Right - in, f.Top + in}, {f.Left + in, f.Bottom - in}, {f.Right - in, f.Bottom - in}} {
		if windowAtPoint(p).root() != h.root() {
			return false
		}
	}
	return true
}

func windowAtPoint(p point) hwnd {
	r, _, _ := procWindowFromPoint.Call(uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32)
	return hwnd(r)
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EncodeJPEG re-encodes a lossless PNG screenshot into JPEG at quality (1-100, default 85).
func EncodeJPEG(pngBytes []byte, quality int) ([]byte, error) {
	if len(pngBytes) == 0 {
		return nil, nil
	}
	if quality < 1 || quality > 100 {
		quality = 85
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// CaptureDisplay returns a PNG of one display (the primary first) scaled to width x height.
func CaptureDisplay(index, width, height int) ([]byte, error) {
	screens, err := Screens()
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(screens) {
		return nil, errors.New("no such display")
	}
	s := screens[index]
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	r := rect{int32(s.X), int32(s.Y), int32(s.X + s.W), int32(s.Y + s.H)}
	var img *image.NRGBA
	withoutCursors(func() { img, err = scaleDC(screen, screen, r, width, height) })
	if err != nil {
		return nil, err
	}
	return encodePNG(img)
}
