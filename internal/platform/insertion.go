package platform

import "strings"

// withInsertion is a field's value with text put in place of its selection. before and
// selected are the field's text up to the selection and in it, as its text pattern gives
// them; after is what follows. The value has the last word on what follows: in Chrome the
// text pattern also gives what the page draws but the field does not hold, U+FFFC in an
// empty field and a line break after a last empty line. Written back, they stayed in the
// page and were submitted with the text (2026-12-12).
func withInsertion(value, before, selected, after, text string) string {
	head, tail, _ := aroundSelection(value, before, selected, after)
	return head + text + tail
}

// aroundSelection is what of the value stands before the selection, and after it; fits is
// false when the texts are not those of the field and it holds something, so that they do
// not tell where in it the caret is. In an empty field that needs no telling: a page had
// moved the focus on, and Chrome gave the labels up to the next field as the text before the
// caret, which went into the field with what was typed (2026-12-13).
func aroundSelection(value, before, selected, after string) (head, tail string, fits bool) {
	if rest, ok := strings.CutPrefix(value, before+selected); ok {
		return before, rest, true
	}
	// The caret stands after what is only drawn.
	if drawn, ok := strings.CutPrefix(before, value); ok && strings.Trim(drawn, placeholder+"\n") == "" {
		return value, "", true
	}
	if !strings.Contains(value, placeholder) {
		before, after = strings.ReplaceAll(before, placeholder, ""), strings.ReplaceAll(after, placeholder, "")
	}
	if plainField(before+selected+after) != plainField(value) {
		return value, "", value == ""
	}
	return before, after, true
}

// plainField is a field's text without what differs between its value and its text pattern.
func plainField(s string) string {
	return strings.TrimRight(strings.NewReplacer("\r\n", "\n", "\r", "\n", placeholder, "").Replace(s), "\n")
}

const placeholder = "\uFFFC"
