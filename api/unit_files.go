package api

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"git.buetow.org/gonf/resource"
	"git.buetow.org/gonf/resource/file"
	"git.buetow.org/gonf/resource/options"
)

// The unit directories SystemdUnits installs into, by bus.
const (
	systemUnitDir = "/etc/systemd/system"
	userUnitDir   = ".config/systemd/user" // below the destination's home
)

// unitFileName matches backup.timer, and the drop-ins backup.service.d/x.conf
// and service.d/x.conf (for every service).
var unitFileName = func() *regexp.Regexp {
	const (
		name = `[A-Za-z0-9:_.\\@-]+`
		kind = `(?:service|socket|device|mount|automount|swap|target|path|timer|slice|scope)`
	)
	return regexp.MustCompile(`^(?:` + name + `\.` + kind + `|(?:` + name + `\.)?` + kind + `\.d/` + name + `\.conf)$`)
}()

// unitFile is a file SystemdUnits installs itself.
type unitFile struct {
	name string // relative to the unit directory
	opts []options.FileOption
}

// UnitFile has SystemdUnits install a unit file under its own name:
//
//	SystemdUnits(
//	    UnitFile(paths.Asset("backup.service")),
//	    UnitFile(paths.Asset("backup.timer")),
//	    ActivateTimer("backup"),
//	)
//
// The file goes to /etc/systemd/system, or with WithUserBus to the user's
// ~/.config/systemd/user, with mode 0644. SystemdUnits treats it like an input
// passed to FanIn: a change reloads systemd and restarts what asked for it. A
// src ending in .tmpl is a template, installed without that suffix. opts apply
// to the File, for instance WithTemplateData or DependsOn.
func UnitFile(src string, opts ...options.FileOption) SystemdUnitsOption {
	return UnitFileAs(strings.TrimSuffix(filepath.Base(src), ".tmpl"), src, opts...)
}

// UnitFileAs is UnitFile under another name. It is also how a drop-in is
// installed, whose name includes the directory of its unit:
//
//	UnitFileAs("uptimed.service.d/time-sync.conf", paths.Asset("uptimed-time-sync.conf"))
func UnitFileAs(name, src string, opts ...options.FileOption) SystemdUnitsOption {
	return installUnit(name, options.WithSource(Expand(src)), opts)
}

// UnitContent is UnitFileAs for a unit or drop-in whose content the recipe
// has at hand, such as one it generates or keeps as a secret.
func UnitContent(name, content string, opts ...options.FileOption) SystemdUnitsOption {
	return installUnit(name, options.WithContent(content), opts)
}

func installUnit(name string, content options.FileOption, opts []options.FileOption) SystemdUnitsOption {
	base := []options.FileOption{content, options.WithMode(0o644), options.WithParents}
	return func(c *systemdUnitsConfig) {
		c.files = append(c.files, unitFile{name: name, opts: append(base, opts...)})
	}
}

// checkUnitFiles refuses a name that systemd would not look at.
func (c *systemdUnitsConfig) checkUnitFiles() error {
	for _, f := range c.files {
		if !unitFileName.MatchString(f.name) {
			return fmt.Errorf("SystemdUnits: %q names neither a unit (backup.timer) nor a drop-in (backup.service.d/local.conf)", f.name)
		}
	}
	return nil
}

// installUnitFiles registers the unit files and makes them inputs of the
// composition.
func (c *systemdUnitsConfig) installUnitFiles() []resource.Resource {
	dir := systemUnitDir
	if c.user {
		dir = DestHome(userUnitDir)
	}
	files := make([]resource.Resource, len(c.files))
	for i, f := range c.files {
		files[i] = file.Present(dir+"/"+f.name, f.opts...)
		c.inputs = append(c.inputs, files[i])
	}
	return files
}
