package plan

import "testing"

// TestRequiredVersionNativePatterns pins which ops declare schema v33: only
// those an older destination would misinterpret.
func TestRequiredVersionNativePatterns(t *testing.T) {
	t.Parallel()
	lines := FilePayload{AddLines: []string{"a"}}
	with := func(op Op, change func(*Op)) Op {
		change(&op)
		return op
	}
	for _, tc := range []struct {
		name string
		op   Op
		want int
	}{
		{"line edit naming every attribute", owned(lines), VersionConfigSet},
		{"line edit without mode", with(owned(lines), func(op *Op) { op.Mode = "" }), VersionNativePatterns},
		{"line edit without owner", with(owned(lines), func(op *Op) { op.Owner = "" }), VersionNativePatterns},
		{"line edit without group", with(owned(lines), func(op *Op) { op.Group = "" }), VersionNativePatterns},
		{"content without attributes", Op{Op: KindFile, Path: "/f", Payload: FilePayload{HasContent: true}}, VersionConfigSet},
		{"absent file with lines", Op{Op: KindFile, Path: "/f", Absent: true, Payload: lines}, VersionConfigSet},
		{"line payload on another kind", Op{Op: KindDir, Path: "/d", Payload: lines}, VersionConfigSet},
	} {
		if got := RequiredVersion([]Op{tc.op}); got != tc.want {
			t.Errorf("%s: RequiredVersion = %d, want %d", tc.name, got, tc.want)
		}
	}
}
