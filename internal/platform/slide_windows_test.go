package platform

import (
	"math"
	"testing"
)

// A slider under the user's pointer is set to the value of the place it was to be dragged to.
// One that goes there wrongly would be reported as confirmed.
func TestSlideToTheValueOfAPlace(t *testing.T) {
	for _, c := range []struct{ part, thumb, at, want float64 }{
		{0, 0.03, 0.5, 0.5},    // from the start to the middle
		{0.5, 0.5, 0.97, 1},    // where the thumb tells nothing of the ends
		{0.25, 0.265, 0.03, 0}, // back to the start
		{0, 0.97, 0.265, 0.75}, // its values go the other way
		{0, 0.03, 2, 1},        // past the end
	} {
		if got, ok := slideTo(c.part, c.thumb, c.at); !ok || math.Abs(got-c.want) > 0.005 {
			t.Errorf("%+v: %v, %v", c, got, ok)
		}
	}
	if _, ok := slideTo(0, 0.4, 0.5); ok {
		t.Error("a thumb that is not where its value is")
	}
}
