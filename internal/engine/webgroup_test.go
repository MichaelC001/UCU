package engine

import "testing"

// A tab group takes the Chrome color nearest its session's cursor fog.
func TestGroupColor(t *testing.T) {
	for _, c := range []struct {
		hue, saturation float64
		want            string
	}{
		{216.0 / 360, 0.63, "blue"}, // the first session's plain blue fog
		{0.99, 0.5, "red"},          // across 0°
		{0.08, 0.5, "orange"},
		{0.5, 0.05, "grey"}, // a grey wallpaper's sessions
	} {
		if got := groupColor(c.hue, c.saturation); got != c.want {
			t.Errorf("groupColor(%.2f, %.2f) = %s, want %s", c.hue, c.saturation, got, c.want)
		}
	}
}
