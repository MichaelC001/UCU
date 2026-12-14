package platform

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Text recognition with Windows.Media.Ocr, in the languages of the user's profile that have
// recognition installed. Method numbers are from the Windows SDK metadata (windows-rs and
// Wine's windows.graphics.imaging.idl), IInspectable's six first.

var (
	iidOcrEngineStatics     = mustGUID("5bffa85a-3384-3540-9940-699120d428a8")
	iidSoftwareBitmapFact   = mustGUID("c99feb69-2d62-4d47-a6b3-4fdb6a07fdf8")
	iidMemoryBuffer         = mustGUID("fbc4dd2a-245b-11e4-af98-689423260cf8")
	iidMemoryBufferByteAcc  = mustGUID("5b0d3235-4dba-4d44-865e-8f1d0e4fd04d")
	iidAsyncInfo            = mustGUID("00000036-0000-0000-c000-000000000046")
	procWindowsGetStringRaw = combase.NewProc("WindowsGetStringRawBuffer")
)

const (
	vtOcrMaxDimension      = 6
	vtOcrFromUserProfile   = 10
	vtOcrRecognizeAsync    = 6
	vtOcrResultLines       = 6
	vtOcrLineWords         = 6
	vtOcrLineText          = 7
	vtOcrWordRect          = 6
	vtBitmapCreate         = 6
	vtBitmapLockBuffer     = 15
	vtBitmapPlane          = 7
	vtMemoryCreateRef      = 6
	vtByteAccessGetBuffer  = 3
	vtAsyncStatus          = 7
	vtAsyncResults         = 8
	vtVectorGetAt          = 6
	vtVectorSize           = 7
	bitmapAccessWrite      = 1
	asyncStarted, asyncRan = 0, 1
)

var ocr struct {
	once    sync.Once
	err     error
	engine  *comObject // IOcrEngine
	bitmaps *comObject // ISoftwareBitmapFactory
	max     uint32
}

func ocrInit() error {
	ocr.once.Do(func() {
		comInit()
		statics := activationFactory("Windows.Media.Ocr.OcrEngine", &iidOcrEngineStatics)
		ocr.bitmaps = activationFactory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmapFact)
		if statics == nil || ocr.bitmaps == nil {
			ocr.err = errors.New("text recognition is not available on this Windows")
			return
		}
		defer statics.release()
		statics.call(vtOcrMaxDimension, uintptr(unsafe.Pointer(&ocr.max)))
		statics.call(vtOcrFromUserProfile, uintptr(unsafe.Pointer(&ocr.engine)))
		if ocr.engine == nil {
			ocr.err = errors.New("no text recognition language is installed (Settings > Time & language)")
		}
	})
	return ocr.err
}

// WarmOCR loads the recognizer before it is first needed.
func WarmOCR() { ocrInit() }

// OCR recognizes text in a PNG screenshot, one box per line in screenshot pixels.
func OCR(pngData []byte) ([]TextBox, error) {
	if len(pngData) == 0 {
		return nil, nil
	}
	if err := ocrInit(); err != nil {
		return nil, err
	}
	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, errors.New("could not decode the screenshot")
	}
	b := src.Bounds()
	if ocr.max > 0 && (b.Dx() > int(ocr.max) || b.Dy() > int(ocr.max)) {
		return nil, errors.New("the screenshot is too large to read text from")
	}
	// Once in 154 readings of one unchanged window nothing at all came back, in a third of
	// the usual time (2026-12-12): nothing found is looked for again.
	if boxes, err := recognize(src); err == nil && len(boxes) > 0 {
		return boxes, nil
	}
	return recognize(src)
}

func recognize(src image.Image) ([]TextBox, error) {
	bmp, err := softwareBitmap(src)
	if err != nil {
		return nil, err
	}
	defer closeAndRelease(bmp)
	var op *comObject
	if hr := ocr.engine.call(vtOcrRecognizeAsync, uintptr(unsafe.Pointer(bmp)), uintptr(unsafe.Pointer(&op))); failed(hr) || op == nil {
		return nil, hrError("text recognition", hr)
	}
	defer op.release()
	if err := await(op, 10*time.Second); err != nil {
		return nil, err
	}
	var result *comObject
	if hr := op.call(vtAsyncResults, uintptr(unsafe.Pointer(&result))); failed(hr) || result == nil {
		return nil, hrError("text recognition", hr)
	}
	defer result.release()
	var lines *comObject
	if hr := result.call(vtOcrResultLines, uintptr(unsafe.Pointer(&lines))); failed(hr) || lines == nil {
		return nil, hrError("text recognition", hr)
	}
	defer lines.release()
	found, err := vectorItems(lines)
	if err != nil {
		return nil, err
	}
	var out []TextBox
	for _, line := range found {
		var text uintptr
		line.call(vtOcrLineText, uintptr(unsafe.Pointer(&text)))
		box := TextBox{Text: closeCJK(hstring(text))}
		procWindowsDeleteString.Call(text)
		var words *comObject
		line.call(vtOcrLineWords, uintptr(unsafe.Pointer(&words)))
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		if words != nil {
			items, _ := vectorItems(words)
			for _, w := range items {
				var r [4]float32
				w.call(vtOcrWordRect, uintptr(unsafe.Pointer(&r)))
				x0, y0 = math.Min(x0, float64(r[0])), math.Min(y0, float64(r[1]))
				x1, y1 = math.Max(x1, float64(r[0]+r[2])), math.Max(y1, float64(r[1]+r[3]))
				w.release()
			}
			words.release()
		}
		line.release()
		if box.Text == "" || math.IsInf(x0, 0) {
			continue
		}
		box.X, box.Y = int(math.Round(x0)), int(math.Round(y0))
		box.W, box.H = int(math.Round(x1-x0)), int(math.Round(y1-y0))
		out = append(out, box)
	}
	return out, nil
}

// softwareBitmap copies an image into a BGRA SoftwareBitmap.
func softwareBitmap(src image.Image) (*comObject, error) {
	b := src.Bounds()
	rgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Rect, src, b.Min, draw.Src)
	var bmp *comObject
	if hr := ocr.bitmaps.call(vtBitmapCreate, pixelFormatBGRA8, uintptr(b.Dx()), uintptr(b.Dy()), uintptr(unsafe.Pointer(&bmp))); failed(hr) || bmp == nil {
		return nil, hrError("preparing the screenshot", hr)
	}
	var buf *comObject
	if hr := bmp.call(vtBitmapLockBuffer, bitmapAccessWrite, uintptr(unsafe.Pointer(&buf))); failed(hr) || buf == nil {
		closeAndRelease(bmp)
		return nil, hrError("preparing the screenshot", hr)
	}
	defer closeAndRelease(buf)
	var plane struct{ start, width, height, stride int32 }
	buf.call(vtBitmapPlane, 0, uintptr(unsafe.Pointer(&plane)))
	mem := buf.queryInterface(&iidMemoryBuffer)
	if mem == nil {
		closeAndRelease(bmp)
		return nil, errors.New("preparing the screenshot failed")
	}
	defer mem.release()
	var ref *comObject
	mem.call(vtMemoryCreateRef, uintptr(unsafe.Pointer(&ref)))
	if ref == nil {
		closeAndRelease(bmp)
		return nil, errors.New("preparing the screenshot failed")
	}
	defer closeAndRelease(ref)
	access := ref.queryInterface(&iidMemoryBufferByteAcc)
	if access == nil {
		closeAndRelease(bmp)
		return nil, errors.New("preparing the screenshot failed")
	}
	defer access.release()
	var data unsafe.Pointer
	var capacity uint32
	access.call(vtByteAccessGetBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&capacity)))
	if data == nil || int(plane.start)+int(plane.stride)*(b.Dy()-1)+b.Dx()*4 > int(capacity) {
		closeAndRelease(bmp)
		return nil, errors.New("preparing the screenshot failed")
	}
	dst := unsafe.Slice((*byte)(data), capacity)
	for y := 0; y < b.Dy(); y++ {
		row := dst[int(plane.start)+y*int(plane.stride):]
		px := rgba.Pix[y*rgba.Stride : y*rgba.Stride+b.Dx()*4]
		for i := 0; i < len(px); i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = px[i+2], px[i+1], px[i], px[i+3]
		}
	}
	return bmp, nil
}

// await waits for a WinRT asynchronous operation to finish.
func await(op *comObject, limit time.Duration) error {
	info := op.queryInterface(&iidAsyncInfo)
	if info == nil {
		return errors.New("the operation cannot be waited for")
	}
	defer info.release()
	for deadline := time.Now().Add(limit); ; time.Sleep(10 * time.Millisecond) {
		var status int32
		info.call(vtAsyncStatus, uintptr(unsafe.Pointer(&status)))
		switch {
		case status == asyncRan:
			return nil
		case status != asyncStarted:
			return errors.New("text recognition failed")
		case time.Now().After(deadline):
			return errors.New("text recognition took too long")
		}
	}
}

// vectorItems returns the items of an IVectorView; the caller releases each.
func vectorItems(v *comObject) ([]*comObject, error) {
	var n uint32
	if hr := v.call(vtVectorSize, uintptr(unsafe.Pointer(&n))); failed(hr) {
		return nil, hrError("text recognition", hr)
	}
	out := make([]*comObject, 0, n)
	for i := range n {
		var it *comObject
		if !failed(v.call(vtVectorGetAt, uintptr(i), uintptr(unsafe.Pointer(&it)))) && it != nil {
			out = append(out, it)
		}
	}
	return out, nil
}

func hstring(h uintptr) string {
	if h == 0 {
		return ""
	}
	var n uint32
	var p *uint16
	r, _, _ := syscall.SyscallN(procWindowsGetStringRaw.Addr(), h, uintptr(unsafe.Pointer(&n)))
	*(*uintptr)(unsafe.Pointer(&p)) = r // a pointer into the string, which lives until deleted
	if p == nil || n == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(p, n))
}

// closeCJK drops the spaces OcrLine.Text puts between Chinese or Japanese characters, which
// the recognizer reads one to a word ("中 文", 2026-12-12, Windows 11 23H2).
func closeCJK(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if c == ' ' && i > 0 && i+1 < len(r) && cjk(r[i-1]) && cjk(r[i+1]) {
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

func cjk(c rune) bool {
	return unicode.In(c, unicode.Han, unicode.Hiragana, unicode.Katakana) ||
		c >= 0x3000 && c <= 0x303F || c >= 0xFF00 && c <= 0xFFEF
}
