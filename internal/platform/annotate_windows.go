package platform

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// annotateColors are the boxes' colors, the ones the Mac draws.
var annotateColors = []color.RGBA{
	{255, 45, 85, 255}, {0, 136, 255, 255}, {52, 199, 89, 255},
	{255, 141, 40, 255}, {203, 48, 224, 255}, {0, 195, 208, 255},
}

// Annotate draws each box and its id onto a PNG screenshot.
func Annotate(shot []byte, boxes []Box) []byte {
	src, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		log.Printf("annotate: %v", err)
		return shot
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	face := basicfont.Face7x13
	for i, b := range boxes {
		c := image.NewUniform(annotateColors[i%len(annotateColors)])
		r := image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)
		const line = 2
		for _, edge := range []image.Rectangle{
			{r.Min, image.Pt(r.Max.X, r.Min.Y+line)}, {image.Pt(r.Min.X, r.Max.Y-line), r.Max},
			{r.Min, image.Pt(r.Min.X+line, r.Max.Y)}, {image.Pt(r.Max.X-line, r.Min.Y), r.Max},
		} {
			draw.Draw(img, edge, c, image.Point{}, draw.Src)
		}
		label := strconv.Itoa(b.ID)
		top := max(0, r.Min.Y-14) // above the box when there is room
		tag := image.Rect(r.Min.X, top, r.Min.X+len(label)*face.Advance+6, top+14)
		draw.Draw(img, tag, c, image.Point{}, draw.Src)
		d := font.Drawer{Dst: img, Src: image.White, Face: face, Dot: fixed.P(tag.Min.X+3, top+11)}
		d.DrawString(label)
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img); err != nil {
		log.Printf("annotate: %v", err)
		return shot
	}
	return out.Bytes()
}
