package control

import (
	"reflect"
	"testing"
)

func TestPromptSpecLayout(t *testing.T) {
	approval := []button{{label: "Always Deny", style: "destructive", extra: true}, {label: "Deny"},
		{label: "Allow for This Session", style: "primary"}, {label: "Always Allow", extra: true}}
	s := promptSpec("t", "m", "", "", "", approval, 2, 0)
	if !reflect.DeepEqual(s.Row, []int{2, 1}) || !reflect.DeepEqual(s.More, []int{3, 0}) || !reflect.DeepEqual(s.Danger, []int{0}) {
		t.Errorf("approval: row %v more %v danger %v", s.Row, s.More, s.Danger)
	}
	s = promptSpec("t", "m", "", "", "", []button{{label: "Cancel"}, {label: "Go Ahead Now"}}, 1, 2)
	if !reflect.DeepEqual(s.Row, []int{0, 1}) || s.More != nil {
		t.Errorf("countdown keeps Cancel first: row %v more %v", s.Row, s.More)
	}
}
