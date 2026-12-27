// Command gonf-desc writes a recipe package's task descriptions from the
// task methods' doc comments, so a description is written once, next to the
// method an editor jumps to, instead of again in a DescX companion:
//
//	//go:generate go run git.buetow.org/gonf/cmd/gonf-desc
//
//	// StampDir ensures the /var/lib/unattended-upgrade stamp directory.
//	func (Unattended) StampDir() { ... }
//
// go generate then writes desc_gen.go holding
//
//	func (Unattended) DescStampDir() string { return "Ensures the /var/lib/unattended-upgrade stamp directory" }
//
// which RegisterMethods reads like a hand-written companion. The
// description is the doc comment's first sentence without the leading
// method name, starting upper case and without its final period. A task
// method is an exported method without parameters or results whose name is
// not a companion (Desc*, Opts*, When*, Opts). One without a doc comment,
// and one with a hand-written DescX companion in the package, gets no
// generated description; the hand-written one wins.
//
// The generated file has no build constraint line, so it builds wherever
// its name lets it (desc_gen.go everywhere, -o desc_linux.go on linux and
// android). gonf-desc refuses a documented task method whose receiver type
// is missing on one of those platforms, with or without cgo: declared only
// in files that do not build there (a GOOS/GOARCH name suffix, a build
// constraint line, import "C"). A type declared in complementary files
// (s_linux.go and a //go:build !linux file) is present everywhere. Write a
// refused DescX by hand next to the type instead. Each platform's default
// architecture levels (amd64.v1, arm64.v8.0, ...) and experiments
// (goexperiment.regabiargs only where the register ABI is on, dwarf5 not on
// darwin, GOEXPERIMENT applied) count as set. A file
// needing custom -tags (integration, ignore) gets no companions, but its
// hand-written DescX still counts; _x.go and .x.go are not read.
//
// Flags: -o names the output file (default desc_gen.go); -check writes
// nothing and exits 1 when the file is not up to date, for CI.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"

	"git.buetow.org/gonf/internal/gendesc"
)

func main() {
	out := flag.String("o", gendesc.DefaultFile, "output file")
	check := flag.Bool("check", false, "exit 1 when the output file is not up to date instead of writing it")
	flag.Parse()
	dir := "."
	if flag.NArg() > 0 {
		dir = flag.Arg(0)
	}
	if err := run(dir, *out, *check); err != nil {
		fmt.Fprintln(os.Stderr, "gonf-desc:", err)
		os.Exit(1)
	}
}

func run(dir, out string, check bool) error {
	src, err := gendesc.Generate(dir, out)
	if err != nil {
		return err
	}
	path := gendesc.OutputPath(dir, out)
	if check {
		return checkOutput(path, src)
	}
	if src == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, src, 0o644)
}

func checkOutput(path string, src []byte) error {
	if src == nil {
		// Generation removes the entry, even an empty file or dangling link.
		_, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
	} else {
		cur, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && bytes.Equal(cur, src) {
			return nil
		}
	}
	return fmt.Errorf("%s is out of date: run go generate", path)
}
