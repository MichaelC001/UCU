package platform

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestTaskbarPlateFromWindowsCaptures(t *testing.T) {
	for _, tc := range []struct {
		name string
		lit  bool
	}{
		{"wechat-lit", true},
		{"chatgpt-lit", true},
		{"notepad-unlit", false},
		{"notepad-unlit-later", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.Open(filepath.Join("testdata", "taskbar", tc.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			src, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			img := image.NewNRGBA(src.Bounds())
			draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
			// The top strip is the bare bar in all four captures.
			base := redness(img, img.Bounds().Dx()/2, img.Bounds().Min.Y)
			if got, samples := litPlate(img, img.Bounds(), base); got != tc.lit {
				t.Fatalf("lit = %t, want %t; plate redness %v, bar %d", got, tc.lit, samples, base)
			}
		})
	}
}
