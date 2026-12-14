package platform

import "regexp"

var typeName = regexp.MustCompile(`^[A-Z]\w*(\.[A-Z]\w*)*\.[A-Z]\w*[a-z]\w*$`)

// TypeName reports a name that is the type of the object behind an item, as WPF gives it to
// items without one of their own: System.Data.DataRowView.
func TypeName(s string) bool { return typeName.MatchString(s) }
