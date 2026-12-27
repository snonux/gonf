package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunNoOutput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lodge.go"), []byte("package lodge\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const out = "desc_gen.go"
	path := filepath.Join(dir, out)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(dir, out, true); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Errorf("check of empty output = %v, want out of date", err)
	}
	if got, err := os.ReadFile(path); err != nil || len(got) != 0 {
		t.Fatalf("check changed the empty file: %q, %v", got, err)
	}
	if err := run(dir, out, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected generation to remove stale file, got %v", err)
	}
	if err := run(dir, out, true); err != nil {
		t.Fatalf("check after removal: %v", err)
	}
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	if err := run(dir, out, true); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Errorf("check of dangling link = %v, want out of date", err)
	}
	if got, err := os.Readlink(path); err != nil || got != "missing" {
		t.Fatalf("check changed the link: %q, %v", got, err)
	}
}

func TestRunRelativeOutput(t *testing.T) {
	for _, tc := range []struct{ input, output string }{
		{"lodge.go", "./desc_gen.go"},
		{"lodge_linux.go", "./desc_linux.go"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			dir := t.TempDir()
			const src = `package recipe
type Lodge struct{}
// Clean sweeps the lodge.
func (Lodge) Clean() {}
`
			if err := os.WriteFile(filepath.Join(dir, tc.input), []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.input == "lodge_linux.go" {
				if err := run(dir, "./desc_gen.go", false); err == nil || !strings.Contains(err.Error(), "builds everywhere") {
					t.Fatalf("want refusal of platform-independent output, got %v", err)
				}
			}
			var first []byte
			for i := 1; i <= 3; i++ {
				if err := run(dir, tc.output, false); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(dir, tc.output))
				if err != nil {
					t.Fatalf("generation %d: %v", i, err)
				}
				if i == 1 {
					if !bytes.Contains(got, []byte(`func (Lodge) DescClean() string { return "Sweeps the lodge" }`)) {
						t.Fatalf("missing companion in %s", got)
					}
					first = got
				} else if !bytes.Equal(first, got) {
					t.Fatalf("generation %d changed the output: %s", i, got)
				}
				if err := run(dir, tc.output, true); err != nil {
					t.Errorf("check after generation %d: %v", i, err)
				}
			}
		})
	}
}

func TestRunOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	const src = "package recipe\ntype Lodge struct{}\n// Clean sweeps the lodge.\nfunc (Lodge) Clean() {}\n"
	if err := os.WriteFile("lodge.go", []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "desc_gen.go")
	if err := run(".", output, false); err != nil {
		t.Fatal(err)
	}
	if err := run(".", output, true); err != nil {
		t.Fatal(err)
	}
	// With output in a different directory the hand-written DescClean
	// must win even though its filename matches the output's basename.
	const manual = "package recipe\nfunc (Lodge) DescClean() string { return \"Sweep\" }\n"
	if err := os.WriteFile(output, []byte(manual), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(parent, "sub"), "alias"); err != nil {
		t.Fatal(err)
	}
	other := "alias/../desc_gen.go"
	if err := run(".", other, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("unexpected second output: %v", err)
	}
	if got, err := os.ReadFile(output); err != nil || string(got) != manual {
		t.Fatalf("hand-written companion changed: %q, %v", got, err)
	}
}
