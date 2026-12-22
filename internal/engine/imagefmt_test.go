package engine

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makePhotoPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Smooth gradients + mild grain: realistic desktop/photo content where PNG stays large
	// and JPEG compresses dramatically.
	var seed uint32 = 0x12345678
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			grain := int((seed >> 24) & 7)
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x*255/max(1, w) + grain) % 256),
				G: uint8((y*255/max(1, h) + grain) % 256),
				B: uint8(((x+y)*255/max(1, w+h) + grain) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEncodeOutputImage(t *testing.T) {
	e := New(nil)
	raw := makePhotoPNG(t, 800, 600)
	if IsJPEG(raw) || ImageMIME(raw) != "image/png" || ImageExt(raw) != ".png" {
		t.Fatalf("expected PNG input")
	}

	// Default uses auto: small PNG stays lossless PNG, large photo PNG switches to JPEG.
	small := makePhotoPNG(t, 64, 64)
	if IsJPEG(e.encodeOutputImage(small, "", 0)) {
		t.Fatalf("default auto format should keep small PNG lossless")
	}
	if !IsJPEG(e.encodeOutputImage(raw, "", 0)) {
		t.Fatalf("default auto format should compress large photo PNG (%d bytes) to JPEG", len(raw))
	}

	// Explicit PNG stays lossless even for large photos.
	outPNG := e.encodeOutputImage(raw, "png", 0)
	if IsJPEG(outPNG) {
		t.Fatalf("explicit png should keep PNG")
	}

	// Explicit JPEG compresses substantially and detects MIME/ext as JPEG.
	outJPG := e.encodeOutputImage(raw, "jpeg", 85)
	if !IsJPEG(outJPG) || ImageMIME(outJPG) != "image/jpeg" || ImageExt(outJPG) != ".jpg" {
		t.Fatalf("expected JPEG output, len=%d", len(outJPG))
	}
	t.Logf("photo 800x600: PNG=%d bytes, JPEG(q85)=%d bytes (%.1f%%)", len(raw), len(outJPG), 100*float64(len(outJPG))/float64(len(raw)))
	if len(outJPG) >= len(raw)/2 {
		t.Fatalf("expected JPEG (%d) much smaller than photo PNG (%d)", len(outJPG), len(raw))
	}

	// Explicit auto mode behaves identically.
	if IsJPEG(e.encodeOutputImage(small, "auto", 85)) {
		t.Fatalf("small PNG should stay PNG in auto mode")
	}
	if len(raw) < autoJPEGMinBytes {
		t.Fatalf("expected photo PNG >= %d bytes, got %d", autoJPEGMinBytes, len(raw))
	}
	if !IsJPEG(e.encodeOutputImage(raw, "auto", 85)) {
		t.Fatalf("large photo PNG (%d bytes) should switch to JPEG in auto mode", len(raw))
	}

	// Env override applies when per-call arg is omitted.
	t.Setenv("UCU_SCREENSHOT_FORMAT", "jpeg")
	t.Setenv("UCU_SCREENSHOT_QUALITY", "80")
	if !IsJPEG(e.encodeOutputImage(raw, "", 0)) {
		t.Fatalf("UCU_SCREENSHOT_FORMAT=jpeg should produce JPEG")
	}
	// Explicit "png" overrides env.
	if IsJPEG(e.encodeOutputImage(raw, "png", 0)) {
		t.Fatalf("explicit png should override env")
	}

	// Clients that do not declare image-format support (e.g. older MCP processes running
	// across an auto-update) always receive lossless PNG, even when JPEG is requested or
	// configured, and through derived engines (For, forBatch).
	legacy := e.WithImageFormats(false)
	for _, view := range []*Engine{legacy, legacy.For(e.ctx, true), legacy.forBatch()} {
		if IsJPEG(view.encodeOutputImage(raw, "", 0)) {
			t.Fatalf("png-only engine returned JPEG in default mode")
		}
		if IsJPEG(view.encodeOutputImage(raw, "jpeg", 85)) {
			t.Fatalf("png-only engine returned JPEG even with explicit jpeg format")
		}
	}
	if !IsJPEG(legacy.WithImageFormats(true).encodeOutputImage(raw, "", 0)) {
		t.Fatalf("engine with image formats enabled should allow JPEG")
	}
}
