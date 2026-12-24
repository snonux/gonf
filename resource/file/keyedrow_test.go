package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/gonf/resource"
	. "git.buetow.org/gonf/resource/options"
)

// editRows applies opts through a plan to a table and returns the result.
func editRows(t *testing.T, table string, opts ...FileOption) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "table")
	if err := os.WriteFile(path, []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	applyThroughPlan(t, path, opts...)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestKeyedRow(t *testing.T) {
	const row = "/var/log/a root:wheel 600 5 1024 * Z"
	for name, tc := range map[string]struct{ table, want string }{
		"missing":          {"x 1\n", "x 1\n" + row + "\n"},
		"aligned with tab": {"/var/log/a\t\troot:wheel\t600  5     1024  *     Z\nx 1\n", "/var/log/a\t\troot:wheel\t600  5     1024  *     Z\nx 1\n"},
		"other column":     {"/var/log/a\troot:wheel\t600 9 1024 * Z\nx 1\n", row + "\nx 1\n"},
		"column missing":   {"/var/log/a root:wheel 600 5 1024 *\n", row + "\n"},
		"twice":            {"/var/log/a 600 9 1 *\nx 1\n/var/log/a 600 8 1 *\n", row + "\nx 1\n"},
		"longer names":     {"/var/log/a.old 600 9 1 *\n/var/log/ab 600 9 1 *\n", "/var/log/a.old 600 9 1 *\n/var/log/ab 600 9 1 *\n" + row + "\n"},
		"comment":          {"#/var/log/a 600 9 1 *\n\n", "#/var/log/a 600 9 1 *\n\n" + row + "\n"},
		"indented":         {"  /var/log/a 600 9 1 *\n", row + "\n"},
	} {
		if got := editRows(t, tc.table, WithKeyedRow(row)); got != tc.want {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}

// Rows and prefix keys can be edited together, and several rows at once.
func TestKeyedRowNextToOtherEdits(t *testing.T) {
	got := editRows(t, "b 1\na 1\nset=1\ngone\n",
		WithKeyedRow("a 2"), WithKeyedRow("ab 3"), WithKeyedRow("b  1"), WithKeyedLine("set=", "set=2"), WithoutLine("gone"), WithLine("new"))
	if want := "b 1\na 2\nset=2\nab 3\nnew\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestKeyedRowRefusals(t *testing.T) {
	for want, opts := range map[string][]FileOption{
		"requires a row with a first column":                   {WithKeyedRow("  ")},
		"a comment is no row":                                  {WithKeyedRow("# a 1")},
		"the line must start with its key":                     {WithKeyedRow(" a 1")},
		"must not contain a line break":                        {WithKeyedRow("a 1\nb 2")},
		`WithKeyedRow "a" is declared with two different`:      {WithKeyedRow("a 1"), WithKeyedRow("a 2")},
		`keys "a" and "ab=" overlap`:                           {WithKeyedRow("a 1"), WithKeyedLine("ab=", "ab=1")},
		`"a 3" starts with WithKeyedRow key "a"`:               {WithKeyedRow("a 1"), WithLine("a 3")},
		`WithKeyedRow key "a" prefixes line "a 3" of WithBloc`: {WithKeyedRow("a 1"), WithBlock("b", "a 3")},
	} {
		_, err := build("/f", opts...)
		wantError(t, err, want)
	}
	for name, opts := range map[string][]FileOption{
		"the same row twice":  {WithKeyedRow("a 1"), WithKeyedRow("a 1")},
		"a line like the key": {WithKeyedRow("a 1"), WithLine("ab 3"), WithBlock("b", "abc")},
	} {
		if _, err := build("/f", opts...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFirstColumn(t *testing.T) {
	for row, want := range map[string]string{"": "", " \t": "", "a": "a", "a b": "a", "\ta\tb c": "a"} {
		if got := resource.FirstColumn(row); got != want {
			t.Errorf("FirstColumn(%q) = %q, want %q", row, got, want)
		}
	}
	if strings.Contains(resource.FirstColumn("a\u00a0b c"), " ") {
		t.Error("only blanks and tabs separate columns")
	}
}
