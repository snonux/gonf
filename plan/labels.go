package plan

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.buetow.org/gonf/internal/logger"
	"git.buetow.org/gonf/internal/runners"
	"git.buetow.org/gonf/internal/selinux"
)

// labels restores the SELinux label of everything an op created, right after
// that op, so that a later op (a service restart, a validator) finds it in
// place. The recipe needs no restorecon of its own. It is nil, and does
// nothing, on a host without SELinux.
type labels struct {
	restore func(paths []string) (report string, err error)
	created []string // by the op being applied
	stop    func()   // ends the collection
	// warned is set once restoring failed, so that it warns only once, and
	// gaveUp once it hung: another attempt after each op would hang as well.
	warned, gaveUp bool
}

// trackLabels starts collecting what is created. A test binary labels
// nothing unless it injects a runner.
func trackLabels(ctx context.Context) *labels {
	l := &labels{restore: selinux.Restore}
	if injected := runners.LabelsOf(runners.FromContext(ctx)); injected != nil {
		l.restore = injected.Restore
	} else if testing.Testing() || !selinux.Enabled() {
		return nil
	}
	l.stop = selinux.Observe(func(path string) { l.created = append(l.created, path) })
	return l
}

// during runs one op and labels what it created, also when it failed: what
// it wrote before that stays, and a later apply finds it converged.
func (l *labels) during(step func() error) error {
	if l == nil {
		return step()
	}
	defer l.flush()
	return step()
}

func (l *labels) flush() {
	paths := l.created
	l.created = nil
	if len(paths) == 0 || l.gaveUp {
		return
	}
	report, err := l.restore(paths)
	if report = strings.TrimSpace(report); report != "" {
		logger.Debug("%s", report)
	}
	switch {
	case err == nil:
	case errors.Is(err, selinux.ErrUnsupported):
		logger.Debug("SELinux labels: %v", err)
	case errors.Is(err, context.DeadlineExceeded):
		l.gaveUp = true
		logger.Warn("cannot restore the SELinux labels of %s and of whatever else this apply creates, a confined service may fail to read them: %v", strings.Join(paths, ", "), err)
	case !l.warned:
		l.warned = true
		logger.Warn("cannot restore the SELinux labels of new files, a confined service may fail to read them: %v", err)
	}
}

// finish ends the collection.
func (l *labels) finish() {
	if l != nil {
		l.stop()
	}
}
