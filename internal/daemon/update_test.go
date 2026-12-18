package daemon

import (
	"testing"

	"ucu/internal/engine"
)

func TestRecordStartRefusedWhileUpdating(t *testing.T) {
	t.Setenv("UCU_HOME", t.TempDir())
	d := &daemon{eng: engine.New(nil)}
	d.updating.Store(true)
	resp := d.answer(Request{Op: "record_start", Name: "demo"}, nil)
	if resp.Error == "" {
		t.Fatalf("record_start succeeded during update: %+v", resp)
	}
	if d.eng.Recording() {
		t.Fatal("recording became active while update was in progress")
	}
}
