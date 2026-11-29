package engine

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func picture(t *testing.T, changed image.Rectangle) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 400, 400))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(img, changed, &image.Uniform{color.Black}, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A click whose effect shows away from the point (a chat opening beside the list) is not
// "no visible change".
func TestPictureChangedAwayFromThePoint(t *testing.T) {
	before := picture(t, image.Rectangle{})
	after := picture(t, image.Rect(250, 250, 350, 350))
	if near, far := picturesChanged(before, after, 50, 50); near || !far {
		t.Errorf("a change away from the point: near=%v far=%v", near, far)
	}
	if near, _ := picturesChanged(before, after, 300, 300); !near {
		t.Error("a change at the point is near")
	}
	if near, far := picturesChanged(before, before, 50, 50); near || far {
		t.Error("the same picture is no change")
	}
}
