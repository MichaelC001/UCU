package engine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"ucu/internal/platform"
)

// A list that sorts itself between the look at a row and the press on it. Finder does, half a
// second after a file is renamed, and another folder was opened (2026-12-14).
func TestPressFollowsARowThatMoved(t *testing.T) {
	see, words, hits, at := seeNode, rowWords, hitsOf, elementAt
	defer func() { seeNode, rowWords, hitsOf, elementAt = see, words, hits, at }()
	defer edited.Delete(7)
	row := platform.Node{ID: 1, Role: "AXRow", X: 0, Y: 100, W: 100, H: 20}
	says := []string{"Pictures", "10:04", "Folder"}
	gone := false
	seeNode = func(target, int) (*platform.Node, error) {
		if gone {
			return nil, errors.New("gone")
		}
		n := row
		return &n, nil
	}
	rowWords = func(int, uint32, int) []string { return slices.Clone(says) }
	hitsOf = func(int, uint32, int, float64, float64) int { return 1 }
	elementAt = func(int, uint32, float64, float64) (*platform.Node, error) { return nil, errors.New("nothing") }

	for _, c := range []struct {
		name    string
		count   int
		change  func(press int) // right before that press
		at      []float64       // where the presses went
		refused bool
		within  time.Duration
	}{
		{name: "still", count: 2, at: []float64{110, 110}, within: 50 * time.Millisecond},
		{name: "moved", count: 1, change: func(int) { row.Y = 140 }, at: []float64{150}},
		{name: "moved between two", count: 2, change: func(n int) {
			if n == 2 {
				row.Y = 140
			}
		}, at: []float64{110, 150, 150}},
		{name: "its size is being counted", count: 1, change: func(int) { says[1] = "10:05" }, at: []float64{110}},
		{name: "used for another row", count: 1, change: func(int) { says[0] = "Documents" }, refused: true},
		{name: "gone", count: 1, change: func(int) { gone = true }, refused: true},
	} {
		row.Y, says, gone = 100, []string{"Pictures", "10:04", "Folder"}, false
		tg := target{app: platform.App{PID: 7}}
		n := row
		s := spotOf(tg, &n, pointArgs{Element: 1}, 50, 110)
		s.twice = c.count > 1
		var went []float64
		presses := 0
		began := time.Now()
		err := New(nil).atSpots(&tg, []*spot{s}, func() error {
			tg.atPoint()
			for range c.count {
				if presses++; c.change != nil {
					c.change(presses)
				}
				if err := s.check(tg); err != nil {
					return err
				}
				went = append(went, s.y)
			}
			return nil
		})
		if (err != nil) != c.refused || !slices.Equal(went, c.at) {
			t.Errorf("%s: pressed at %v, %v", c.name, went, err)
		}
		if c.within > 0 && time.Since(began) > c.within {
			t.Errorf("%s: took %v", c.name, time.Since(began))
		}
	}

	// A double click is over too late to be stopped, so after an edit it waits for the sorting.
	row.Y, says, gone = 100, []string{"Pictures"}, false
	tg := target{app: platform.App{PID: 7}}
	n := row
	s := spotOf(tg, &n, pointArgs{Element: 1}, 50, 110)
	s.twice = true
	noteEdit(7)
	edit := time.Now()
	if err := New(nil).atSpots(&tg, []*spot{s}, func() error { return s.check(tg) }); err != nil || time.Since(edit) < sortTime {
		t.Errorf("pressed %v after an edit (%v)", time.Since(edit), err)
	}
}

// What a program reads right after it filled a field is not waited for when it is a drop-down
// list, so a change that comes late has to stop it before it acts on the old value.
func TestChangeAfterAQuickReadStops(t *testing.T) {
	for _, late := range []bool{false, true} {
		w := inFakeWindow(t, platform.Node{ID: 2, Role: "AXPopUpButton", Label: "Unit", Value: "box"}, platform.Node{ID: 3, Role: "AXButton", Label: "Add"})
		p := &program{started: time.Now(), actedAt: time.Now(), filledIn: true}
		p.e = &Engine{core: New(nil).core, ctx: context.Background(), prog: p}
		began := time.Now()
		if r := p.e.look("", lookArgs{Aim: &aim{Text: "Unit"}}); r.IsError || time.Since(began) > 60*time.Millisecond {
			t.Fatalf("%s after %v", r.Text, time.Since(began))
		}
		if late {
			w.nodes[0].Value = "bag"
		}
		if r := p.e.look("", lookArgs{Aim: &aim{Text: "Add"}, Want: "act", Timeout: 300}); r.IsError != late {
			t.Errorf("late %v: %s", late, r.Text)
		}
	}
}
