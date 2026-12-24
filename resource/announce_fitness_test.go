package resource_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	opt "git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/internal/pending"
	"git.buetow.org/gonf/internal/testapply"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/dir"
	"git.buetow.org/gonf/resource/file"
	"git.buetow.org/gonf/resource/link"
)

// TestChangesAreAnnouncedFirst is the counterpart of TestDryRunFitness for
// resource.Changing. A change gate only survives a crash when its watched
// resource is announced before anything of it changes, so every way in which
// a kind changes the file system is driven here, and at the first
// announcement of an id its path must still look as it did before the apply.
// The kinds that run commands announce through resource.Mutate and
// resource.Converge (TestCommandsAreAnnouncedFirst).
func TestChangesAreAnnouncedFirst(t *testing.T) {
	const text = "content"
	write := func(t *testing.T, path string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	kinds := map[string]func(t *testing.T, tmp string) (ids []string){
		"file created": func(t *testing.T, tmp string) []string {
			return []string{file.Present(filepath.Join(tmp, "f"), opt.WithContent(text)).ID()}
		},
		"file created with its parents": func(t *testing.T, tmp string) []string {
			return []string{file.Present(filepath.Join(tmp, "d", "f"), opt.WithContent(text), opt.WithParents).ID()}
		},
		"file replaced": func(t *testing.T, tmp string) []string {
			return []string{file.Present(write(t, filepath.Join(tmp, "f")), opt.WithContent(text)).ID()}
		},
		"file line added": func(t *testing.T, tmp string) []string {
			return []string{file.Present(write(t, filepath.Join(tmp, "f")), opt.WithLine(text)).ID()}
		},
		"file removed": func(t *testing.T, tmp string) []string {
			return []string{file.Absent(write(t, filepath.Join(tmp, "f"))).ID()}
		},
		"file attributes": func(t *testing.T, tmp string) []string {
			return []string{file.PresentEnsure(write(t, filepath.Join(tmp, "f")), opt.WithMode(0o640)).ID()}
		},
		"dir created": func(t *testing.T, tmp string) []string {
			return []string{dir.Present(filepath.Join(tmp, "d")).ID()}
		},
		"dir removed": func(t *testing.T, tmp string) []string {
			return []string{dir.Absent(filepath.Dir(write(t, filepath.Join(tmp, "d", "f"))), opt.WithPrune).ID()}
		},
		"tree copied and pruned": func(t *testing.T, tmp string) []string {
			src, dst := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
			write(t, filepath.Join(src, "sub", "f"))
			if err := os.Symlink("sub/f", filepath.Join(src, "zz")); err != nil {
				t.Fatal(err)
			}
			stale := write(t, filepath.Join(dst, "stale"))
			dir.Present(dst, opt.WithSource(src), opt.WithPrune)
			return []string{
				"Directory[" + filepath.Join(dst, "sub") + "]", "File[" + filepath.Join(dst, "sub", "f") + "]",
				"File[" + stale + "]",
			}
		},
		"tree excluded": func(t *testing.T, tmp string) []string {
			src, dst := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
			write(t, filepath.Join(src, "f"))
			gone := write(t, filepath.Join(dst, "gone"))
			dir.Present(dst, opt.WithSource(src), opt.WithPrune, opt.WithExclude("*.keep"))
			return []string{"File[" + gone + "]"}
		},
		"glob pruned": func(t *testing.T, tmp string) []string {
			src, dst := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
			write(t, filepath.Join(src, "f.txt"))
			gone := write(t, filepath.Join(dst, "gone.txt"))
			dir.Present(dst, opt.WithSourceGlob(filepath.Join(src, "*.txt")), opt.WithPrune)
			return []string{"File[" + gone + "]"}
		},
		"symlink created": func(t *testing.T, tmp string) []string {
			return []string{link.Present(filepath.Join(tmp, "l"), opt.WithSymlink(write(t, filepath.Join(tmp, "f")))).ID()}
		},
		"symlink repointed": func(t *testing.T, tmp string) []string {
			path := filepath.Join(tmp, "l")
			if err := os.Symlink("elsewhere", path); err != nil {
				t.Fatal(err)
			}
			return []string{link.Present(path, opt.WithSymlink(write(t, filepath.Join(tmp, "f")))).ID()}
		},
		"symlink replacing a file": func(t *testing.T, tmp string) []string {
			path := write(t, filepath.Join(tmp, "l"))
			return []string{link.Present(path, opt.WithSymlink(write(t, filepath.Join(tmp, "f")))).ID()}
		},
		"hardlink created": func(t *testing.T, tmp string) []string {
			return []string{link.Present(filepath.Join(tmp, "l"), opt.WithHardlink(write(t, filepath.Join(tmp, "f")))).ID()}
		},
		"hardlink replacing a file": func(t *testing.T, tmp string) []string {
			path := write(t, filepath.Join(tmp, "l"))
			return []string{link.Present(path, opt.WithHardlink(write(t, filepath.Join(tmp, "f")))).ID()}
		},
		"link removed": func(t *testing.T, tmp string) []string {
			return []string{link.Absent(write(t, filepath.Join(tmp, "l"))).ID()}
		},
	}
	for name, declare := range kinds {
		t.Run(name, func(t *testing.T) {
			resource.ResetForTest()
			t.Cleanup(resource.ResetForTest)
			ids := declare(t, t.TempDir())
			before := map[string]string{}
			for _, id := range ids {
				before[id] = lookAt(id)
			}
			seen := map[string]bool{}
			stop := pending.Observe(pending.Observer{Changing: func(id string) {
				if want, tracked := before[id]; tracked && !seen[id] && lookAt(id) != want {
					t.Errorf("%s was announced after it changed: %s, was %s", id, lookAt(id), want)
				}
				seen[id] = true
			}})
			defer stop()
			if err := testapply.Apply(); err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				if lookAt(id) == before[id] {
					t.Errorf("%s did not change, so this case proves nothing", id)
				}
				if !seen[id] {
					t.Errorf("%s was not announced", id)
				}
			}
		})
	}
}

// lookAt describes what is at the path of id (Type[path]).
func lookAt(id string) string {
	path := strings.TrimSuffix(id[strings.Index(id, "[")+1:], "]")
	info, err := os.Lstat(path)
	if err != nil {
		return "missing"
	}
	target, _ := os.Readlink(path)
	data, _ := os.ReadFile(path)
	inode := uint64(0)
	if st, ok := info.Sys().(*syscall.Stat_t); ok && info.Mode().IsRegular() {
		inode = uint64(st.Ino) // tells a hard link from the file it replaced
	}
	return fmt.Sprintf("%v target=%q content=%q inode=%d", info.Mode(), target, data, inode)
}

// announcedAction is a resource.Action that notes when it runs.
type announcedAction struct{ run func() error }

func (a announcedAction) Do() error                   { return a.run() }
func (announcedAction) Describe() (would, did string) { return "act", "acted" }

func TestCommandsAreAnnouncedFirst(t *testing.T) {
	var order []string
	act := func() error { order = append(order, "act"); return nil }
	for name, apply := range map[string]func() error{
		"Mutate":   func() error { return resource.Mutate("X[a]", "act", act) },
		"Converge": func() error { return resource.Converge("X[a]", []resource.Action{announcedAction{act}}, false) },
	} {
		t.Run(name, func(t *testing.T) {
			resource.ResetForTest()
			t.Cleanup(resource.ResetForTest)
			defer pending.Observe(pending.Observer{Changing: func(id string) { order = append(order, id) }})()
			order = nil
			if err := apply(); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(order, " "); !strings.HasPrefix(got, "X[a] act") {
				t.Errorf("order: %s", got)
			}
			order = nil
			resource.SetDryRun(true)
			if err := apply(); err != nil || len(order) != 0 {
				t.Errorf("a dry run did %v, %v", order, err)
			}
		})
	}
}
