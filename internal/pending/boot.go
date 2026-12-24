package pending

import "time"

// Boot is one boot of a host.
type Boot struct {
	// ID is unique to it, "" on a system that has no such id.
	ID string
	// Began is when it began by the current clock, zero when that is unknown.
	Began time.Time
}

// causeSpan is how soon after a command was last seen running the host has to
// boot for the command to count as the cause. Stopping every service, the
// firmware and a boot loader take minutes on some hosts.
const causeSpan = 15 * time.Minute

// laterThan reports whether b is a later boot than the one with the given id,
// in which a command was last seen running at the time seen. Where boots have
// no ids, the times tell. When nothing tells, it is taken for the same boot:
// the caller then keeps acting, which is the safe side for everything but a
// command that reboots.
func (b Boot) laterThan(id string, seen time.Time) bool {
	if b.ID != "" && id != "" {
		return b.ID != id
	}
	return b.Began.After(seen)
}

// soonAfter reports whether b, a later boot, came so soon after seen that a
// command last seen running then may have caused it. It may, too, when the
// clock contradicts itself and b began before that.
func (b Boot) soonAfter(seen time.Time) bool { return b.Began.Sub(seen) <= causeSpan }
