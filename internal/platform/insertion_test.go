package platform

import "testing"

// A page moved the focus to its next field as this one got it, and the text that stands
// before the caret there, with the labels, was written into this one (2026-12-13).
func TestInsertionTakesNoTextOfAnotherField(t *testing.T) {
	if head, tail, fits := aroundSelection("", "抢焦点输入框别处输入框 ", "", ""); !fits || head+"甲乙丙"+tail != "甲乙丙" {
		t.Errorf("into an empty field: %q %q %v", head, tail, fits)
	}
	if _, _, fits := aroundSelection("甲乙", "抢焦点输入框别处输入框 ", "", ""); fits {
		t.Error("the caret of another field passes for one in this field")
	}
	if head, tail, fits := aroundSelection("甲\r\n乙", "甲\n", "", "乙"); !fits || head != "甲\n" || tail != "乙" {
		t.Errorf("a field that breaks its lines otherwise: %q, %q, %v", head, tail, fits)
	}
}

// What Chrome 158 gave on Windows 11 (2026-12-12): an empty field's text is U+FFFC, its
// value "", and a text box's text has one more line break after a last empty line than its
// value. Text typed came out as "林小满\uFFFC" and "甲\n乙\n", and a form was sent with that.
func TestInsertionLeavesNoPlaceholder(t *testing.T) {
	for _, c := range []struct{ value, before, selected, after, text, want string }{
		{"", "", "", "\uFFFC", "林小满", "林小满"},
		{"", "\uFFFC", "", "", "林小满", "林小满"},
		{"甲\n", "甲\n", "", "\n", "乙", "甲\n乙"},
		{"甲\n", "甲\n\n", "", "", "乙", "甲\n乙"},
		{"甲丁", "甲", "", "丁", "乙丙", "甲乙丙丁"},
		{"甲乙丙\n", "甲", "乙", "丙\n", "丁", "甲丁丙\n"},           // a selection, and the field's own last line break
		{"a\uFFFCb", "a\uFFFC", "", "b", "c", "a\uFFFCcb"}, // the field's own
	} {
		head, tail, fits := aroundSelection(c.value, c.before, c.selected, c.after)
		if !fits || head+c.text+tail != c.want {
			t.Errorf("value %q, %q[%q]%q + %q: fits=%v got=%q, want %q", c.value, c.before, c.selected, c.after, c.text, fits, head+c.text+tail, c.want)
		}
	}
}
