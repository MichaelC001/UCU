package platform

import "image"

// On the 88×96 Windows 11 buttons captured on 2026-12-13, the red plate starts below
// row 13 and gets redder farther down. The side samples avoid the icon and status line.
// Wallpaper alone added up to 29 red over the bar in the 2026-12-12 captures.
func litPlate(img *image.NRGBA, on image.Rectangle, base int) (bool, [4]int) {
	const red, redder = 25, 35
	in := min(on.Dx(), on.Dy()) / 7
	left, right := on.Min.X+in, on.Max.X-in
	upper, lower := on.Min.Y+5*on.Dy()/8, on.Min.Y+3*on.Dy()/4
	positions := [4]image.Point{{left, upper}, {right, upper}, {left, lower}, {right, lower}}
	var samples [4]int
	votes := 0
	for i, p := range positions {
		samples[i] = redness(img, p.X, p.Y)
		if samples[i] > red && samples[i]-base > redder {
			votes++
		}
	}
	return votes >= 3, samples
}

func redness(img *image.NRGBA, x, y int) int {
	c := img.NRGBAAt(x, y)
	return int(c.R) - int(max(c.G, c.B))
}
