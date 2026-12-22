package engine

import (
	"os"
	"strconv"
	"strings"

	"ucu/internal/platform"
)

const (
	defaultJPEGQuality = 85
	autoJPEGMinBytes   = 200 * 1024 // switch to JPEG in "auto" mode only for large PNGs
)

// IsJPEG reports whether img starts with the JPEG SOI header (FF D8 FF).
func IsJPEG(img []byte) bool {
	return len(img) >= 3 && img[0] == 0xFF && img[1] == 0xD8 && img[2] == 0xFF
}

// ImageMIME returns the MIME type of an encoded screenshot ("image/jpeg" or "image/png").
func ImageMIME(img []byte) string {
	if IsJPEG(img) {
		return "image/jpeg"
	}
	return "image/png"
}

// ImageExt returns the filename extension (".jpg" or ".png") for an encoded screenshot.
func ImageExt(img []byte) string {
	if IsJPEG(img) {
		return ".jpg"
	}
	return ".png"
}

// resolveImageFormat resolves the effective screenshot format ("png", "jpeg", "auto") and
// quality (1-100) from per-call args, environment variables, and config defaults.
func (e *Engine) resolveImageFormat(argFormat string, argQuality int) (string, int) {
	format, quality := strings.ToLower(strings.TrimSpace(argFormat)), argQuality
	if format == "" {
		format = strings.ToLower(strings.TrimSpace(os.Getenv("UCU_SCREENSHOT_FORMAT")))
	}
	if quality <= 0 {
		if q, err := strconv.Atoi(strings.TrimSpace(os.Getenv("UCU_SCREENSHOT_QUALITY"))); err == nil && q > 0 {
			quality = q
		}
	}
	if (format == "" || quality <= 0) && e != nil && e.ctl != nil {
		cf, cq := e.ctl.ScreenshotOptions()
		if format == "" {
			format = strings.ToLower(strings.TrimSpace(cf))
		}
		if quality <= 0 {
			quality = cq
		}
	}
	if format == "jpg" {
		format = "jpeg"
	}
	if format != "png" && format != "jpeg" && format != "auto" {
		format = "auto"
	}
	if quality < 1 || quality > 100 {
		quality = defaultJPEGQuality
	}
	return format, quality
}

var encodeJPEG = platform.EncodeJPEG // variable for unit tests

// encodeOutputImage converts a lossless PNG to JPEG according to format/quality just before
// returning it to the agent. Internal OCR, pixel diffing, and annotation always run on the
// original lossless PNG before this point.
func (e *Engine) encodeOutputImage(pngBytes []byte, argFormat string, argQuality int) []byte {
	if len(pngBytes) == 0 || IsJPEG(pngBytes) || (e != nil && e.pngOnly) {
		return pngBytes
	}
	format, quality := e.resolveImageFormat(argFormat, argQuality)
	switch format {
	case "jpeg":
		if jpg, err := encodeJPEG(pngBytes, quality); err == nil && len(jpg) > 0 {
			return jpg
		}
	case "auto":
		if len(pngBytes) >= autoJPEGMinBytes {
			if jpg, err := encodeJPEG(pngBytes, quality); err == nil && len(jpg) > 0 && len(jpg)*4 < len(pngBytes)*3 {
				return jpg
			}
		}
	}
	return pngBytes
}
