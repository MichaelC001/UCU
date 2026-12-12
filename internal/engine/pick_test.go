package engine

import (
	"testing"

	"ucu/internal/platform"
)

// A date's parts are told apart by their ranges, as their names and order change with the
// region. Each reads back as it was filled in, so a day taken for the month would go unseen.
func TestDatePartsByRange(t *testing.T) {
	field := func(ranges ...[2]float64) (out []platform.Node) {
		for i, r := range ranges {
			out = append(out, platform.Node{ID: i + 1, Role: "AXIncrementor", Web: true, Min: r[0], Max: r[1]})
		}
		return out
	}
	month, day, year := [2]float64{1, 12}, [2]float64{1, 31}, [2]float64{1, 275760}
	hour12, hour24, minute, half := [2]float64{1, 12}, [2]float64{0, 23}, [2]float64{0, 59}, [2]float64{1, 2}
	for _, c := range []struct {
		name, value string
		field       []platform.Node
		want        map[int]int // by place; nil: refused
	}{
		{"month first", "2027-02-05", field(month, day, year), map[int]int{1: 2, 2: 5, 3: 2027}},
		{"day first", "2027-02-05", field(day, month, year), map[int]int{1: 5, 2: 2, 3: 2027}},
		{"afternoon", "2027-02-05T15:04", field(month, day, year, hour12, minute, half), map[int]int{1: 2, 2: 5, 3: 2027, 4: 3, 5: 4, 6: 2}},
		{"midnight, the half first", "00:30", field(half, hour12, minute), map[int]int{1: 1, 2: 12, 3: 30}},
		{"24 hours", "18:05", field(hour24, minute), map[int]int{1: 18, 2: 5}},
		{"seconds not given", "18:05", field(hour24, minute, minute), map[int]int{1: 18, 2: 5, 3: 0}},
		{"a few days of one month", "2027-02-05", field([2]float64{2, 2}, [2]float64{3, 9}, year), nil},
		{"a time for a date", "09:30", field(month, day, year), nil},
		{"a date without its time", "2027-02-05", field(month, day, year, hour24, minute), nil},
	} {
		w, ok := parseWhen(c.value)
		if !ok {
			t.Fatalf("%s: %q not read", c.name, c.value)
		}
		parts, err := dateParts(c.field, w)
		if (err != nil) != (c.want == nil) {
			t.Errorf("%s: error %v", c.name, err)
			continue
		}
		if err != nil {
			continue
		}
		got := map[int]int{}
		for _, p := range parts {
			got[p.node.ID] = p.want
		}
		for at, want := range c.want {
			if got[at] != want {
				t.Errorf("%s: part %d gets %d, want %d", c.name, at, got[at], want)
			}
		}
	}
	for _, s := range []string{"2027-02-30", "2027-13-01", "25:00", "05/02/2027", "tomorrow"} {
		if _, ok := parseWhen(s); ok {
			t.Errorf("%q taken for a date or time", s)
		}
	}
}
