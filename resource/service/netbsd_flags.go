package service

// NetBSD WithFlags support and the gonf-managed /etc/rc.conf.d/NAME.
//
// NetBSD has no sysrc or rcctl. rc.subr's load_rc_config sources
// /etc/rc.conf (which itself sources /etc/defaults/rc.conf first) and then
// /etc/rc.conf.d/NAME, so the last assignment there wins over both. The
// backend therefore keeps a service's NAME=YES|NO (enable/disable) and
// NAME_flags (WithFlags) in rc.conf.d/NAME and never reads or rewrites
// rc.conf or the defaults (task 4x4): a NAME_flags set in rc.conf is
// overridden, not edited.
//
// rc.conf.d/NAME is edited by key, not parsed as sh(1): every line must be
// blank, a comment, or one VAR=value assignment whose value is a literal
// shell word (unquoted, '...' or "..." without expansions) optionally
// followed by a comment. Only the NAME and NAME_flags lines are rewritten;
// every other line is kept. A file holding any other line (a sourced file,
// an if, an export, two statements on a line, an expansion) is refused
// whole, naming the line, since it might set the variables unseen.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"git.buetow.org/gonf/internal/atomicfile"
)

var _ flagger = netbsdBackend{}

// flagsMatch reports whether rc.conf.d/NAME assigns NAME_flags exactly
// want (its last assignment, however quoted). An unset NAME_flags never
// matches, not even an empty want, so the flags rc.conf or the defaults
// may set are always overridden.
func (b netbsdBackend) flagsMatch(u unit, want string) (bool, error) {
	name, err := flagsVar(u.name)
	if err != nil {
		return false, err
	}
	path := filepath.Join(b.rcConfD, u.name)
	rc, err := readRcFile(path)
	if err != nil {
		return false, err
	}
	lines, err := rcdLines(rc.content)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	value, found := "", false
	for _, l := range lines {
		if l.name == name {
			value, found = l.value, true
		}
	}
	return found && value == want, nil
}

// setFlags sets NAME_flags='FLAGS' in rc.conf.d/NAME (setRcConfDVar).
func (b netbsdBackend) setFlags(u unit, flags string) error {
	name, err := flagsVar(u.name)
	if err != nil {
		return err
	}
	return b.setRcConfDVar(u.name, name, shellQuote(flags))
}

func (b netbsdBackend) describeFlags(u unit, flags string) (would, did string) {
	desc := fmt.Sprintf("set %s_flags=%s in %s", u.name, shellQuote(flags), filepath.Join(b.rcConfD, u.name))
	return desc, desc
}

// setRcConfDVar sets variable=word in rcConfD/service (setRcdVar),
// creating rcConfD (0755) when it is missing. The file is replaced durably
// and atomically, keeping an existing file's mode and ownership (a new one
// is 0644, owned by the writer); a symlinked file stays a symlink and its
// target is replaced; a dangling symlink or a non-regular file is an
// error. A file setRcdVar refuses is left unchanged.
func (b netbsdBackend) setRcConfDVar(service, variable, word string) error {
	if err := os.MkdirAll(b.rcConfD, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", b.rcConfD, err)
	}
	path := filepath.Join(b.rcConfD, service)
	rc, err := readRcFile(path)
	if err != nil {
		return err
	}
	updated, err := setRcdVar(rc.content, variable, word)
	if err != nil {
		return fmt.Errorf("edit %s: %w", path, err)
	}
	return rc.replace(path, updated)
}

// rcdLine is one line of an rc.conf.d file: its text (newline included)
// and, for an assignment, the variable (name), its evaluated value and
// what follows the value's word (trailer: blanks, a comment, the newline).
type rcdLine struct {
	text, name, value, trailer string
}

// rcdLines splits content into lines, refusing (naming the line) one that
// is not blank, a comment or one VAR=literal assignment. A missing final
// newline is added.
func rcdLines(content string) ([]rcdLine, error) {
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	var lines []rcdLine
	for i, text := range strings.SplitAfter(content, "\n") {
		if text == "" {
			continue // after the final newline
		}
		l, ok := classifyRcdLine(text)
		if !ok {
			return nil, fmt.Errorf("line %d: %q is not a blank line, a comment or one VAR=value assignment with a literal value",
				i+1, strings.TrimSuffix(text, "\n"))
		}
		lines = append(lines, l)
	}
	return lines, nil
}

// classifyRcdLine reads one newline-terminated line (see rcdLines).
func classifyRcdLine(text string) (rcdLine, bool) {
	body := strings.TrimLeft(strings.TrimSuffix(text, "\n"), " \t")
	if body == "" || body[0] == '#' {
		return rcdLine{text: text}, true
	}
	name, raw, ok := strings.Cut(body, "=")
	if !ok || !rcVarName.MatchString(name) {
		return rcdLine{}, false
	}
	value, end, ok := scanShellWord(raw)
	if !ok {
		return rcdLine{}, false
	}
	return rcdLine{text: text, name: name, value: value, trailer: raw[end:] + "\n"}, true
}

// setRcdVar returns content with name=word: the first assignment to name
// becomes name=word in place (keeping its trailing comment), later ones
// are dropped, and with none the line is appended; every other line is
// kept. A content rcdLines refuses is an error. A name that is no shell
// identifier (a service named my-daemon) cannot be edited by key, so it is
// written only into an empty file.
func setRcdVar(content, name, word string) (string, error) {
	if !rcVarName.MatchString(name) {
		if strings.TrimSpace(content) != "" {
			return "", fmt.Errorf("%s is not a shell identifier, so its assignment cannot be edited in place", name)
		}
		return name + "=" + word + "\n", nil
	}
	lines, err := rcdLines(content)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	set := false
	for _, l := range lines {
		switch {
		case l.name != name:
			b.WriteString(l.text)
		case !set:
			b.WriteString(name + "=" + word + l.trailer)
			set = true
		}
	}
	if !set {
		b.WriteString(name + "=" + word + "\n")
	}
	return b.String(), nil
}

// rcFile is an rc.conf.d/NAME file as it was found: the file to replace
// (path, the symlink target when the file is a symlink), its content, and
// the mode and ownership its replacement keeps (owner is nil for a new
// file, which gets the writer's).
type rcFile struct {
	path    string
	content string
	mode    fs.FileMode
	owner   *atomicfile.Owner
}

// replace installs content as rc's file durably and atomically
// (atomicfile.Write: fsync, rename, directory fsync) with rc's mode and
// ownership. name is the path the caller asked for (the symlink, not its
// target), which a write error names.
func (rc rcFile) replace(name, content string) error {
	var opts []atomicfile.Option
	if rc.owner != nil {
		opts = append(opts, atomicfile.WithOwner(*rc.owner))
	}
	if err := atomicfile.Write(rc.path, []byte(content), rc.mode, opts...); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// readRcFile reads the rc.conf.d file at path, following a symlink to the
// file it names so the edit replaces that file rather than the link. A
// missing file is empty with mode 0644 and the writer's ownership; a
// dangling symlink is an error, not a file to create over the link.
func readRcFile(path string) (rcFile, error) {
	target, err := filepath.EvalSymlinks(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if _, lerr := os.Lstat(path); lerr == nil {
			return rcFile{}, fmt.Errorf("resolve %s: %w", path, err)
		}
		return rcFile{path: path, mode: 0o644}, nil
	case err != nil:
		return rcFile{}, fmt.Errorf("resolve %s: %w", path, err)
	}
	info, err := os.Stat(target)
	if err != nil {
		return rcFile{}, fmt.Errorf("stat %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return rcFile{}, fmt.Errorf("%s is not a regular file (%v)", path, info.Mode().Type())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return rcFile{}, fmt.Errorf("read %s: %w", path, err)
	}
	// Keep the set-id and sticky bits too, not only the permissions.
	const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
	rc := rcFile{path: target, content: string(data), mode: info.Mode() & modeBits}
	if owner, ok := atomicfile.OwnerOf(info); ok {
		rc.owner = &owner
	}
	return rc, nil
}

// shellQuote single-quotes s for sh(1), so rc.conf.d assigns it literally.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// scanShellWord evaluates the literal shell word at the start of raw, the
// rest of one rc.conf.d line after "NAME=": unquoted, single-quoted and
// double-quoted parts. It returns the value and the offset where the word
// ends, and false for anything it does not evaluate: an expansion, a
// command substitution, an operator, an unterminated quote, a trailing
// backslash, a tilde sh(1) would expand (at the start or after an unquoted
// ':'), or text after the word other than blanks and a comment.
func scanShellWord(raw string) (value string, end int, ok bool) {
	var b strings.Builder
	tilde := true // an unquoted ~ here would be tilde-expanded
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '~' && tilde {
			return "", 0, false
		}
		tilde = false
		switch c {
		case ' ', '\t':
			rest := strings.TrimLeft(raw[i:], " \t")
			return b.String(), i, rest == "" || rest[0] == '#'
		case '\'':
			n := strings.IndexByte(raw[i+1:], '\'')
			if n < 0 {
				return "", 0, false
			}
			b.WriteString(raw[i+1 : i+1+n])
			i += n + 1
		case '"':
			n, ok := scanDoubleQuoted(raw[i+1:], &b)
			if !ok {
				return "", 0, false
			}
			i += n + 1
		case '\\':
			if i+1 >= len(raw) {
				return "", 0, false
			}
			i++
			b.WriteByte(raw[i])
		case '$', '`', ';', '&', '|', '<', '>', '(', ')':
			return "", 0, false
		default:
			b.WriteByte(c)
			tilde = c == ':'
		}
	}
	return b.String(), len(raw), true
}

// scanDoubleQuoted appends the double-quoted text at the start of s (after
// the opening quote) to b and returns the index of the closing quote in s.
// Inside double quotes a backslash escapes only $ ` " \; an expansion is
// not evaluated (false).
func scanDoubleQuoted(s string, b *strings.Builder) (int, bool) {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			return i, true
		case '$', '`':
			return 0, false
		case '\\':
			if i+1 < len(s) && strings.IndexByte("$`\"\\", s[i+1]) >= 0 {
				i++
			}
			b.WriteByte(s[i])
		default:
			b.WriteByte(c)
		}
	}
	return 0, false
}
