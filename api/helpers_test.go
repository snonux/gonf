package api

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"git.buetow.org/gonf/api/options"
	"git.buetow.org/gonf/plan"
	"git.buetow.org/gonf/resource"
)

func TestExpandAndHome(t *testing.T) {
	t.Setenv("HOME", "/tmp/gonf-home-test")
	if got := Expand("~"); got != "/tmp/gonf-home-test" {
		t.Fatalf("Expand(~) = %q", got)
	}
	if got := Expand("~/foo/bar"); got != "/tmp/gonf-home-test/foo/bar" {
		t.Fatalf("Expand(~/foo/bar) = %q", got)
	}
	if got := Home(".config", "helix"); got != "/tmp/gonf-home-test/.config/helix" {
		t.Fatalf("Home = %q", got)
	}
}

// TestExpandAndHomeCleanHome: a controller HOME with a trailing slash (or
// HOME=/) never leaks a separator into Expand("~") or doubles one in
// Expand("~/a") and Home (task fb).
func TestExpandAndHomeCleanHome(t *testing.T) {
	cases := []struct{ home, tilde, sub string }{
		{"/tmp/x/", "/tmp/x", "/tmp/x/a"},
		{"/tmp//x//", "/tmp/x", "/tmp/x/a"},
		{"/", "/", "/a"},
	}
	for _, tc := range cases {
		t.Setenv("HOME", tc.home)
		if got := Expand("~"); got != tc.tilde {
			t.Errorf("HOME=%q: Expand(~) = %q, want %q", tc.home, got, tc.tilde)
		}
		if got := Expand("~/a"); got != tc.sub {
			t.Errorf("HOME=%q: Expand(~/a) = %q, want %q", tc.home, got, tc.sub)
		}
		if got := Home("a"); got != tc.sub {
			t.Errorf("HOME=%q: Home(a) = %q, want %q", tc.home, got, tc.sub)
		}
	}
	// "~user" is not a home reference: it stays literal (cleaned).
	if got := Expand("~a/b/"); got != "~a/b" {
		t.Errorf("Expand(~a/b/) = %q, want ~a/b", got)
	}
}

func TestAndOr(t *testing.T) {
	linux := func(f Facts) bool { return f.GOOS == "linux" }
	fedora := ProfileIs("fedora")

	if !And(linux, fedora)(Facts{GOOS: "linux", Profile: "fedora"}) {
		t.Fatal("And should pass")
	}
	if And(linux, fedora)(Facts{GOOS: "darwin", Profile: "fedora"}) {
		t.Fatal("And should fail on darwin")
	}
	if !Or(linux, fedora)(Facts{GOOS: "darwin", Profile: "fedora"}) {
		t.Fatal("Or should pass on fedora")
	}
	if Or(linux, fedora)(Facts{GOOS: "darwin", Profile: "rocky"}) {
		t.Fatal("Or should fail")
	}
}

func TestAggregate(t *testing.T) {
	ResetTasks()
	resource.ResetRepository()
	dir := t.TempDir()
	a := filepath.Join(dir, "a.txt")

	Task("demo_a", "", func() {
		File(a, options.WithContent("a"))
	})
	Aggregate("demo", "all", "^demo_")

	Activate(Facts{})
	if err := Run("demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureDir(t *testing.T) {
	ResetTasks()
	resource.ResetRepository()
	dir := t.TempDir()
	existing := filepath.Join(dir, "already")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}

	EnsureDir(existing, options.WithMode(0o700))
	missing := filepath.Join(dir, "newdir")
	EnsureDir(missing, options.WithMode(0o700))

	if err := Apply(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(missing)
	if err != nil || !info.IsDir() {
		t.Fatalf("missing dir: %v", err)
	}
}

func TestSymlinkExactTarget(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	dir := t.TempDir()
	mustMkdirAll(t, dir+"/real/sub")
	if err := os.Symlink("real/sub", dir+"/alias"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir+"/real/note", "hello")
	targets := map[string]string{
		"root":      "/",
		"directory": dir + "/real/",
		"relative":  "alias/../note",
	}
	Task("valid", "", func() {
		for name, target := range targets {
			Link(dir+"/"+name, WithSymlink(target))
		}
	})
	if err := Run("valid"); err != nil {
		t.Fatal(err)
	}
	for name, target := range targets {
		path := dir + "/" + name
		if got, err := os.Readlink(path); err != nil || got != target {
			t.Errorf("Readlink(%s) = %q, %v, want %q", path, got, err, target)
		}
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}

	dst := dir + "/destination"
	writeTestFile(t, dst, "original")
	Task("invalid", "", func() { Link(dst, WithSymlink(dir+"/real/note/")) })
	if err := Run("invalid"); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("Run = %v, want a non-directory error for a file with a trailing slash", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "original" {
		t.Errorf("destination = %q, %v, want original bytes", got, err)
	}
}

func TestLinkIfExistsAndSymlinkMap(t *testing.T) {
	ResetTasks()
	resource.ResetRepository()
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(dir, "links")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}

	SymlinkMap(parent,
		"ok", target,
		"missing", filepath.Join(dir, "nope"),
	)
	if err := Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(parent, "ok")); err != nil {
		t.Fatal("ok link missing")
	}
	if _, err := os.Lstat(filepath.Join(parent, "missing")); !os.IsNotExist(err) {
		t.Fatal("missing link should be absent")
	}
}

func TestLinkIfExistsParentTraversal(t *testing.T) {
	for _, mode := range []string{"Apply", "Run"} {
		t.Run(mode, func(t *testing.T) {
			ResetForTest()
			t.Cleanup(ResetForTest)
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			mustMkdirAll(t, dir+"/real/sub")
			writeTestFile(t, dir+"/real/note", "hello")
			if err := os.Symlink("real/sub", dir+"/alias"); err != nil {
				t.Fatal(err)
			}
			// Cleaning alias/.. would send the removal to an unrelated file.
			names := []string{"link", "mapped", "parent", "home"}
			for _, name := range names {
				writeTestFile(t, dir+"/"+name, "original")
			}
			declare := func() {
				LinkIfExists(dir+"/alias/../link", "note")
				SymlinkMap(dir, "alias/../mapped", "note")
				SymlinkMap("~/alias/..", "parent", "~/alias/../note")
				LinkIfExists(DestHome()+"/alias/../home", dir+"/alias/../note")
			}
			if err := applyLinkRecipe(mode, declare); err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				if got, err := os.ReadFile(dir + "/" + name); err != nil || string(got) != "original" {
					t.Errorf("unrelated %s = %q, %v", name, got, err)
				}
				path := dir + "/real/" + name
				want := "note"
				if name == "parent" || name == "home" {
					want = dir + "/alias/../note"
				}
				if got, err := os.Readlink(path); err != nil || got != want {
					t.Errorf("Readlink(%s) = %q, %v, want %q", path, got, err, want)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != "hello" {
					t.Errorf("through %s = %q, %v", path, got, err)
				}
			}
		})
	}
}

func TestLinkIfExistsTargetTraversalErrors(t *testing.T) {
	for _, mode := range []string{"Apply", "Run"} {
		for _, tc := range []struct {
			target string
			want   error
		}{
			{"loop/../note", syscall.ELOOP},
			{"file/../missing", syscall.ENOTDIR},
			{"file/", syscall.ENOTDIR},
		} {
			t.Run(mode+"/"+tc.target, func(t *testing.T) {
				ResetForTest()
				t.Cleanup(ResetForTest)
				dir := t.TempDir()
				if err := os.Symlink("loop", dir+"/loop"); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, dir+"/file", "target")
				dst := dir + "/link"
				writeTestFile(t, dst, "original")
				err := applyLinkRecipe(mode, func() { LinkIfExists(dst, dir+"/"+tc.target) })
				if !errors.Is(err, tc.want) {
					t.Errorf("got %v, want %v", err, tc.want)
				}
				if got, err := os.ReadFile(dst); err != nil || string(got) != "original" {
					t.Errorf("destination = %q, %v, want original bytes", got, err)
				}
			})
		}
	}
}

func applyLinkRecipe(mode string, declare func()) error {
	if mode == "Run" {
		Task("links", "", declare)
		return Run("links")
	}
	declare()
	return Apply()
}

func TestLinkIfExistsLookupError(t *testing.T) {
	for _, mode := range []string{"Apply", "Run"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			target, dst := dir+"/loop", dir+"/link"
			if err := os.Symlink(target, target); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, dst, "original")
			check := func(err error) {
				t.Helper()
				if !errors.Is(err, syscall.ELOOP) {
					t.Errorf("got %v, want symlink loop error", err)
				}
				if got, err := os.ReadFile(dst); err != nil || string(got) != "original" {
					t.Errorf("destination = %q, %v, want original bytes", got, err)
				}
			}
			if mode == "Run" {
				ResetForTest()
				t.Cleanup(ResetForTest)
				Task("links", "", func() { LinkIfExists(dst, target) })
				check(Run("links"))
				return
			}
			requireDeclErr(t, "LinkIfExists", func() {
				r := LinkIfExists(dst, target)
				check(Apply())
				if len(r.Dependencies()) != 0 || len(resource.RegisteredIDs()) != 0 {
					t.Errorf("refused link returned %v, registered %v", r, resource.RegisteredIDs())
				}
			})
		})
	}
}

func TestLinkIfExistsExpansionError(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ path, target string }{
		{dir + "/link", "${UNKNOWN}"},
		{dir + "/${UNKNOWN}", "target"},
	} {
		requireDeclErr(t, "unknown path token", func() {
			r := LinkIfExists(tc.path, tc.target)
			if len(r.Dependencies()) != 0 || len(resource.RegisteredIDs()) != 0 {
				t.Errorf("refused link returned %v, registered %v", r, resource.RegisteredIDs())
			}
		})
	}
}

func TestLinkIfExistsRelativeTargets(t *testing.T) {
	for _, mode := range []string{"Apply", "Run"} {
		t.Run(mode, func(t *testing.T) {
			ResetForTest()
			t.Cleanup(ResetForTest)
			t.Chdir(t.TempDir())
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			writeTestFile(t, dir+"/sibling", "here")
			writeTestFile(t, dir+"/link", "old")
			writeTestFile(t, dir+"/missing", "old")

			// The kernel follows alias before .., so both mapped links
			// should reach real/note even though dir/note is absent.
			mustMkdirAll(t, dir+"/real/sub")
			writeTestFile(t, dir+"/real/note", "here")
			if err := os.Symlink("real/sub", dir+"/alias"); err != nil {
				t.Fatal(err)
			}
			declare := func() {
				LinkIfExists(dir+"/link", "sibling")
				SymlinkMap(DestHome(),
					"alias/up", "../note",
					"through", "alias/../note",
					"missing", "nowhere")
			}
			apply := func() error {
				resource.ResetRepository()
				declare()
				return Apply()
			}
			if mode == "Run" {
				Task("links", "", declare)
				apply = func() error { return Run("links") }
			}
			for i := range 2 {
				if i == 1 {
					// A target only in the working directory is still missing.
					writeTestFile(t, "nowhere", "elsewhere")
				}
				if err := apply(); err != nil {
					t.Fatal(err)
				}
				for name, want := range map[string]string{
					"link": "sibling", "alias/up": "../note", "through": "alias/../note",
				} {
					path := dir + "/" + name
					if got, err := os.Readlink(path); err != nil || got != want {
						t.Errorf("Readlink(%s) = %q, %v, want %q", name, got, err, want)
					}
					if _, err := os.Stat(path); err != nil {
						t.Error(err)
					}
				}
				if _, err := os.Lstat(dir + "/missing"); !os.IsNotExist(err) {
					t.Errorf("want stale entry removed, got %v", err)
				}
			}
		})
	}
}

func TestSyncDirAndInstallFile(t *testing.T) {
	ResetTasks()
	resource.ResetRepository()
	srcDir := t.TempDir()
	dstDir := filepath.Join(t.TempDir(), "dst")
	srcFile := filepath.Join(srcDir, "a.conf")
	if err := os.WriteFile(srcFile, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	SyncDir(dstDir, filepath.Join(srcDir, "*"))
	outFile := filepath.Join(t.TempDir(), "out.txt")
	InstallFile(outFile, srcFile)

	if err := Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "a.conf")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outFile); err != nil {
		t.Fatal(err)
	}
}

func TestGitGlobalRegisters(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed (the dry run still probes git config)")
	}
	ResetTasks()
	resource.ResetRepository()
	GitGlobal("user.email", "test@example.com")
	// Smoke: Apply may fail without git; just ensure a resource was registered.
	// Run Apply in dry-run to avoid mutating real git config.
	resource.SetDryRun(true)
	defer resource.SetDryRun(false)
	if err := Apply(); err != nil {
		t.Fatal(err)
	}
}

// GitGlobal guards with ExpectStdout only for values it can compare: an
// empty value would make the guard skip whenever the key is set, and a value
// with surrounding whitespace would never match the trimmed output.
func TestGitGlobalGuardsOnlyComparableValues(t *testing.T) {
	for val, wantGuard := range map[string]bool{"vim": true, "": false, "v ": false} {
		ResetTasks()
		resource.ResetRepository()
		Task("git", "", func() { GitGlobal("core.editor", val) })
		ops, err := RecordPlan("git", "", "git")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, op := range ops {
			if op.Op != plan.KindCommand {
				continue
			}
			found = true
			if got := op.Payload.(plan.CommandPayload).Unless != nil; got != wantGuard {
				t.Errorf("GitGlobal(%q): guarded = %v, want %v", val, got, wantGuard)
			}
		}
		if !found {
			t.Fatalf("GitGlobal(%q): no command op", val)
		}
	}
}
