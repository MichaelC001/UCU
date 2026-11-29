package engine

import (
	"errors"
	"slices"
	"testing"
)

// A label of only spaces names no element; typing must not then focus nothing (it crashed
// the daemon).
func TestBlankTargetNamesNoElement(t *testing.T) {
	n, err := elementFor(target{}, 0, "  ", "")
	if n != nil || err != nil {
		t.Fatalf("a blank label gave %v, %v", n, err)
	}
	if err := focusElement(target{}, nil); err == nil {
		t.Fatal("focusing no element must fail")
	}
}

// fakeField records the writes a password field gets; refuse lists the ways it refuses.
type fakeField struct {
	refuse map[string]bool
	writes []string
}

func (f *fakeField) write(way, line string) error {
	if f.refuse[way] {
		return errors.New("refused")
	}
	f.writes = append(f.writes, way+":"+line)
	return nil
}
func (f *fakeField) insert(line string) error { return f.write("insert", line) }
func (f *fakeField) splice(line string) error { return f.write("splice", line) }
func (f *fakeField) keys(line string)         { _ = f.write("keys", line) }
func (f *fakeField) enter()                   { f.writes = append(f.writes, "enter") }

// A password field shows no value, so a write cannot be read back; retrying typed the
// password two or three times. It is written once, by the first way it accepts.
func TestPasswordWrittenOnce(t *testing.T) {
	cases := []struct {
		web    bool
		refuse []string
		want   []string
	}{
		{false, nil, []string{"insert:pw"}},
		{false, []string{"insert"}, []string{"splice:pw"}},
		{false, []string{"insert", "splice"}, []string{"keys:pw"}},
		{true, nil, []string{"splice:pw"}}, // web fields take no insertion
		{true, []string{"splice"}, []string{"keys:pw"}},
	}
	for _, c := range cases {
		f := &fakeField{refuse: map[string]bool{}}
		for _, r := range c.refuse {
			f.refuse[r] = true
		}
		writeSecret(f, c.web, "pw")
		if !slices.Equal(f.writes, c.want) {
			t.Errorf("web=%v refusing %v: writes %v, want %v", c.web, c.refuse, f.writes, c.want)
		}
	}
	f := &fakeField{}
	writeSecret(f, false, "pw\n")
	if !slices.Equal(f.writes, []string{"insert:pw", "enter"}) {
		t.Errorf("password then Return: %v", f.writes)
	}
}
