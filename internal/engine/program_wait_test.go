package engine

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

func TestWaitNeedsExactText(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXStaticText", Value: "已保存 0/3 项"}, platform.Node{ID: 2, Role: "AXButton", Label: "关闭（全部）"})
	for _, code := range []string{
		`try { if(a.exists("")) a.click(2) } catch(e) {}`,
		`if(a.exists("已保存")) a.click(2)`,
		`try {a.click(a.waitFor("关闭",{timeout:0}).id)} catch(e) {}`,
	} {
		r := runProgram(New(nil), `const a=app("Fake");`+code)
		if r.IsError || len(w.did) > 0 {
			t.Errorf("%s: %v %s", code, w.did, r.Text)
		}
		w.did = nil
	}
	tells(t, runProgram(New(nil), `app("Fake").click(/^关闭/)`), false)
	// An answer of false says what is there instead.
	tells(t, runProgram(New(nil), `app("Fake").exists("已保存")`), false, "已保存 0/3 项")
	for _, c := range []struct {
		word string
		ms   int
		near bool
	}{{"关闭", 6000, true}, {"打印", 3600, false}} {
		start := time.Now()
		r := runProgram(New(nil), fmt.Sprintf(`app("Fake").waitFor(%q,{timeout:%d})`, c.word, c.ms))
		took := time.Since(start)
		if !r.IsError || c.near && (!strings.Contains(r.Text, "关闭（全部）") || took < 3000*time.Millisecond || took > 5000*time.Millisecond) || !c.near && took < 3600*time.Millisecond {
			t.Errorf("%s: %v %s", c.word, took, r.Text)
		}
	}
}

func TestTruncatedIsNotGone(t *testing.T) {
	w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXStaticText", Value: "Saving"}, platform.Node{ID: 2, Role: "AXButton", Label: "Close"})
	see := seeNodes
	seeNodes = func(at target) (*platform.Snapshot, error) {
		s, err := see(at)
		if w.reads > 1 {
			s.Nodes = s.Nodes[1:]
			s.Truncated = true
		}
		return s, err
	}
	r := runProgram(New(nil), `const a=app("Fake");a.waitGone("Saving",{timeout:250});a.click("Close")`)
	if !r.IsError || len(w.did) > 0 {
		t.Fatalf("%v %s", w.did, r.Text)
	}
}

// A busy app cannot be read, which is no sign that "Saving" is over (review of 2026-12-14). A
// window that closed has nothing left in it.
func TestUnreadIsNotGone(t *testing.T) {
	windows, runs := windowsOf, appRuns
	t.Cleanup(func() { windowsOf, appRuns = windows, runs })
	appRuns = func(int) bool { return true }
	for _, c := range []struct {
		name string
		open bool
		gone bool
	}{{"busy", true, false}, {"closed", false, true}} {
		w := inFakeWindow(t, platform.Node{ID: 1, Role: "AXStaticText", Value: "Saving"})
		see := seeNodes
		seeNodes = func(at target) (*platform.Snapshot, error) {
			if w.reads > 0 {
				return nil, errors.New("the app does not answer")
			}
			return see(at)
		}
		windowsOf = func(int) ([]platform.Window, error) {
			if c.open {
				return []platform.Window{{ID: 1}}, nil
			}
			return nil, nil
		}
		if r := runProgram(New(nil), `app("Fake").waitGone("Saving", {timeout: 700})`); r.IsError == c.gone {
			t.Errorf("%s: %s", c.name, r.Text)
		}
	}
}
