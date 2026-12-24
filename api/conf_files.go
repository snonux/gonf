package api

import (
	"fmt"
	"regexp"
	"strings"

	"git.buetow.org/gonf/internal/declerr"
	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/file"
	"git.buetow.org/gonf/resource/options"
)

const (
	rcConfPath     = "/etc/rc.conf"
	loaderConfPath = "/boot/loader.conf"
	newsyslogPath  = "/etc/newsyslog.conf"
)

var (
	rcVariable     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	loaderVariable = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// RcConf sets variables in /etc/rc.conf (FreeBSD and NetBSD), one line each,
// from alternating names and values:
//
//	RcConf(List("pf_enable", "YES", "pf_rules", "/etc/pf.conf"))
//
// It owns those lines (key="value", see WithShellVar) and leaves the rest of
// the file alone, so several recipes can each set their part. That is why the
// resource is named after its variables,
// File[/etc/rc.conf:pf_enable,pf_rules]. The file is root's and 0644. opts can
// change both and add to the edit, for instance WithoutLine for a line to
// retire. An empty kv registers nothing.
func RcConf(kv []string, opts ...options.FileOption) Resource {
	pairs, err := settingPairs("RcConf", kv, func(name, value string) error {
		if !rcVariable.MatchString(name) {
			return fmt.Errorf("%q is no rc.conf variable (LoaderConf and Sysctls set the names with dots)", name)
		}
		return checkConfValue(name, value, "")
	})
	edits := make([]options.FileOption, len(pairs))
	for i, p := range pairs {
		edits[i] = WithShellVar(p[0], p[1])
	}
	return sharedConf(rcConfPath, pairs, edits, err, opts)
}

// LoaderConf sets variables in /boot/loader.conf (FreeBSD), which take effect
// at the next boot. It works like RcConf:
//
//	LoaderConf(List("carp_load", "YES", "net.inet.carp.allow", "0"))
//
// The loader knows no escapes, so a value cannot hold a double quote or a
// backslash.
func LoaderConf(kv []string, opts ...options.FileOption) Resource {
	pairs, err := settingPairs("LoaderConf", kv, func(name, value string) error {
		if !loaderVariable.MatchString(name) {
			return fmt.Errorf("%q is no loader.conf variable", name)
		}
		return checkConfValue(name, value, `"\`)
	})
	edits := make([]options.FileOption, len(pairs))
	for i, p := range pairs {
		edits[i] = WithKeyedLine(p[0]+"=", p[0]+`="`+p[1]+`"`)
	}
	return sharedConf(loaderConfPath, pairs, edits, err, opts)
}

// Newsyslog rotates logs with newsyslog(8) on any BSD: each row is a line of
// /etc/newsyslog.conf, in the columns of the system it is for.
//
//	Newsyslog(List("/var/log/daily.log root:wheel 640 8 * 168 ZN"))
//
// It owns the rows of the logs it names (the first column) and leaves the rest
// of the file alone. An existing row with the same columns stays as it is,
// however they are aligned (WithKeyedRow). Names, attributes and opts work as
// for RcConf. The log itself is not created: that is EnsureFile's job.
func Newsyslog(rows []string, opts ...options.FileOption) Resource {
	var err error
	logs := make([][2]string, len(rows))
	edits := make([]options.FileOption, len(rows))
	for i, row := range rows {
		// The log, its mode, count, size and time; owner and flags are optional.
		if columns := strings.Fields(row); len(columns) < 5 || !strings.HasPrefix(columns[0], "/") {
			err = fmt.Errorf("Newsyslog: %q is no row of newsyslog.conf (log [owner:group] mode count size when [flags])", row)
			break
		}
		logs[i][0] = resource.FirstColumn(row)
		edits[i] = WithKeyedRow(row)
	}
	return sharedConf(newsyslogPath, logs, edits, err, opts)
}

// checkConfValue refuses a value that spans lines or holds one of the
// characters the file has no way to write.
func checkConfValue(name, value, unwritable string) error {
	switch {
	case strings.ContainsAny(value, "\r\n\x00"):
		return fmt.Errorf("the value of %s must be a single line", name)
	case strings.ContainsAny(value, unwritable):
		return fmt.Errorf("the value of %s must not contain any of %s", name, unwritable)
	}
	return nil
}

// sharedConf registers the edits of a configuration file that several recipes
// share, under a name of its own: the path with the keys of settings. It
// starts with the path so that a gate watching the directory covers it like
// any other file in there. The given err is the caller's.
func sharedConf(path string, settings [][2]string, edits []options.FileOption, err error, opts []options.FileOption) Resource {
	if err != nil {
		declerr.Report(err)
		return resource.Multi(nil)
	}
	if len(settings) == 0 {
		return resource.Multi(nil)
	}
	keys := make([]string, len(settings))
	for i, s := range settings {
		keys[i] = s[0]
	}
	all := append([]options.FileOption{RootOwned, WithName(path + ":" + strings.Join(keys, ","))}, edits...)
	all = append(all, opts...)
	return file.Present(path, refuseAbsent(all, fmt.Errorf("IsAbsent would remove all of %s; retire single lines with WithoutLine", path))...)
}
