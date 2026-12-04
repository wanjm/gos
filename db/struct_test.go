package db

import "testing"

// TestParseMethodName covers bootstrap collection method suffixes.
// Set and Map are stripped before a trailing s, so a set name is not read as a slice.
func TestParseMethodName(t *testing.T) {
	cases := []struct {
		name string
		kind int
		want string
	}{
		{name: "UserIds", kind: colMethodSlice, want: "UserId"},
		{name: "UserIdMap", kind: colMethodMap, want: "UserId"},
		{name: "UserIdSet", kind: colMethodSet, want: "UserId"},
		{name: "Set", kind: colMethodNone, want: ""},
	}
	for _, tc := range cases {
		got, kind := parseMethodName(tc.name)
		if got != tc.want || kind != tc.kind {
			t.Fatalf("parseMethodName(%q)=%q,%d want %q,%d", tc.name, got, kind, tc.want, tc.kind)
		}
	}
}
