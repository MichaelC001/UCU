package engine

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"ucu/internal/platform"
)

type fakeFileInfo struct{ size int64 }

func (f fakeFileInfo) Name() string       { return "doc.txt" }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() fs.FileMode  { return 0o600 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

type docEditTestEnv struct {
	origDirtyMark     bool
	origSingleLine    bool
	origQuiet         func(int) bool
	origWindowPath    func(int, uint32) (string, bool)
	origWindowHasUI   func(int, uint32) bool
	origWindowEdited  func(int, uint32) (bool, bool)
	origFocusedWindow func(int) uint32
	origKeysTo        func(int, uint32, bool) uint32
	origKeyWindow     func(int, uint32)
	origFocusElement  func(target, *platform.Node) error
	origCollapseCaret func(int, uint32, int) bool
	origTextSelection func(int, uint32, int) (int, int, bool)
	origSelectWhole   func(int, uint32, int) (int, bool)
	origUnfocus       func(int, uint32, int) bool
	origElementFocus  func(int, uint32, int) (bool, bool)
	origKeymap        func() map[string]platform.KeyStroke
	origStatFile      func(string) (os.FileInfo, error)
	origReadFile      func(string) ([]byte, error)
	origBelongsTo     func(int, uint32, uint32) bool
	origInFront       func(int) bool

	origSeeNode    func(target, int) (*platform.Node, error)
	origFocusedIn  func(int, uint32) *platform.Node
	origKeysToVar  func(int, uint32) uint32
	origOwnWindow  func(int, uint32) bool
	origWindowsOf  func(int) ([]platform.Window, error)
	origPrepareKey func(int, bool) (int, error)
	origKeyEvent      func(int, int, uint64, bool)
	origUnicode       func(int, string)
	origUserIdle      func() float64
	origComposing     func(int) bool
	origKeyboardWin   func() uint32
	origKeyboardIn    func(int, uint32) bool
}

func setupDocEditHooks(t *testing.T) {
	t.Helper()
	e := docEditTestEnv{
		origDirtyMark:     docNeedsDirtyMark,
		origSingleLine:    docNeedsSingleLineCommit,
		origQuiet:         docQuiet,
		origWindowPath:    docWindowPath,
		origWindowHasUI:   docWindowHasUI,
		origWindowEdited:  docWindowEdited,
		origFocusedWindow: docFocusedWindow,
		origKeysTo:        docKeysTo,
		origKeyWindow:     docKeyWindow,
		origFocusElement:  docFocusElement,
		origCollapseCaret: docCollapseCaret,
		origTextSelection: docTextSelection,
		origSelectWhole:   docSelectWholeText,
		origUnfocus:       docUnfocus,
		origElementFocus:  docElementFocused,
		origKeymap:        docKeymap,
		origStatFile:      docStatFile,
		origReadFile:      docReadFile,
		origBelongsTo:     docBelongsTo,
		origInFront:       docInFront,
		origSeeNode:       seeNode,
		origFocusedIn:     focusedIn,
		origKeysToVar:     keysTo,
		origOwnWindow:     ownWindow,
		origWindowsOf:     windowsOf,
		origPrepareKey:    prepareKey,
		origKeyEvent:      keyEvent,
		origUnicode:       unicodeEvent,
		origUserIdle:      userIdle,
		origComposing:     composing,
		origKeyboardWin:   keyboardWindow,
		origKeyboardIn:    fgKeyboardIn,
	}
	t.Cleanup(func() {
		docNeedsDirtyMark = e.origDirtyMark
		docNeedsSingleLineCommit = e.origSingleLine
		docQuiet = e.origQuiet
		docWindowPath = e.origWindowPath
		docWindowHasUI = e.origWindowHasUI
		docWindowEdited = e.origWindowEdited
		docFocusedWindow = e.origFocusedWindow
		docKeysTo = e.origKeysTo
		docKeyWindow = e.origKeyWindow
		docFocusElement = e.origFocusElement
		docCollapseCaret = e.origCollapseCaret
		docTextSelection = e.origTextSelection
		docSelectWholeText = e.origSelectWhole
		docUnfocus = e.origUnfocus
		docElementFocused = e.origElementFocus
		docKeymap = e.origKeymap
		docStatFile = e.origStatFile
		docReadFile = e.origReadFile
		docBelongsTo = e.origBelongsTo
		docInFront = e.origInFront
		seeNode = e.origSeeNode
		focusedIn = e.origFocusedIn
		keysTo = e.origKeysToVar
		ownWindow = e.origOwnWindow
		windowsOf = e.origWindowsOf
		prepareKey = e.origPrepareKey
		keyEvent = e.origKeyEvent
		unicodeEvent = e.origUnicode
		userIdle = e.origUserIdle
		composing = e.origComposing
		keyboardWindow = e.origKeyboardWin
		fgKeyboardIn = e.origKeyboardIn
		forgetWindows()
	})

	docNeedsDirtyMark = true
	docNeedsSingleLineCommit = true
	docQuiet = func(int) bool { return false }
	docWindowPath = func(int, uint32) (string, bool) { return "/tmp/doc.txt", true }
	docWindowHasUI = func(int, uint32) bool { return true }
	docWindowEdited = func(int, uint32) (bool, bool) { return true, true }
	docFocusedWindow = func(int) uint32 { return 100 }
	docKeysTo = func(int, uint32, bool) uint32 { return 0 }
	docKeyWindow = func(int, uint32) {}
	docFocusElement = func(target, *platform.Node) error { return nil }
	docCollapseCaret = func(int, uint32, int) bool { return true }
	docTextSelection = func(int, uint32, int) (int, int, bool) { return 0, 0, true }
	docSelectWholeText = func(int, uint32, int) (int, bool) { return 0, true }
	docUnfocus = func(int, uint32, int) bool { return false }
	docElementFocused = func(int, uint32, int) (bool, bool) { return false, false }
	docKeymap = func() map[string]platform.KeyStroke { return map[string]platform.KeyStroke{"a": {Code: 0}} }
	docStatFile = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	docReadFile = func(string) ([]byte, error) { return nil, errors.New("not on disk") }
	docBelongsTo = func(int, uint32, uint32) bool { return false }
	docInFront = func(int) bool { return false }

	keysTo = func(int, uint32) uint32 { return 0 }
	ownWindow = func(int, uint32) bool { return false }
	windowsOf = func(int) ([]platform.Window, error) { return []platform.Window{{ID: 100}}, nil }
	forgetWindows()
	prepareKey = func(pid int, _ bool) (int, error) { return pid, nil }
	keyEvent = func(int, int, uint64, bool) {}
	unicodeEvent = func(int, string) {}
	userIdle = func() float64 { return 5.0 }
	composing = func(int) bool { return false }
	keyboardWindow = func() uint32 { return 0 }
	fgKeyboardIn = func(int, uint32) bool { return true }
}

func makeDocTarget() target {
	return target{
		app: platform.App{PID: 4242, Name: "TestDoc"},
		win: platform.Window{ID: 100, Title: "doc.txt"},
	}
}

// Finding 1: Never send Delete when the space did not land at the exact caret,
// never touch non-AXTextArea controls inside a document window, and handle UTF-16 offsets.
func TestMarkDocumentEditedSkipsDeleteWhenSpaceRejected(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()

	// (a) Single-line field inside a document window must be ignored completely.
	field := &platform.Node{ID: 1, Role: "AXTextField", TextInput: true, Focused: true, Window: 100, Value: "12345"}
	unicodeSent, deleteSent := 0, 0
	unicodeEvent = func(int, string) { unicodeSent++ }
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyDelete {
			deleteSent++
		}
	}
	seeNode = func(_ target, _ int) (*platform.Node, error) { return field, nil }
	focusedIn = func(int, uint32) *platform.Node { return field }
	note, mismatch := markDocumentEdited(tg, field)
	if note != "" || mismatch || unicodeSent != 0 || deleteSent != 0 {
		t.Fatalf("non-AXTextArea field should be skipped: note=%q mismatch=%v unicode=%d del=%d", note, mismatch, unicodeSent, deleteSent)
	}

	// (b) AXTextArea that rejects the space (e.g. max-length or read-only) must NOT receive Delete.
	body := &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: "12345"}
	seeNode = func(_ target, _ int) (*platform.Node, error) { return body, nil }
	focusedIn = func(int, uint32) *platform.Node { return body }
	docTextSelection = func(int, uint32, int) (int, int, bool) { return 5, 0, true }
	note, mismatch = markDocumentEdited(tg, body)
	if !mismatch || unicodeSent != 1 || deleteSent != 0 {
		t.Fatalf("rejected space must abort without Delete: note=%q mismatch=%v unicode=%d del=%d", note, mismatch, unicodeSent, deleteSent)
	}
	if !strings.Contains(note, "Delete was not sent") {
		t.Fatalf("expected warning mentioning Delete was not sent, got %q", note)
	}

	// (c) Non-empty or unreadable selection must abort before sending any key.
	unicodeSent, deleteSent = 0, 0
	docTextSelection = func(int, uint32, int) (int, int, bool) { return 1, 2, true }
	note, mismatch = markDocumentEdited(tg, body)
	if !mismatch || unicodeSent != 0 || deleteSent != 0 {
		t.Fatalf("non-empty selection must abort before sending keys: note=%q mismatch=%v unicode=%d del=%d", note, mismatch, unicodeSent, deleteSent)
	}

	// (d) Valid UTF-16 surrogate pair body: space lands at UTF-16 offset 3, Delete restores exact value.
	text := "a😀b" // UTF-16 units: 'a'(1) + '😀'(2) + 'b'(1) = 4
	caret := 3
	editedFlag := false
	unicodeSent, deleteSent = 0, 0
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: text}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		return &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: text}
	}
	docTextSelection = func(int, uint32, int) (int, int, bool) { return caret, 0, true }
	unicodeEvent = func(_ int, s string) {
		unicodeSent++
		if s == " " {
			if next, ok := insertUTF16(text, caret, " "); ok {
				text = next
				caret++
				editedFlag = true
			}
		}
	}
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyDelete {
			deleteSent++
			if text == "a😀 b" && caret == 4 {
				text = "a😀b"
				caret = 3
			}
		}
	}
	docWindowEdited = func(int, uint32) (bool, bool) { return editedFlag, true }
	note, mismatch = markDocumentEdited(tg, body)
	if mismatch || note != "" || text != "a😀b" || unicodeSent != 1 || deleteSent != 1 {
		t.Fatalf("UTF-16 dirty mark failed: note=%q mismatch=%v text=%q unicode=%d del=%d", note, mismatch, text, unicodeSent, deleteSent)
	}
}

// Finding 3: Document still reporting unmodified (and not saved on disk) must report mismatch,
// while autosaved disk match and untitled document windows are handled accurately.
func TestMarkDocumentEditedReportsUnmodifiedAndAcceptsAutosavedOrUntitled(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	body := &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: "hello"}

	var text string
	var caret int
	wireCleanSpaceDelete := func(initial string) {
		text, caret = initial, utf16Len(initial)
		seeNode = func(_ target, _ int) (*platform.Node, error) {
			return &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: text}, nil
		}
		focusedIn = func(int, uint32) *platform.Node {
			return &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: text}
		}
		docTextSelection = func(int, uint32, int) (int, int, bool) { return caret, 0, true }
		unicodeEvent = func(_ int, s string) {
			if s == " " {
				text += " "
				caret++
			}
		}
		keyEvent = func(_ int, code int, _ uint64, down bool) {
			if down && code == platform.KeyDelete && strings.HasSuffix(text, " ") {
				text = strings.TrimSuffix(text, " ")
				caret--
			}
		}
	}

	// (a) Window stays unmodified and disk still holds stale content (size mismatch skips read).
	wireCleanSpaceDelete("updated body")
	docWindowEdited = func(int, uint32) (bool, bool) { return false, true }
	reads := 0
	docStatFile = func(string) (os.FileInfo, error) { return fakeFileInfo{size: int64(len("old body"))}, nil }
	docReadFile = func(string) ([]byte, error) { reads++; return []byte("old body"), nil }
	note, mismatch := markDocumentEdited(tg, body)
	if !mismatch || !strings.Contains(note, "still reports unmodified") || reads != 0 {
		t.Fatalf("unmodified document with stale disk must warn without reading mismatched size: note=%q mismatch=%v reads=%d", note, mismatch, reads)
	}

	// (b) Window edited state unknown and disk stale -> mismatch=true.
	wireCleanSpaceDelete("updated body")
	docWindowEdited = func(int, uint32) (bool, bool) { return false, false }
	note, mismatch = markDocumentEdited(tg, body)
	if !mismatch || !strings.Contains(note, "could not confirm") {
		t.Fatalf("unknown edited state must warn and set mismatch: note=%q mismatch=%v", note, mismatch)
	}

	// (c) Autosave already flushed updated body to disk -> single disk read confirms save.
	wireCleanSpaceDelete("updated body")
	docWindowEdited = func(int, uint32) (bool, bool) { return false, true }
	reads = 0
	docStatFile = func(string) (os.FileInfo, error) { return fakeFileInfo{size: int64(len("updated body"))}, nil }
	docReadFile = func(string) ([]byte, error) { reads++; return []byte("updated body"), nil }
	note, mismatch = markDocumentEdited(tg, body)
	if mismatch || note != "" || reads != 1 {
		t.Fatalf("autosaved disk match should succeed with exactly 1 read: note=%q mismatch=%v reads=%d", note, mismatch, reads)
	}

	// (d) Untitled unsaved NSDocument (docPath == "", docWindowHasUI == true) must be marked.
	wireCleanSpaceDelete("draft text")
	docWindowPath = func(int, uint32) (string, bool) { return "", false }
	docWindowHasUI = func(int, uint32) bool { return true }
	docWindowEdited = func(int, uint32) (bool, bool) { return true, true }
	note, mismatch = markDocumentEdited(tg, body)
	if mismatch || note != "" {
		t.Fatalf("untitled document window should be dirty-marked cleanly: note=%q mismatch=%v", note, mismatch)
	}

	// (e) Ordinary non-document window (no path, no document UI) must be skipped with 0 keys.
	docWindowPath = func(int, uint32) (string, bool) { return "", false }
	docWindowHasUI = func(int, uint32) bool { return false }
	keys := 0
	unicodeEvent = func(int, string) { keys++ }
	note, mismatch = markDocumentEdited(tg, body)
	if mismatch || note != "" || keys != 0 {
		t.Fatalf("ordinary non-document window must be skipped: note=%q mismatch=%v keys=%d", note, mismatch, keys)
	}
}

// Finding 2: Once single-line edit sends keys, verification mismatch returns editUncertain
// (blocking AXSetValue fallback); unverified Cmd+A selection aborts before typing.
func TestSetSingleLineByEditNoFallbackAfterMutation(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	field := &platform.Node{ID: 10, Role: "AXTextField", Label: "Formatted", TextInput: true, Focused: true, Window: 100, Value: ""}

	// (a) Field reformats "1234" -> "1,234": must return editUncertain, never editNotAttempted.
	val := ""
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 10, Role: "AXTextField", Label: "Formatted", TextInput: true, Focused: true, Window: 100, Value: val}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		return &platform.Node{ID: 10, Role: "AXTextField", Label: "Formatted", TextInput: true, Focused: true, Window: 100, Value: val}
	}
	unicodeEvent = func(_ int, s string) {
		val += s
		if val == "1234" {
			val = "1,234"
		}
	}
	res := setSingleLineByEdit(tg, field, "1234")
	if res.err != nil || res.status != editUncertain {
		t.Fatalf("reformatted field must return editUncertain (no fallback): got %+v", res)
	}
	if !strings.Contains(res.note, "1,234") || !strings.Contains(res.note, "did not overwrite it again") {
		t.Fatalf("unexpected note for formatted field: %q", res.note)
	}

	// (b) Non-empty field where AXSelectWholeText fails and Cmd+A cannot verify selection:
	// must NOT type any replacement character.
	val = "existing"
	typed := 0
	docSelectWholeText = func(int, uint32, int) (int, bool) { return 0, false }
	docTextSelection = func(int, uint32, int) (int, int, bool) { return 0, 0, false }
	unicodeEvent = func(int, string) { typed++ }
	res = setSingleLineByEdit(tg, field, "newval")
	if res.err != nil || res.status != editNotAttempted || typed != 0 {
		t.Fatalf("unverified Cmd+A must abort before typing: res=%+v typed=%d", res, typed)
	}
}

// Finding 4: Single-line commit must verify focus left and final value still matches after unfocus.
func TestSetSingleLineByEditEndEditingChecksFocusAndFinalValue(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	field := &platform.Node{ID: 11, Role: "AXTextField", Label: "Validated", TextInput: true, Focused: true, Window: 100, Value: "valid"}

	// (a) Field stays focused after Tab (refuses end editing) -> editUncertain.
	val := "valid"
	focused := true
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 11, Role: "AXTextField", Label: "Validated", TextInput: true, Focused: focused, Window: 100, Value: val}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		if focused {
			return &platform.Node{ID: 11, Role: "AXTextField", Label: "Validated", TextInput: true, Focused: true, Window: 100, Value: val}
		}
		return &platform.Node{ID: 99, Role: "AXTextField", TextInput: true, Focused: true, Window: 100}
	}
	docSelectWholeText = func(int, uint32, int) (int, bool) { return utf16Len(val), true }
	selectedAll := true
	unicodeEvent = func(_ int, s string) {
		if selectedAll {
			val = s
			selectedAll = false
		} else {
			val += s
		}
	}
	res := setSingleLineByEdit(tg, field, "bad")
	if res.err != nil || res.status != editUncertain || !strings.Contains(res.note, "remained focused") {
		t.Fatalf("field refusing end-editing must return editUncertain: %+v", res)
	}

	// (b) Field loses focus on Tab, but reverts its displayed value -> editUncertain.
	val = "old"
	focused = true
	selectedAll = true
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyTab {
			focused = false
			val = "old" // reverted upon losing focus
		}
	}
	res = setSingleLineByEdit(tg, field, "new")
	if res.err != nil || res.status != editUncertain || !strings.Contains(res.note, `"old"`) {
		t.Fatalf("reverted value after unfocus must return editUncertain: %+v", res)
	}

	// (c) Field loses focus on Tab and keeps its committed value -> editCommitted.
	val = "old"
	focused = true
	selectedAll = true
	docElementFocused = func(int, uint32, int) (bool, bool) { return focused, true }
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyTab {
			focused = false
		}
	}
	res = setSingleLineByEdit(tg, field, "committed")
	if res.err != nil || res.status != editCommitted {
		t.Fatalf("clean Tab commit must return editCommitted: %+v", res)
	}

	// (d) Unknown focus after typing (AXUnfocus fails, AXElementFocused unknown, focusedIn nil):
	// must NOT treat unknown focus as unfocused/committed and must NOT send Tab.
	val = "old"
	selectedAll = true
	inEndPhase := false
	tabCount := 0
	docUnfocus = func(int, uint32, int) bool {
		inEndPhase = true
		return false
	}
	docElementFocused = func(int, uint32, int) (bool, bool) {
		if inEndPhase {
			return false, false // unknown
		}
		return true, true
	}
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 11, Role: "AXTextField", Label: "Validated", TextInput: true, Focused: !inEndPhase, Window: 100, Value: val}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		if inEndPhase {
			return nil // unknown
		}
		return &platform.Node{ID: 11, Role: "AXTextField", Label: "Validated", TextInput: true, Focused: true, Window: 100, Value: val}
	}
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyTab {
			tabCount++
		}
	}
	res = setSingleLineByEdit(tg, field, "nextval")
	if res.err != nil || res.status != editUncertain || tabCount != 0 {
		t.Fatalf("unknown focus during end-editing must return editUncertain with 0 Tab: res=%+v tab=%d", res, tabCount)
	}
}

// Finding 5: Stop immediately when user resumes typing, starts IME composition,
// focus becomes untold, or keys move to another window.
func TestDocEditStopsOnUserTakeoverComposingAndUnknownFocus(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	field := &platform.Node{ID: 12, Role: "AXTextField", Label: "Input", TextInput: true, Focused: true, Window: 100, Value: ""}

	// (a) User resumes typing after 2 chunks (40 of 50 characters).
	var sent []string
	val := ""
	docInFront = func(int) bool { return true }
	userIdle = func() float64 {
		if len(sent) >= 2 {
			return 0.1
		}
		return 5.0
	}
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 12, Role: "AXTextField", Label: "Input", TextInput: true, Focused: true, Window: 100, Value: val}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		return &platform.Node{ID: 12, Role: "AXTextField", Label: "Input", TextInput: true, Focused: true, Window: 100, Value: val}
	}
	tabSent := 0
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyTab {
			tabSent++
		}
	}
	unicodeEvent = func(_ int, s string) {
		sent = append(sent, s)
		val += s
	}
	res := setSingleLineByEdit(tg, field, strings.Repeat("a", 50))
	if res.err == nil || !strings.Contains(res.err.Error(), "user resumed working") {
		t.Fatalf("expected error on user takeover mid-typing, got %+v", res)
	}
	if len(sent) != 2 || tabSent != 0 {
		t.Fatalf("expected stop after 2 chunks with no Tab, got sent=%v tab=%d", sent, tabSent)
	}

	// (b) User begins IME composing right after typing finishes -> stops before unfocus/Tab.
	sent = nil
	val = ""
	docInFront = func(int) bool { return false }
	userIdle = func() float64 { return 5.0 }
	composing = func(int) bool { return val == "hi" }
	res = setSingleLineByEdit(tg, field, "hi")
	if res.err != nil || res.status != editUncertain || tabSent != 0 {
		t.Fatalf("IME composing after typing must stop before Tab with editUncertain: res=%+v tab=%d", res, tabSent)
	}

	// (c) Focus becomes untold right after markDocumentEdited sends space -> never sends Delete.
	body := &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: "abc"}
	composing = func(int) bool { return false }
	bodyText := "abc"
	bodyCaret := 3
	focusKnown := true
	deleteSent := 0
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: focusKnown, Window: 100, Value: bodyText}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		if focusKnown {
			return &platform.Node{ID: 2, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: bodyText}
		}
		return nil
	}
	docTextSelection = func(int, uint32, int) (int, int, bool) { return bodyCaret, 0, true }
	unicodeEvent = func(_ int, s string) {
		if s == " " {
			bodyText += " "
			bodyCaret++
			focusKnown = false // focus becomes untold right after space
		}
	}
	keyEvent = func(_ int, code int, _ uint64, down bool) {
		if down && code == platform.KeyDelete {
			deleteSent++
		}
	}
	note, mismatch := markDocumentEdited(tg, body)
	if !mismatch || deleteSent != 0 || !strings.Contains(note, "could not confirm keyboard focus") {
		t.Fatalf("untold focus after space must abort before Delete: note=%q mismatch=%v del=%d", note, mismatch, deleteSent)
	}

	// (d) Multi-line writePlainLines: user starts IME composing right after line 1.
	// Return and line 2 must never be sent, and the error must report 1 of 2 lines typed.
	multilineBody := &platform.Node{ID: 3, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: ""}
	written := ""
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 3, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: written}, nil
	}
	ff := &fakeField{}
	origComposing := composing
	composing = func(int) bool { return len(ff.writes) >= 1 }
	// Use a small custom textField that mirrors writes into `written` so valueContains succeeds on line 1.
	mlField := &multilineSpyField{onInsert: func(line string) { written += line; ff.writes = append(ff.writes, "insert:"+line) }, onEnter: func() { ff.writes = append(ff.writes, "enter") }}
	_, _, mlErr := writePlainLines(mlField, tg, multilineBody, "first line\nsecond line")
	composing = origComposing
	if mlErr == nil || !strings.Contains(mlErr.Error(), "1 of 2 lines were typed") {
		t.Fatalf("expected multi-line write to stop after line 1 on IME composing, got err=%v writes=%v", mlErr, ff.writes)
	}
	if len(ff.writes) != 1 || ff.writes[0] != "insert:first line" {
		t.Fatalf("expected only line 1 inserted with no Return/line 2, got %v", ff.writes)
	}
}

type multilineSpyField struct {
	onInsert func(string)
	onEnter  func()
}

func (m *multilineSpyField) insert(line string) error { m.onInsert(line); return nil }
func (m *multilineSpyField) splice(line string) error { m.onInsert(line); return nil }
func (m *multilineSpyField) ready() error             { return nil }
func (m *multilineSpyField) keys(line string) error   { m.onInsert(line); return nil }
func (m *multilineSpyField) enter() error             { m.onEnter(); return nil }

// Verifies that chunked typeStrings (without t.stays, e.g. editor key fallback) checks
// user takeover and IME composition before every 20-unit chunk and reports exact progress.
func TestTypeStringsStopsBetweenChunksOnUserTakeover(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	longText := strings.Repeat("汉", 45) // 3 chunks: 20 + 20 + 5

	// (a) IME composition starts right after chunk 1.
	var chunks []string
	unicodeEvent = func(_ int, s string) { chunks = append(chunks, s) }
	composing = func(int) bool { return len(chunks) >= 1 }
	err := typeStrings(tg, longText)
	if err == nil || !strings.Contains(err.Error(), "20 of the 45 characters were typed") {
		t.Fatalf("expected stop after first 20-char chunk on IME composing, got err=%v chunks=%d", err, len(chunks))
	}
	if len(chunks) != 1 {
		t.Fatalf("expected exactly 1 chunk sent before stop, got %d", len(chunks))
	}

	// (b) User resumes physical input in the frontmost target app right after chunk 1.
	chunks = nil
	composing = func(int) bool { return false }
	docInFront = func(int) bool { return true }
	userIdle = func() float64 {
		if len(chunks) >= 1 {
			return 0.1
		}
		return 5.0
	}
	err = typeStrings(tg, longText)
	if err == nil || !strings.Contains(err.Error(), "user resumed working") || !strings.Contains(err.Error(), "20 of the 45 characters were typed") {
		t.Fatalf("expected stop after first chunk on user takeover, got err=%v chunks=%d", err, len(chunks))
	}
	if len(chunks) != 1 {
		t.Fatalf("expected exactly 1 chunk sent before stop, got %d", len(chunks))
	}
}

// Verifies that when an editor accepts splice without reflecting the text during readback
// wait and the user starts composing during that wait before falling back to key events,
// zero fallback chunks are sent.
func TestWritePlainLinesStopsBeforeKeysFallbackOnUserTakeover(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	body := &platform.Node{ID: 4, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: "old"}

	spliced := false
	userActive := false
	seeCallsAfterSplice := 0
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		if spliced {
			seeCallsAfterSplice++
			if seeCallsAfterSplice >= 2 {
				userActive = true // user starts composing during the valueContains readback poll
			}
		}
		return &platform.Node{ID: 4, Role: "AXTextArea", TextInput: true, Focused: true, Window: 100, Value: "old"}, nil
	}
	composing = func(int) bool { return userActive }
	keysCalls := 0
	f := &rejectDirectField{
		onSplice: func() { spliced = true },
		onKeys:   func(string) { keysCalls++ },
	}
	_, _, err := writePlainLines(f, tg, body, "replacement text")
	if err == nil || !strings.Contains(err.Error(), "nothing was typed") {
		t.Fatalf("expected abort before keys fallback when user started composing during readback wait, got err=%v keysCalls=%d", err, keysCalls)
	}
	if seeCallsAfterSplice < 2 || keysCalls != 0 {
		t.Fatalf("expected readback poll before abort and 0 key fallback sends, got reads=%d keysCalls=%d", seeCallsAfterSplice, keysCalls)
	}
}

// Verifies that setSingleLineByEdit sends non-password text in 20-UTF-16-unit chunks
// rather than falling into password char-by-char mode, while still checking guardDocEditKey
// before each chunk and preserving char-by-char sending for password fields.
func TestSetSingleLineByEditUsesChunkedTypeStrings(t *testing.T) {
	setupDocEditHooks(t)
	tg := makeDocTarget()
	field := &platform.Node{ID: 12, Role: "AXTextField", Label: "URL", TextInput: true, Focused: true, Window: 100, Value: ""}
	text := "https://example.com/very/long/url/path?foo=bar&baz=12345" // 56 ASCII chars -> 3 chunks (20+20+16)

	val := ""
	focused := true
	var chunks []string
	unicodeEvent = func(_ int, s string) {
		chunks = append(chunks, s)
		val += s
	}
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 12, Role: "AXTextField", Label: "URL", TextInput: true, Focused: focused, Window: 100, Value: val}, nil
	}
	focusedIn = func(int, uint32) *platform.Node {
		if !focused {
			return nil
		}
		return &platform.Node{ID: 12, Role: "AXTextField", Label: "URL", TextInput: true, Focused: true, Window: 100, Value: val}
	}
	docUnfocus = func(int, uint32, int) bool { focused = false; return true }
	docElementFocused = func(int, uint32, int) (bool, bool) { return focused, true }

	res := setSingleLineByEdit(tg, field, text)
	if res.err != nil || res.status != editCommitted {
		t.Fatalf("expected editCommitted, got %+v", res)
	}
	if len(chunks) != 3 || chunks[0] != text[:20] || chunks[1] != text[20:40] || chunks[2] != text[40:] {
		t.Fatalf("expected 3 chunks of <=20 UTF-16 units for non-password single-line field, got %d chunks: %q", len(chunks), chunks)
	}

	// Password fields with t.stays must remain strictly 1 char per event even if chunkedStays is set.
	pwField := &platform.Node{ID: 13, Role: "AXTextField", Sub: "AXSecureTextField", TextInput: true, Focused: true, Window: 100}
	pwTarget := makeDocTarget()
	pwTarget.field = pwField
	pwTarget.stays = func() error { return nil }
	pwTarget.chunkedStays = true
	var pwChunks []string
	unicodeEvent = func(_ int, s string) { pwChunks = append(pwChunks, s) }
	if err := typeStrings(pwTarget, "hunter2"); err != nil {
		t.Fatalf("password typeStrings failed: %v", err)
	}
	if len(pwChunks) != 7 {
		t.Fatalf("password field must send 1 char per event, got %d chunks: %q", len(pwChunks), pwChunks)
	}
}

type rejectDirectField struct {
	onSplice func()
	onKeys   func(string)
}

func (r *rejectDirectField) insert(string) error { return errors.New("refused") }
func (r *rejectDirectField) splice(string) error {
	if r.onSplice != nil {
		r.onSplice()
	}
	return nil // accepted, triggering the 600ms valueContains readback wait
}
func (r *rejectDirectField) ready() error        { return nil }
func (r *rejectDirectField) keys(s string) error { r.onKeys(s); return nil }
func (r *rejectDirectField) enter() error        { return nil }

// Regression test for multi-window apps (e.g. Chrome on Windows and macOS): typing or
// composing in another window of the same process must NOT block background accessibility
// writes to the agent's window, while typing or composing in the target window (or a dialog
// owned by it) must still stop immediately.
func TestCheckUserTakeoverScopedToTargetWindow(t *testing.T) {
	setupDocEditHooks(t)
	tg := target{
		app: platform.App{PID: 4242, Name: "Chrome"},
		win: platform.Window{ID: 100, Title: "Agent"},
	}
	field := &platform.Node{ID: 5, Role: "AXTextField", TextInput: true, Web: true, Window: 100, Value: ""}

	// (a) Windows path: user actively typing in Chrome window 200 while agent writes to window 100.
	docInFront = func(int) bool { return true }
	userIdle = func() float64 { return 0.1 }
	composing = func(int) bool { return false }
	keyboardWindow = func() uint32 { return 200 }
	fgKeyboardIn = func(_ int, wid uint32) bool { return wid == 200 }

	if err := checkUserTakeover(tg); err != nil {
		t.Fatalf("Windows: typing in another window (200) must not block target window (100), got %v", err)
	}
	written := ""
	seeNode = func(_ target, _ int) (*platform.Node, error) {
		return &platform.Node{ID: 5, Role: "AXTextField", TextInput: true, Web: true, Window: 100, Value: written}, nil
	}
	ml := &multilineSpyField{onInsert: func(s string) { written += s }}
	if _, _, err := writePlainLines(ml, tg, field, "陈默然"); err != nil || written != "陈默然" {
		t.Fatalf("Windows: writePlainLines to background window 100 failed while user typed in 200: err=%v written=%q", err, written)
	}

	// (b) Windows path: user composing with IME in window 200 must not block window 100.
	userIdle = func() float64 { return 5.0 }
	composing = func(int) bool { return true }
	if err := checkUserTakeover(tg); err != nil {
		t.Fatalf("Windows: IME composing in another window (200) must not block target window (100), got %v", err)
	}

	// (c) Windows path: user typing in target window 100 itself MUST stop.
	userIdle = func() float64 { return 0.1 }
	composing = func(int) bool { return false }
	keyboardWindow = func() uint32 { return 100 }
	fgKeyboardIn = func(_ int, wid uint32) bool { return wid == 100 }
	if err := checkUserTakeover(tg); !errors.Is(err, errUserTakeover) {
		t.Fatalf("Windows: typing in target window (100) must stop, got %v", err)
	}

	// (d) Windows path: user typing in a modal dialog (300) owned by window 100 MUST stop.
	keyboardWindow = func() uint32 { return 300 }
	fgKeyboardIn = func(_ int, wid uint32) bool { return wid == 100 } // same rootOwner
	if err := checkUserTakeover(tg); !errors.Is(err, errUserTakeover) {
		t.Fatalf("Windows: typing in dialog owned by target window (100) must stop, got %v", err)
	}

	// (e) macOS path (keyboardWindow == 0): user typing/composing in independent window 200
	// must NOT block target window 100.
	keyboardWindow = func() uint32 { return 0 }
	docFocusedWindow = func(int) uint32 { return 200 }
	userIdle = func() float64 { return 0.1 }
	composing = func(int) bool { return true }
	if err := checkUserTakeover(tg); err != nil {
		t.Fatalf("macOS: typing/composing in another window (200) must not block target window (100), got %v", err)
	}

	// (f) macOS path: user typing in target window 100, a sheet/dialog belonging to 100,
	// or unknown focused window (0), MUST stop.
	composing = func(int) bool { return false }
	for _, fw := range []uint32{100, 0} {
		docFocusedWindow = func(int) uint32 { return fw }
		if err := checkUserTakeover(tg); !errors.Is(err, errUserTakeover) {
			t.Fatalf("macOS: typing with focused window %d must stop target window 100, got %v", fw, err)
		}
	}
	docFocusedWindow = func(int) uint32 { return 300 }
	docBelongsTo = func(_ int, wid, other uint32) bool { return wid == 100 && other == 300 }
	if err := checkUserTakeover(tg); !errors.Is(err, errUserTakeover) {
		t.Fatalf("macOS: typing in sheet/dialog belonging to target window 100 must stop, got %v", err)
	}
	docBelongsTo = func(int, uint32, uint32) bool { return false }

	// (g) Target with no specific window (wid == 0) still stops at process level.
	noWin := target{app: platform.App{PID: 4242, Name: "Chrome"}}
	keyboardWindow = func() uint32 { return 200 }
	fgKeyboardIn = func(int, uint32) bool { return false }
	if err := checkUserTakeover(noWin); !errors.Is(err, errUserTakeover) {
		t.Fatalf("target with wid==0 must fall back to process-level check, got %v", err)
	}
}
