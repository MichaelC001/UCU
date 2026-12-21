//go:build darwin

package platform

import "testing"

func TestDocumentStatusTitleMatching(t *testing.T) {
	for _, wantTrue := range []string{"document actions", "Document Actions", "文稿操作", "文件動作", "書類アクション"} {
		if !axIsDocActionsDesc(wantTrue) {
			t.Errorf("axIsDocActionsDesc(%q) = false, want true", wantTrue)
		}
	}
	for _, wantFalse := range []string{"", "document", "Document Info", "Document Settings", "PDF document"} {
		if axIsDocActionsDesc(wantFalse) {
			t.Errorf("axIsDocActionsDesc(%q) = true, want false", wantFalse)
		}
	}

	for _, wantTrue := range []string{"Edited", "edited", " Edited ", "已编辑", "已編輯", "編集済み"} {
		if !axIsEditedStatusTitle(wantTrue) {
			t.Errorf("axIsEditedStatusTitle(%q) = false, want true", wantTrue)
		}
	}
	for _, wantFalse := range []string{"", " ", "Locked", "已锁定", "Shared", "共享", "Shared (View Only)", "Shared (Offline)", "Suggested", "PDF", "Read Only", "Untitled"} {
		if axIsEditedStatusTitle(wantFalse) {
			t.Errorf("axIsEditedStatusTitle(%q) = true, want false", wantFalse)
		}
	}
}
